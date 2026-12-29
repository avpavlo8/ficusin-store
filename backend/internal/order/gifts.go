package order

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
)

type GiftKey struct {
	Code string `json:"code"`
	Pin  string `json:"pin,omitempty"`
}
type GiftReservation struct {
	GiftKey
	ExpectedMinor int64 `json:"expectedMinor"`
}
type GiftMessage struct {
	Recipient string `json:"recipient"`
	Sender    string `json:"sender"`
	Greeting  string `json:"greeting"`
}
type GiftRequest struct {
	Evidence []integration.GiftSale `json:"-"`
	GiftKey
	GiftMessage
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Amount  int64  `json:"amount"`
	Saby    string `json:"saby"`
	Receipt string `json:"receipt"`
}
type Gift struct {
	GiftKey
	GiftMessage
	Face    int64       `json:"face"`
	Balance int64       `json:"balance"`
	Blocked bool        `json:"blocked"`
	Version int         `json:"version"`
	Held    int64       `json:"held"`
	Order   string      `json:"order"`
	Claimed bool        `json:"claimed"`
	Mine    bool        `json:"mine"`
	Saby    string      `json:"saby,omitempty"`
	Created time.Time   `json:"created"`
	Events  []GiftEvent `json:"events,omitempty"`
}
type GiftEvent struct {
	Previous string    `json:"previous,omitempty"`
	Kind     string    `json:"kind"`
	Amount   int64     `json:"amount"`
	Receipt  string    `json:"receipt"`
	Actor    string    `json:"actor"`
	Order    string    `json:"order"`
	At       time.Time `json:"at"`
}

var giftNumber = regexp.MustCompile("^[0-9]{12}$")
var giftPin = regexp.MustCompile("^[0-9]{8}$")
var sabyNumber = regexp.MustCompile("^([0-9]{1,3}|[A-Z0-9_-]{4,64})$")
var fiscalID = regexp.MustCompile("^[0-9]{16}/[1-9][0-9]{0,9}$")

func giftDigits(n int) (string, error) {
	r, e := rand.Int(rand.Reader, big.NewInt(int64(math.Pow10(n))))
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%0*d", n, r.Int64()), nil
}
func giftDigest(k GiftKey) []byte {
	sum, err := pbkdf2.Key(sha256.New, k.Pin, []byte("ficusin.gift."+k.Code), 600000, 32)
	if err != nil {
		panic(err)
	}
	return sum
}

const giftSelect = `SELECT g.code,g.recipient,g.sender,g.greeting,g.face,g.balance,g.blocked,g.version,
 coalesce(h.amount,0),coalesce(o.order_number,''),h.cashier IS NOT NULL,coalesce(h.cashier=$1,false),
 g.saby_number,g.created_at
 FROM gift_cards g LEFT JOIN gift_holds h USING(code) LEFT JOIN orders o ON o.id=h.order_id `

func scanGift(r pgx.Row) (g Gift, err error) {
	err = r.Scan(&g.Code, &g.Recipient, &g.Sender, &g.Greeting, &g.Face, &g.Balance, &g.Blocked, &g.Version, &g.Held, &g.Order, &g.Claimed, &g.Mine, &g.Saby, &g.Created)
	return
}
func (s *Service) Gifts(ctx context.Context, staff int64, search string) ([]Gift, error) {
	rows, err := s.pool.Query(ctx, giftSelect+` WHERE $2='' OR g.code=$2 OR g.saby_number=upper($2) OR o.order_number=$2 OR position(lower($2) in lower(g.recipient))>0 ORDER BY (h.code IS NOT NULL) DESC,g.created_at DESC LIMIT 100`, staff, strings.TrimSpace(search))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Gift{}
	for rows.Next() {
		g, err := scanGift(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, g)
	}
	return list, rows.Err()
}

// Resolve the printed Saby number or a legacy QR to the immutable internal key.
// Keep PIN hashes and foreign keys tied to the original key on every path.
func giftCheck(ctx context.Context, tx pgx.Tx, k *GiftKey) (int64, error) {
	bad := invalid("Проверьте номер и PIN сертификата")
	number := strings.ToUpper(strings.TrimSpace(k.Code))
	if !sabyNumber.MatchString(number) || !giftPin.MatchString(k.Pin) {
		return 0, bad
	}
	var hash []byte
	var bal int64
	var blocked, held bool
	err := tx.QueryRow(ctx, `SELECT code,pin_hash,balance,blocked FROM gift_cards WHERE saby_number=$1 OR code=$1 FOR UPDATE`, number).Scan(&k.Code, &hash, &bal, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, bad
	}
	if err != nil {
		return 0, err
	}
	if subtle.ConstantTimeCompare(hash, giftDigest(*k)) != 1 {
		return 0, bad
	}
	if blocked || bal == 0 {
		return 0, invalid("Сертификат заблокирован или израсходован")
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM gift_holds WHERE code=$1)`, k.Code).Scan(&held); err != nil {
		return 0, err
	}
	if held {
		return 0, invalid("Сертификат уже зарезервирован. Свяжитесь с магазином")
	}
	return bal, nil
}
func (s *Service) CheckGift(ctx context.Context, k GiftKey) (int64, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	return giftCheck(ctx, tx, &k)
}
func reserveGift(ctx context.Context, tx pgx.Tx, k GiftReservation, total, id int64) (int64, error) {
	bal, e := giftCheck(ctx, tx, &k.GiftKey)
	if e != nil {
		return 0, e
	}
	amount := min(total, bal)
	if amount != k.ExpectedMinor {
		return 0, invalid("Сумма резерва изменилась. Проверьте сертификат заново")
	}
	if amount <= 0 {
		return 0, invalid("Проверьте сумму заказа")
	}
	if _, e = tx.Exec(ctx, `UPDATE gift_cards SET version=version+1 WHERE code=$1`, k.Code); e != nil {
		return 0, e
	}
	_, e = tx.Exec(ctx, `WITH h AS (INSERT INTO gift_holds(code,amount,order_id) VALUES($1,$2,$3) RETURNING *)
 INSERT INTO gift_actions(code,amount,order_id,kind) SELECT code,amount,order_id,'hold' FROM h`, k.Code, amount, id)
	return amount, e
}

func (s *Service) GiftAction(ctx context.Context, staff int64, owner bool, in GiftRequest) (Gift, error) {
	var empty Gift
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback(ctx)
	in.Saby = strings.ToUpper(strings.TrimSpace(in.Saby))
	var receipt, previous any
	switch in.Kind {
	case "issue", "receiptSpend", "reconcile", "spend", "restore", "refund":
		if !fiscalID.MatchString(in.Receipt) {
			return empty, invalid("Введите ФН (16 цифр) и ФД через / из чека Saby")
		}
		receipt = in.Receipt
	}
	if !owner && (in.Kind == "restore" || in.Kind == "refund" || in.Kind == "repin" || in.Kind == "unblock") {
		return empty, invalid("Операция доступна только владельцу")
	}
	var orderID *int64
	var pin string
	amount := in.Amount
	if in.Kind == "issue" {
		if !sabyNumber.MatchString(in.Saby) {
			return empty, invalid("Проверьте номер проданного сертификата Saby. Введите его целиком, включая начальные нули")
		}
		if amount < 100 || amount > 100000000 {
			return empty, invalid("Введите номинал от 1 до 1 000 000 ₽")
		}
		if utf8.RuneCountInString(in.Recipient) > 40 || utf8.RuneCountInString(in.Sender) > 40 || utf8.RuneCountInString(in.Greeting) > 160 {
			return empty, invalid("Имена должны быть до 40 символов каждое, поздравление до 160 символов")
		}
		in.Code, err = giftDigits(12)
		if err != nil {
			return empty, err
		}
		// A 12-digit number must never identify another card through its old QR.
		// Serialize the cross-column uniqueness check for simultaneous issues.
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(720013,1)"); err != nil {
			return empty, err
		}
		var conflict bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM gift_cards WHERE code=$1 OR saby_number=$2)", in.Saby, in.Code).Scan(&conflict); err != nil {
			return empty, err
		}
		if conflict {
			return empty, invalid("Номер совпадает с другим сертификатом. Проверьте журнал")
		}
		pin, err = giftDigits(8)
		if err != nil {
			return empty, err
		}
		tag, e := tx.Exec(ctx, `INSERT INTO gift_cards(code,pin_hash,saby_number,face,balance,recipient,sender,greeting) VALUES($1,$2,$3,$4,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, in.Code, giftDigest(GiftKey{in.Code, pin}), in.Saby, amount, in.Recipient, in.Sender, in.Greeting)
		if e != nil {
			return empty, e
		}
		if tag.RowsAffected() != 1 {
			return empty, invalid("Номер уже зарегистрирован. Найдите сертификат в журнале")
		}
	} else if in.Kind != "view" {
		// Lock the order before the card, in the same order as cancellation.
		var status string
		var total int64
		err = tx.QueryRow(ctx, `SELECT o.id,o.status,round(o.total*100)::bigint FROM orders o JOIN gift_holds h ON h.order_id=o.id WHERE h.code=$1 FOR UPDATE OF o`, in.Code).Scan(&orderID, &status, &total)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return empty, err
		}
		var oldHash []byte
		err = tx.QueryRow(ctx, "SELECT pin_hash FROM gift_cards WHERE code=$1 FOR UPDATE", in.Code).Scan(&oldHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return empty, invalid("Сертификат не найден")
		}
		if err != nil {
			return empty, err
		}
		g, e := scanGift(tx.QueryRow(ctx, giftSelect+" WHERE g.code=$2", staff, in.Code))
		if e != nil {
			return empty, e
		}
		if g.Version != in.Version || (g.Order != "") != (orderID != nil) {
			return empty, invalid("Данные изменились. Откройте сертификат заново")
		}
		amount = 0
		switch in.Kind {
		case "reconcile":
			if !owner || !g.Blocked || g.Held != 0 || g.Balance != g.Face || in.Amount != g.Face || !sabyNumber.MatchString(in.Saby) || g.Saby == in.Saby || strings.TrimLeft(in.Saby, "0") != strings.TrimLeft(g.Saby, "0") {
				return empty, invalid("Проверьте блокировку, номер, сумму и отсутствие резервов")
			}
			var original string
			if err = tx.QueryRow(ctx, `SELECT receipt FROM gift_actions WHERE code=$1 AND kind='issue' AND amount=$2`, g.Code, g.Face).Scan(&original); err != nil {
				return empty, err
			}
			if !verifiedSettlement(in, original) {
				return empty, invalid("Не удалось сверить оба чека Saby. Обновите данные")
			}
			if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(720013,1)"); err != nil {
				return empty, err
			}
			tag, e := tx.Exec(ctx, `UPDATE gift_cards SET saby_number=$2 WHERE code=$1 AND NOT EXISTS (SELECT 1 FROM gift_cards WHERE code=$2 OR saby_number=$2) AND NOT EXISTS (SELECT 1 FROM gift_actions WHERE code=$1 AND kind NOT IN ('issue','block'))`, g.Code, in.Saby)
			if e != nil {
				return empty, e
			}
			if tag.RowsAffected() != 1 {
				return empty, invalid("Номер занят или есть другие операции")
			}
			previous = g.Saby
			amount = g.Balance
			g.Balance = 0
			in.Kind = "spend"
		case "reprint":
			if g.Blocked || g.Balance == 0 || g.Claimed || !giftPin.MatchString(in.Pin) || subtle.ConstantTimeCompare(oldHash, giftDigest(in.GiftKey)) != 1 {
				return empty, invalid("Проверьте PIN и статус сертификата")
			}
			// Only echo a PIN already supplied by the bearer. No balance or version change.
			g.Pin = in.Pin
			return g, nil
		case "claim":
			if !giftPin.MatchString(in.Pin) || g.Blocked || g.Claimed || subtle.ConstantTimeCompare(oldHash, giftDigest(in.GiftKey)) != 1 {
				return empty, invalid("Проверьте PIN, блокировку и активную кассу")
			}
			amount = in.Amount
			if amount < 1 || amount > g.Balance {
				return empty, invalid("Сумма превышает остаток или равна нулю")
			}
			if orderID != nil {
				if status != "ready" || amount != g.Held || amount > total {
					return empty, invalid("Проверьте резерв, сумму и готовность заказа к выдаче")
				}
				_, err = tx.Exec(ctx, "UPDATE gift_holds SET cashier=$2 WHERE code=$1", g.Code, staff)
			} else {
				_, err = tx.Exec(ctx, "INSERT INTO gift_holds(code,amount,cashier) VALUES($1,$2,$3)", g.Code, amount, staff)
			}
		case "release", "spend", "receiptSpend":
			if g.Held == 0 || g.Claimed && !g.Mine && !owner || in.Kind == "release" && !g.Claimed && !owner {
				return empty, invalid("Нет доступного резерва")
			}
			amount = g.Held
			if in.Kind == "receiptSpend" {
				ok := false
				for _, p := range in.Evidence {
					if p.PaymentOrder != "" && p.Receipt == in.Receipt && p.Amount == amount && g.Mine {
						ok = true
						break
					}
				}
				if !ok {
					return empty, invalid("Чек не соответствует резерву. Обновите список и проверьте продажу в Saby")
				}
				in.Kind = "spend"
			}
			if in.Kind == "spend" {
				if !g.Claimed || g.Blocked || g.Balance < amount || (orderID != nil && (status != "ready" || total < amount)) {
					return empty, invalid("Сначала начните расчёт")
				}
				g.Balance -= amount
			}
			_, err = tx.Exec(ctx, "DELETE FROM gift_holds WHERE code=$1", g.Code)
		case "block", "unblock":
			if g.Held > 0 || g.Blocked == (in.Kind == "block") {
				return empty, invalid("Проверьте состояние и завершите резерв")
			}
			g.Blocked = !g.Blocked
		case "restore", "refund":
			amount = in.Amount
			if g.Held > 0 || amount <= 0 || amount > g.Face {
				return empty, invalid("Проверьте сумму и резерв")
			}
			if in.Kind == "refund" {
				if amount != g.Balance {
					return empty, invalid("Возврат только на весь остаток")
				}
				g.Balance = 0
				g.Blocked = true
			} else {
				if amount > g.Face-g.Balance {
					return empty, invalid("Превышен номинал")
				}
				var spent int64
				err = tx.QueryRow(ctx, `SELECT coalesce(sum(CASE kind WHEN 'spend' THEN amount WHEN 'restore' THEN -amount ELSE 0 END),0) FROM gift_actions WHERE code=$1`, g.Code).Scan(&spent)
				if err != nil {
					return empty, err
				}
				if amount > spent {
					return empty, invalid("Сумма больше списанной")
				}
				g.Balance += amount
			}
		case "repin":
			if g.Held > 0 || g.Blocked || g.Balance == 0 {
				return empty, invalid("Нельзя сменить PIN сейчас")
			}
			pin, err = giftDigits(8)
			if err != nil {
				return empty, err
			}
			oldHash = giftDigest(GiftKey{g.Code, pin})
		default:
			return empty, invalid("Неизвестная операция")
		}
		if err != nil {
			return empty, err
		}
		_, err = tx.Exec(ctx, `UPDATE gift_cards SET balance=$2,blocked=$3,pin_hash=$4,version=version+1 WHERE code=$1`, g.Code, g.Balance, g.Blocked, oldHash)
		if err != nil {
			return empty, err
		}
	}
	if in.Kind != "view" {
		tag, e := tx.Exec(ctx, `INSERT INTO gift_actions(code,kind,amount,actor,receipt,order_id,previous_saby_number) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(receipt) DO NOTHING`, in.Code, in.Kind, amount, staff, receipt, orderID, previous)
		if e != nil {
			return empty, e
		}
		if tag.RowsAffected() != 1 {
			return empty, invalid("Этот чек уже зарегистрирован")
		}
	}
	g, e := scanGift(tx.QueryRow(ctx, giftSelect+" WHERE g.code=$2", staff, in.Code))
	if errors.Is(e, pgx.ErrNoRows) {
		return empty, invalid("Сертификат не найден")
	}
	if e != nil {
		return empty, e
	}
	g.Pin = pin
	rows, e := tx.Query(ctx, `SELECT coalesce(a.previous_saby_number,''),a.kind,a.amount,coalesce(a.receipt,''),coalesce(c.full_name,'Сайт'),coalesce(o.order_number,''),a.created_at FROM gift_actions a LEFT JOIN customers c ON c.id=a.actor LEFT JOIN orders o ON o.id=a.order_id WHERE a.code=$1 ORDER BY a.id DESC LIMIT 100`, g.Code)
	if e != nil {
		return empty, e
	}
	g.Events, e = pgx.CollectRows(rows, pgx.RowToStructByPos[GiftEvent])
	if e != nil {
		return empty, e
	}
	return g, tx.Commit(ctx)
}

// GiftSaleLinks reconciles issue receipts only. A matching amount is never
// sufficient to identify the certificate used in a later sale.
func (s *Service) GiftSaleLinks(ctx context.Context, sales []integration.GiftSale) (map[string]string, error) {
	links := make(map[string]string)
	if len(sales) == 0 {
		return links, nil
	}
	receipts := make([]string, len(sales))
	for i, sale := range sales {
		receipts[i] = sale.Receipt
	}
	rows, err := s.pool.Query(ctx, `SELECT a.receipt,g.saby_number FROM gift_actions a JOIN gift_cards g USING(code) WHERE a.kind='issue' AND a.receipt=ANY($1::text[])`, receipts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var receipt, number string
		if err := rows.Scan(&receipt, &number); err != nil {
			return nil, err
		}
		links[receipt] = number
	}
	return links, rows.Err()
}

// Evidence is injected by the server, never decoded from the request.
// Receipt identity and chronology are required in addition to owner review.
func verifiedSettlement(in GiftRequest, original string) bool {
	var issue, payment integration.GiftSale
	for _, s := range in.Evidence {
		if s.Amount != in.Amount {
			continue
		}
		if s.Receipt == original && s.Number == in.Saby && s.PaymentOrder == "" {
			issue = s
		}
		if s.Receipt == in.Receipt && s.PaymentOrder != "" && !s.Mixed {
			payment = s
		}
	}
	return original != in.Receipt && issue.Time != "" && payment.Time > issue.Time && fiscalID.MatchString(original) && fiscalID.MatchString(in.Receipt)
}

// A fixed widget URL is shipped with the storefront. Only its visibility is configurable.
func (s *Service) GiftWidget(ctx context.Context, enabled *bool) (bool, error) {
	var on bool
	if enabled == nil {
		err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM settings WHERE key='gifts.widget' AND value='true')`).Scan(&on)
		return on, err
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO settings(key,value) VALUES ('gifts.widget',($1::boolean)::text) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=now() RETURNING value='true'`, *enabled).Scan(&on)
	return on, err
}

func (s *Service) UnlinkedPayments(ctx context.Context, sales []integration.GiftSale) ([]integration.GiftSale, error) {
	out := []integration.GiftSale{}
	receipts := []string{}
	for _, sale := range sales {
		if sale.PaymentOrder != "" {
			receipts = append(receipts, sale.Receipt)
		}
	}
	if len(receipts) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT receipt FROM gift_actions WHERE receipt=ANY($1::text[])`, receipts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var key string
		if e := rows.Scan(&key); e != nil {
			return nil, e
		}
		seen[key] = true
	}
	for _, sale := range sales {
		if sale.PaymentOrder != "" && !seen[sale.Receipt] {
			out = append(out, sale)
		}
	}
	return out, rows.Err()
}
