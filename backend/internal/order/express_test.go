package order

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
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
}
