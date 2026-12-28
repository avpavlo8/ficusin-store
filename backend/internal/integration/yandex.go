package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

const shopAddress = "Рязань, улица Новосёлов, 40А"

var Moscow = time.FixedZone("MSK", 3*3600)
var ErrExpress = errors.New("Не удалось получить ответ Яндекс Доставки. Проверьте адрес и повторите расчёт")

type Express struct {
	token, base string
	client      *http.Client
}

func NewExpress() *Express {
	return &Express{strings.TrimSpace(os.Getenv("YANDEX_DELIVERY_TOKEN")), "https://b2b.taxi.yandex.net/b2b/cargo/integration/v2/", &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (e *Express) Enabled() bool { return e != nil && e.token != "" }
func (e *Express) post(ctx context.Context, path string, in, out any) error {
	if !e.Enabled() {
		return ErrExpress
	}
	data, err := json.Marshal(in)
	if err != nil {
		return ErrExpress
	}
	return e.request(ctx, "POST", path, bytes.NewReader(data), out)
}
func (e *Express) request(ctx context.Context, method, path string, body io.Reader, out any) error {
	r, err := http.NewRequestWithContext(ctx, method, e.base+path, body)
	if err != nil {
		return ErrExpress
	}
	r.Header.Set("Authorization", "Bearer "+e.token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept-Language", "ru")
	res, err := e.client.Do(r)
	if err != nil {
		return ErrExpress
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out) != nil {
		return ErrExpress
	}
	return nil
}

type ExpressQuote struct {
	Address   string    `json:"address"`
	Box       Parcel    `json:"box"`
	Due       time.Time `json:"due"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Expires   time.Time `json:"expires"`
	Fee       int64     `json:"feeKopecks"`
	Signature string    `json:"signature"`
	Immediate bool      `json:"immediate,omitempty"`
}

func (q ExpressQuote) Label() string {
	return fmt.Sprintf("%s · ориентир %s–%s", q.Address, q.From.In(Moscow).Format("02.01 15:04"), q.To.In(Moscow).Format("15:04"))
}
func (e *Express) sign(q ExpressQuote) string {
	q.Signature = ""
	b, _ := json.Marshal(q)
	mac := hmac.New(sha256.New, []byte(e.token))
	mac.Write(b)
	return hex.EncodeToString(mac.Sum(nil))
}
func (e *Express) Valid(q ExpressQuote, box Parcel, now time.Time) bool {
	return e.Enabled() && q.Box == box && q.Fee > 0 && now.Before(q.Expires) && hmac.Equal([]byte(q.Signature), []byte(e.sign(q)))
}

type fields map[string]any

func parcelItem(b Parcel) fields {
	return fields{"size": fields{"length": float64(b.LengthCM) / 100, "width": float64(b.WidthCM) / 100, "height": float64(b.HeightCM) / 100}, "weight": float64(b.WeightGrams) / 1000, "quantity": 1, "pickup_point": 1, "dropoff_point": 2}
}

type expressOffer struct {
	Class string `json:"taxi_class"`
	Price struct {
		Gross    string `json:"total_price_with_vat"`
		Currency string
	}
	Interval struct{ From, To time.Time } `json:"delivery_interval"`
	Payload  string
	TTL      time.Time `json:"offer_ttl"`
}

func (e *Express) offers(ctx context.Context, address string, box Parcel, due time.Time) (expressOffer, error) {
	req := fields{
		"taxi_classes":      []string{"express"},
		"cargo_options":     []string{"auto_courier"},
		"skip_door_to_door": false,
	}
	if !due.IsZero() {
		req["due"] = due
	}
	body := fields{"items": []fields{parcelItem(box)}, "requirements": req, "route_points": []fields{{"id": 1, "fullname": shopAddress}, {"id": 2, "fullname": address}}}
	var resp struct{ Offers []expressOffer }
	if err := e.post(ctx, "offers/calculate", body, &resp); err != nil {
		return expressOffer{}, err
	}
	var best expressOffer
	for _, o := range resp.Offers {
		// Some express offers omit the optional TTL. Requote before dispatch regardless.
		if o.TTL.IsZero() {
			o.TTL = time.Now().Add(time.Minute).Truncate(time.Second)
		}
		fee, err := money.Parse(o.Price.Gross)
		if o.Class != "express" || o.Price.Currency != "RUB" || err != nil || fee <= 0 || o.Payload == "" || !o.TTL.After(time.Now()) || o.Interval.From.Before(time.Now().Add(-time.Minute)) || !o.Interval.To.After(o.Interval.From) {
			continue
		}
		if best.Payload == "" || o.Interval.To.Before(best.Interval.To) {
			best = o
		}
	}
	if best.Payload == "" {
		return best, ErrExpress
	}
	return best, nil
}
func (e *Express) Quote(ctx context.Context, street string, box Parcel, minutes int) (ExpressQuote, error) {
	return e.quoteAt(ctx, street, box, minutes, time.Now().In(Moscow))
}
func (e *Express) quoteAt(ctx context.Context, street string, box Parcel, minutes int, now time.Time) (ExpressQuote, error) {
	var q ExpressQuote
	street = strings.TrimSpace(street)
	if len(street) > 240 || !strings.ContainsFunc(street, unicode.IsDigit) || !strings.ContainsFunc(street, unicode.IsLetter) || strings.ContainsFunc(street, unicode.IsControl) {
		return q, errors.New("Введите улицу и номер дома в Рязани")
	}
	if minutes < 40 || minutes > 230 {
		return q, ErrExpress
	}

	due := now.Add(time.Duration(minutes) * time.Minute).Truncate(time.Second)
	if now.Hour() < 8 || due.Hour() >= 20 || due.Day() != now.Day() {
		return q, errors.New("Выберите время в часы работы магазина, с 08:00 до 20:00")
	}
	dimensions := []int{box.LengthCM, box.WidthCM, box.HeightCM}
	slices.Sort(dimensions)
	if !box.Measured() || box.WeightGrams > 20000 || dimensions[2] > 100 || dimensions[1] > 60 || dimensions[0] > 50 {
		return q, errors.New("Для этой упаковки экспресс-доставка недоступна")
	}
	addr := "Рязань, " + strings.TrimSpace(strings.TrimPrefix(street, "Рязань,"))
	o, err := e.offers(ctx, addr, box, due)
	if err != nil {
		return q, err
	}
	fee, _ := money.Parse(o.Price.Gross)
	q = ExpressQuote{addr, box, due, o.Interval.From, o.Interval.To, o.TTL, fee, "", minutes == 40}
	if limit := now.Add(5 * time.Minute).Truncate(time.Second); q.Expires.After(limit) {
		q.Expires = limit
	}
	q.Signature = e.sign(q)
	return q, nil
}

type ExpressClaim struct {
	ID      string
	Status  string
	Version int
	Pricing struct {
		Currency string
		Offer    struct {
			Gross string    `json:"price_with_vat"`
			Until time.Time `json:"valid_until"`
		}
	}
}

func (c ExpressClaim) Price() int64 {
	v, err := money.Parse(c.Pricing.Offer.Gross)
	if c.Pricing.Currency != "RUB" || err != nil || v <= 0 || !time.Now().Before(c.Pricing.Offer.Until) {
		return 0
	}
	return v
}
func (e *Express) Prepare(ctx context.Context, key string, q ExpressQuote, name, phone, unit string, subtotal float64) (ExpressClaim, error) {
	var c ExpressClaim
	due := q.Due
	if time.Until(due) < 31*time.Minute {
		if time.Until(due) > 5*time.Minute {
			return c, errors.New("Повторите за 5 минут до забора, пока слишком рано для немедленного вызова")
		}
		due = time.Time{}
	}
	o, err := e.offers(ctx, q.Address, q.Box, due)
	if err != nil {
		return c, err
	}
	item := parcelItem(q.Box)
	item["title"] = "Комнатные растения"
	item["cost_currency"] = "RUB"
	item["cost_value"] = fmt.Sprintf("%.2f", subtotal)
	body := fields{"items": []fields{item}, "offer_payload": o.Payload, "auto_accept": false, "skip_door_to_door": false, "skip_client_notify": false, "client_requirements": fields{
		"taxi_class":    "express",
		"cargo_options": []string{"auto_courier"},
		"assign_robot":  false,
	},
		"route_points": []fields{
			{"point_id": 1, "visit_order": 1, "type": "source", "contact": fields{"name": "Фикусин", "phone": "+79156151100"}, "address": fields{"fullname": shopAddress, "comment": "Фикусин. Растения, везти вертикально, беречь от холода."}},
			{"point_id": 2, "visit_order": 2, "type": "destination", "contact": fields{"name": name, "phone": phone}, "address": fields{"fullname": q.Address, "comment": unit}},
		}}
	if !due.IsZero() {
		body["due"] = due
	}
	err = e.post(ctx, "claims/create?request_id="+url.QueryEscape(key), body, &c)
	if err != nil || c.ID == "" {
		return c, ErrExpress
	}
	return c, nil
}
func (e *Express) Claim(ctx context.Context, id string) (ExpressClaim, error) {
	var c ExpressClaim
	err := e.post(ctx, "claims/info?claim_id="+url.QueryEscape(id), fields{}, &c)
	if err != nil || c.ID != id {
		return c, ErrExpress
	}
	return c, nil
}
func (e *Express) Accept(ctx context.Context, c ExpressClaim) error {
	if c.Status != "ready_for_approval" || c.Price() == 0 {
		return ErrExpress
	}
	return e.post(ctx, "claims/accept?claim_id="+url.QueryEscape(c.ID), fields{"version": c.Version}, &struct{}{})
}

// Only the recipient link may be exposed to the customer.
func (e *Express) Tracking(ctx context.Context, id string) string {
	var result struct {
		Points []struct {
			Type string
			Link string `json:"sharing_link"`
		} `json:"route_points"`
	}
	if e.request(ctx, "GET", "claims/tracking-links?claim_id="+url.QueryEscape(id), nil, &result) != nil {
		return ""
	}
	for _, p := range result.Points {
		u, err := url.Parse(p.Link)
		if p.Type == "destination" && err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil {
			return p.Link
		}
	}
	return ""
}
