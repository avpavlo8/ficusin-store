package order

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
	"time"
)

func TestExpressCheckoutLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	suffix := fmt.Sprint(time.Now().UnixNano())
	sabyID := "checkout-express-" + suffix
	email := sabyID + "@example.invalid"
	var productID, variantID, warehouseID, customerID int64
	var sku string
	if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,category_id,saby_fields) SELECT 'Checkout CDEK test',$1,'published',id,ARRAY['stock']::text[] FROM categories WHERE slug='accessories' RETURNING id`, sabyID).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE email=$1`, email)
		_, _ = pool.Exec(ctx, `DELETE FROM outbox WHERE recipient=$1`, email)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, sabyID)
	}()
	if _, err := pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name,balance) VALUES($1,'Checkout plant',10)`, sabyID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,saby_id,label,base_price_minor) VALUES($1,$2,'D12',149000) RETURNING id,sku`, productID, sabyID).Scan(&variantID, &sku); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO warehouses(saby_id,name,city,address,is_active) VALUES('saby-ryazan-main','Основной склад','Рязань','CI',1) ON CONFLICT(saby_id) DO UPDATE SET is_active=1 RETURNING id`).Scan(&warehouseID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO inventory(warehouse_id,variant_id,available_qty,reserved_qty,synced_at) VALUES($1,$2,10,0,CURRENT_TIMESTAMP)`, warehouseID, variantID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value) SELECT $1,d.id,to_jsonb(v.n) FROM attribute_definitions d JOIN (VALUES('package_length_cm',40),('package_width_cm',20),('package_height_cm',20),('package_weight_grams',1500))v(code,n) ON v.code=d.code ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, variantID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,last_name,consent_at) VALUES($1,$2,'Александр','Павловский',CURRENT_TIMESTAMP) RETURNING id`, email, "ci-mail-"+suffix).Scan(&customerID); err != nil {
		t.Fatal(err)
	}

	t.Setenv("YANDEX_DELIVERY_TOKEN", "local-test")
	service := NewService(pool, nil, &checkoutShippingSettings{}, quietLogger())
	lines := []ItemInput{{ID: sku, Quantity: 1}}
	items, err := loadCheckoutItems(ctx, pool, lines, 0)
	if err != nil {
		t.Fatal(err)
	}
	box, ok := shippingBox(items)
	if !ok {
		t.Fatal("missing dimensions")
	}
	now := time.Now()
	q := integration.ExpressQuote{Address: "Рязань, Ленина, 21", Box: box, Due: now.Add(40 * time.Minute), From: now.Add(time.Hour), To: now.Add(90 * time.Minute), Expires: now.Add(time.Minute), Fee: 35050}
	raw, _ := json.Marshal(q)
	mac := hmac.New(sha256.New, []byte("local-test"))
	mac.Write(raw)
	q.Signature = hex.EncodeToString(mac.Sum(nil))
	in := CreateInput{CustomerID: &customerID, Customer: CustomerInput{Name: "Покупатель", Phone: "+70000000000", Email: email}, Delivery: "yandex", Items: lines, Express: ExpressInput{Quote: q, Unit: "кв. 3"}, PaymentMethod: "online", OnlinePaymentReady: true, Consent: true, OfferAccepted: true, ClientIP: "127.0.0.1"}
	in.Express.Quote.Fee = 1
	if _, err := service.Create(ctx, in); err == nil {
		t.Fatal("changed price accepted")
	}
	in.Express.Quote = q
	result, err := service.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1840.50 || result.DeliveryFeePending || result.PaymentStatus != "pending" {
		t.Fatalf("bad checkout: %+v", result)
	}
	var id int64
	if err = pool.QueryRow(ctx, `SELECT y.order_id FROM yandex_express y JOIN orders o ON o.id=y.order_id WHERE o.order_number=$1 AND o.delivery_fee=350.50 AND o.delivery_payee='shop' AND y.claim_id IS NULL`, result.OrderNumber).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Dispatch(ctx, id, DispatchInput{Action: "prepare"}); err == nil || err == integration.ErrExpress {
		t.Fatal("unpaid order reached carrier")
	}

	fake := &expressStub{Express: integration.NewExpress(), price: "450.51", status: "ready_for_approval"}
	service.express = fake
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, id); err != nil {
			t.Fatal(err)
		}
	}
	enqueue := func() {
		t.Helper()
		tx, e := pool.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if e = QueueExpress(ctx, tx, id); e != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(e)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
	}
	var milestones []string
	run := func(empty bool) {
		t.Helper()
		err := service.nextExpress(ctx, func(_ context.Context, orderID int64, claim, status string) error {
			if orderID != id || claim != fake.id {
				t.Fatal("wrong shipment")
			}
			milestones = append(milestones, status)
			return nil
		})
		if empty && errors.Is(err, pgx.ErrNoRows) {
			return
		}
		if err != nil || empty {
			t.Fatalf("worker error %v, want empty %v", err, empty)
		}
	}
	check := func(note string, accepted bool) {
		t.Helper()
		var got string
		var reserved bool
		if e := pool.QueryRow(ctx, `SELECT dispatch_note,accepted FROM yandex_express WHERE order_id=$1`, id).Scan(&got, &reserved); e != nil || got != note || reserved != accepted {
			t.Fatalf("note=%s accepted=%v err=%v", got, reserved, e)
		}
	}
	wake := func() { exec(`UPDATE yandex_express SET next_check=now() WHERE order_id=$1`) }
	exec(`UPDATE orders SET status='ready' WHERE id=$1`)
	enqueue()
	run(true)
	exec(`UPDATE orders SET payment_status='paid' WHERE id=$1`)
	exec(`UPDATE yandex_express SET quote=jsonb_set(quote,'{due}',to_jsonb(now()+interval '2 hours')) WHERE order_id=$1`)
	run(false)
	check("scheduled", false)
	if fake.created != 0 {
		t.Fatal("scheduled pickup started early")
	}
	exec(`UPDATE yandex_express SET quote=jsonb_set(quote,'{immediate}','true') WHERE order_id=$1`)
	fake.unavailable = true
	wake()
	run(false)
	check("retry", false)
	run(true)
	fake.unavailable = false
	wake()
	run(false)
	check("over_limit", false)
	enqueue()
	run(true)
	if fake.accepted != 0 || fake.created != 1 {
		t.Fatal("100.01 surcharge must wait for staff")
	}
	// Model a separate allowed quote with a lost network response.
	fake.price = "450.50"
	wake()
	run(false)
	check("checking", true)
	enqueue()
	wake()
	run(false)
	if fake.accepted != 1 || fake.created != 1 {
		t.Fatal("duplicate or missing dispatch")
	}
	fake.status = "delivered_finish"
	wake()
	run(false)
	exec(`UPDATE orders SET status='shipped' WHERE id=$1`)
	wake()
	run(false)
	run(true)
	if fmt.Sprint(milestones) != "[shipped completed]" || fake.accepted != 1 {
		t.Fatal(milestones)
	}
}

type expressStub struct {
	*integration.Express
	id, price, status string
	created, accepted int
	unavailable       bool
}

func (f *expressStub) Prepare(_ context.Context, key string, _ integration.ExpressQuote, _, _, _ string, _ float64) (integration.ExpressClaim, error) {
	if f.unavailable {
		return integration.ExpressClaim{}, integration.ErrExpress
	}
	f.id = key
	f.created++
	return integration.ExpressClaim{ID: key}, nil
}
func (f *expressStub) Claim(_ context.Context, id string) (integration.ExpressClaim, error) {
	c := integration.ExpressClaim{ID: id, Status: f.status, Version: 2}
	c.Pricing.Currency = "RUB"
	c.Pricing.Offer.Gross = f.price
	c.Pricing.Offer.Until = time.Now().Add(time.Minute)
	return c, nil
}
func (f *expressStub) Accept(context.Context, integration.ExpressClaim) error {
	f.accepted++
	return context.DeadlineExceeded
}
func (f *expressStub) Tracking(context.Context, string) string { return "" }

func TestExpressAutomaticLimit(t *testing.T) {
	for price, ok := range map[int64]bool{-1: false, 0: false, 30000: true, 35050: true, 45049: true, 45050: true, 45051: false} {
		if withinExpressLimit(35050, price) != ok {
			t.Errorf("price %d", price)
		}
	}
	if withinExpressLimit(0, 100) || expressMilestone("ready", "performer_found") != "" || expressMilestone("shipped", "pickuped") != "" || expressMilestone("ready", "pickuped") != "shipped" {
		t.Fatal("unsafe automatic action")
	}
}
