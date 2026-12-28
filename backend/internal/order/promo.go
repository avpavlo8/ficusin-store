package order

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

type Promo struct {
	Code        string    `json:"code"`
	Percent     int       `json:"percent"`
	CreatedAt   time.Time `json:"createdAt"`
	Issuer      string    `json:"issuer"`
	OrderNumber string    `json:"orderNumber"`
	Revoked     bool      `json:"revoked"`
}

func (s *Service) IssuePromos(ctx context.Context, staff int64, percent, count int) ([]string, error) {
	if percent < 1 || percent > 90 || count < 1 || count > 100 {
		return nil, invalid("Укажите скидку от 1 до 90% и количество от 1 до 100")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize issuance only. Read after acquiring the lock so concurrent batches
	// see committed codes, including those already redeemed or revoked.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('checkout-promo-issue',0))`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT code::integer FROM checkout_promo_codes WHERE code ~ '^[0-9]{5}$'`)
	if err != nil {
		return nil, err
	}
	var taken [100000]bool
	defer rows.Close()
	for rows.Next() {
		var n int
		if err = rows.Scan(&n); err != nil {
			return nil, err
		}
		taken[n] = true
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	available := make([]int, 0, len(taken))
	for n, used := range taken {
		if !used {
			available = append(available, n)
		}
	}
	codes, err := samplePromoCodes(available, count)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO checkout_promo_codes(code,percent,created_by) SELECT unnest($1::text[]),$2,$3`, codes, percent, staff)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return codes, nil
}

// Sample without replacement even when only a few codes remain.
func samplePromoCodes(available []int, count int) ([]string, error) {
	if count > len(available) {
		return nil, invalid(fmt.Sprintf("Недостаточно свободных пятизначных кодов. Осталось %d", len(available)))
	}
	codes := make([]string, count)
	for i := range codes {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(available))))
		if err != nil {
			return nil, err
		}
		j := int(idx.Int64())
		codes[i] = fmt.Sprintf("%05d", available[j])
		last := len(available) - 1
		available[j] = available[last]
		available = available[:last]
	}
	return codes, nil
}

func (s *Service) ListPromos(ctx context.Context) ([]Promo, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.code,p.percent,p.created_at,coalesce(c.full_name,''),coalesce(p.order_number,''),p.revoked_at IS NOT NULL
 FROM checkout_promo_codes p LEFT JOIN customers c ON c.id=p.created_by
 WHERE (p.used_at IS NULL AND p.revoked_at IS NULL) OR p.code IN (SELECT code FROM checkout_promo_codes ORDER BY created_at DESC LIMIT 200)
 ORDER BY p.created_at DESC,p.code`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Promo])
}

const promoUnavailable = "Промокод не найден, отозван или уже использован"

func (s *Service) RevokePromo(ctx context.Context, staff int64, code string) error {
	res, err := s.pool.Exec(ctx, `UPDATE checkout_promo_codes SET revoked_at=now(),revoked_by=$2 WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL`, code, staff)
	if err == nil && res.RowsAffected() != 1 {
		return invalid(promoUnavailable)
	}
	return err
}

var promoFormat = regexp.MustCompile(`^[0-9]{5}$`)

func (s *Service) PreviewPromo(ctx context.Context, code string) (int, error) {
	if !promoFormat.MatchString(code) {
		return 0, invalid("Введите 5 цифр промокода")
	}
	var percent int
	err := s.pool.QueryRow(ctx, `SELECT percent FROM checkout_promo_codes WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL`, code).Scan(&percent)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, invalid(promoUnavailable)
	}
	return percent, err
}

// PostgreSQL rechecks the predicate after waiting for a competing checkout or revocation.
func lockPromo(ctx context.Context, tx pgx.Tx, code string, personal int) (int, error) {
	if !promoFormat.MatchString(code) {
		return 0, invalid("Введите 5 цифр промокода")
	}
	var percent int
	err := tx.QueryRow(ctx, `SELECT percent FROM checkout_promo_codes WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL FOR UPDATE`, code).Scan(&percent)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, invalid(promoUnavailable)
	}
	if err != nil {
		return 0, err
	}
	if percent*100 <= personal {
		return 0, invalid("Ваша персональная скидка уже равна скидке по коду или больше. Уберите промокод")
	}
	return percent * 100, nil
}
