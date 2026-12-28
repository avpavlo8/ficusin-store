package order

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/payment"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPromoCheckoutLiveDatabase(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	key := fmt.Sprintf("promo-checkout-%d", time.Now().UnixNano())
	email := key + "@example.invalid"
	var productID, variantID int64
	var sku string
	if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,category_id)
		SELECT 'Тест промокода',$1,'published',id FROM categories ORDER BY id LIMIT 1 RETURNING id`, key).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, e := pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID); e != nil {
			t.Error(e)
		}
	}()
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor)
		VALUES($1,'D12',99999) RETURNING id,sku`, productID).Scan(&variantID, &sku); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, statement := range []string{
			`DELETE FROM cashier_stock_layers WHERE reservation_id IN (SELECT r.id FROM cashier_stock_reservations r JOIN orders o ON o.id=r.order_id WHERE o.email=$1)`,
			`DELETE FROM cashier_stock_reservations WHERE order_id IN (SELECT id FROM orders WHERE email=$1)`,
			`DELETE FROM consent_events WHERE order_id IN (SELECT id FROM orders WHERE email=$1)`,
			`DELETE FROM orders WHERE email=$1`,
			`DELETE FROM outbox WHERE recipient=$1`,
		} {
			if _, err := pool.Exec(ctx, statement, email); err != nil {
				t.Error(err)
			}
		}
	}()
	var staff int64
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at,retail_discount_bps) VALUES($1,$2,'test',now(),500) RETURNING id`, email, "+7"+key[len(key)-10:]).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	defer func() {
		pool.Exec(ctx, `DELETE FROM checkout_promo_codes WHERE created_by=$1`, staff)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, staff)
	}()
	svc := NewService(pool, nil, nil, quietLogger())
	legacy := fmt.Sprintf("OLD%09d", staff)
	if _, err = pool.Exec(ctx, `INSERT INTO checkout_promo_codes(code,percent,created_by) VALUES($1,10,$2)`, legacy, staff); err != nil {
		t.Fatal(err)
	}
	if pct, e := svc.PreviewPromo(ctx, strings.ToLower(legacy)); e != nil || pct != 10 {
		t.Fatal(pct, e)
	}
	type batch struct {
		codes []string
		err   error
	}
	batches := make(chan batch, 2)
	for range 2 {
		go func() { codes, e := svc.IssuePromos(ctx, staff, 10, 100); batches <- batch{codes, e} }()
	}
	seen := map[string]bool{}
	digits := regexp.MustCompile("^[0-9]{5}$")
	for range 2 {
		b := <-batches
		if b.err != nil || len(b.codes) != 100 {
			t.Errorf("issued %d codes: %v", len(b.codes), b.err)
		}
		for _, code := range b.codes {
			if seen[code] || !digits.MatchString(code) {
				t.Errorf("invalid or duplicate code %q", code)
			}
			seen[code] = true
		}
	}
	codes, err := svc.IssuePromos(ctx, staff, 10, 2)
	if err != nil || len(codes) != 2 || codes[0] == codes[1] {
		t.Fatal(codes, err)
	}
	if err = svc.RevokePromo(ctx, staff, codes[1]); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.PreviewPromo(ctx, codes[1]); err == nil {
		t.Fatal("revoked code accepted")
	}
	input := CreateInput{Customer: CustomerInput{Name: "Анна", Phone: "+79991234567", Email: email}, Delivery: "pickup", PaymentMethod: payment.MethodOnDelivery, Consent: true, OfferAccepted: true, Items: []ItemInput{{ID: sku, Quantity: 2}}, PromoCode: strings.ToLower(codes[0])}
	less, err := svc.IssuePromos(ctx, staff, 5, 1)
	if err != nil {
		t.Fatal(err)
	}
	customerInput := input
	customerInput.CustomerID = &staff
	customerInput.PromoCode = less[0]
	var validation *ValidationError
	if _, e := svc.Create(ctx, customerInput); !errors.As(e, &validation) || !strings.Contains(validation.Message, "персональная") {
		t.Fatal(e)
	}
	if pct, e := svc.PreviewPromo(ctx, less[0]); pct != 5 || e != nil {
		t.Fatal(pct, e)
	}
	// PostgreSQL rejects the NUL after the transaction has marked the code used.
	input.Customer.Comment = "bad\x00comment"
	if _, err = svc.Create(ctx, input); err == nil || !strings.Contains(err.Error(), "insert order") {
		t.Fatalf("expected order insert failure, got %v", err)
	}
	if pct, e := svc.PreviewPromo(ctx, input.PromoCode); pct != 10 || e != nil {
		t.Fatal(pct, e)
	}
	input.Customer.Comment = ""
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			in := input
			in.Items = append([]ItemInput(nil), input.Items...)
			_, e := svc.Create(ctx, in)
			results <- e
		}()
	}
	successes := 0
	for i := 0; i < 2; i++ {
		e := <-results
		var v *ValidationError
		if e == nil {
			successes++
		} else if !errors.As(e, &v) || v.Message != promoUnavailable {
			t.Errorf("unexpected: %v", e)
		}
	}
	if successes != 1 {
		t.Fatalf("%d successes", successes)
	}
	if _, err = svc.PreviewPromo(ctx, codes[0]); err == nil {
		t.Fatal("spent code accepted")
	}
	var n int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM orders o JOIN checkout_promo_codes p USING(order_number) JOIN order_items i ON i.order_id=o.id WHERE p.code=$1 AND o.total=1799.98 AND i.unit_price=899.99`, codes[0]).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if list, e := svc.ListPromos(ctx); e != nil || len(list) < 2 {
		t.Fatal(list, e)
	}
}
