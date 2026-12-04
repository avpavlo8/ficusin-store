package order

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/avpavlo8/ficusin-store/backend/internal/payment"
	"github.com/jackc/pgx/v5/pgxpool"
)

// One return can be in many carts, but only one order can claim it. Losing a
// checkout race must not create a preorder for an ordinary copy of the plant.
func TestDiscountPlantCheckoutOnLiveDatabase(t *testing.T) {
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

	key := fmt.Sprintf("discount-checkout-%d", time.Now().UnixNano())
	email := key + "@example.invalid"
	var productID, variantID, returnID int64
	var sku string
	if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,category_id)
		SELECT 'Тест уценки',$1,'published',id FROM categories ORDER BY id LIMIT 1 RETURNING id`, key).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, e := pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID); e != nil {
			t.Error(e)
		}
	}()
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor)
		VALUES($1,'D12',99900) RETURNING id,sku`, productID).Scan(&variantID, &sku); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO marketplace_returns(channel,source_return_id,canonical_variant_id,returned_at,condition,discount_percent,retail_price_minor_snapshot)
		VALUES('saby',$1,$2,CURRENT_DATE,'restoring',25,10001) RETURNING id`, key, variantID).Scan(&returnID); err != nil {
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
		if _, err := pool.Exec(ctx, `DELETE FROM marketplace_returns WHERE id=$1`, returnID); err != nil {
			t.Error(err)
		}
	}()

	cartKey := fmt.Sprintf("discount:%d", returnID)
	repo := catalog.NewPostgresRepository(pool)
	checkCart := func(want bool) {
		t.Helper()
		rows, err := repo.CartProducts(ctx, []string{sku, cartKey})
		if err != nil {
			t.Fatal(err)
		}
		var normal, discount bool
		for _, p := range rows {
			switch p.SKU {
			case sku:
				normal = true
			case cartKey:
				discount = true
				if p.ID != cartKey || !p.Available || p.Stock != 1 || p.Price != 75.01 {
					t.Fatalf("discounted cart line = %+v", p)
				}
			}
		}
		if !normal || discount != want {
			t.Fatalf("cart regular=%t, discount=%t, wanted discount=%t", normal, discount, want)
		}
	}
	checkCart(true)

	items, err := loadCheckoutItems(ctx, pool, []ItemInput{{ID: sku, Quantity: 1}, {ID: cartKey, Quantity: 1}}, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].DiscountReturnID != nil || items[1].DiscountReturnID == nil || *items[1].DiscountReturnID != returnID || items[1].PriceMinor != 7501 {
		t.Fatalf("checkout lines = %+v", items)
	}
	svc := NewService(pool, nil, nil, quietLogger())
	input := CreateInput{Customer: CustomerInput{Name: "Тест уценки", Phone: "+79991234567", Email: email}, Delivery: "pickup",
		PaymentMethod: payment.MethodOnDelivery, Consent: true, OfferAccepted: true, Items: []ItemInput{{ID: cartKey, Quantity: 2}}}
	var invalid *ValidationError
	if _, err = svc.Create(ctx, input); !errors.As(err, &invalid) {
		t.Fatalf("two copies of the same return: %v", err)
	}
	input.Items[0].Quantity = 1
	expectedPrice := int64(7400)
	input.Items[0].ExpectedUnitPriceMinor = &expectedPrice
	if _, err = svc.Create(ctx, input); !errors.As(err, &invalid) || !strings.Contains(invalid.Message, "Цена") {
		t.Fatalf("outdated displayed price: %v", err)
	}
	expectedPrice = 7501
	// A carrier quote happens outside the transaction. Repricing during this
	// interval must also invalidate the original price confirmation.
	if _, err = pool.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value)
		SELECT $1,id,'40'::jsonb FROM attribute_definitions WHERE code IN
		('package_length_cm','package_width_cm','package_height_cm','package_winter_length_cm','package_winter_width_cm','package_winter_height_cm','package_weight_grams')
		ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, variantID); err != nil {
		t.Fatal(err)
	}
	repriced := false
	carrier := &checkoutCDEK{beforeQuote: func(ctx context.Context) {
		if _, err := pool.Exec(ctx, `UPDATE marketplace_returns SET discount_percent=10 WHERE id=$1`, returnID); err != nil {
			t.Fatal(err)
		}
		repriced = true
	}}
	shipped := input
	shipped.Delivery = "cdek"
	shipped.CDEK = CDEKInput{CityCode: 44, OfficeCode: "CHECKOUT-PVZ"}
	shipped.PaymentMethod = payment.MethodOnline
	shipped.OnlinePaymentReady = true
	if _, err = NewService(pool, carrier, nil, quietLogger()).Create(ctx, shipped); !repriced || !errors.As(err, &invalid) || !strings.Contains(invalid.Message, "Цена") {
		t.Fatalf("order after repricing during delivery quote: %v, repriced=%t", err, repriced)
	}
	if _, err = pool.Exec(ctx, `UPDATE marketplace_returns SET discount_percent=25 WHERE id=$1`, returnID); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, err := svc.Create(ctx, input)
			results <- err
		}()
	}
	close(start)
	var successes int
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			successes++
		} else if !errors.As(err, &invalid) {
			t.Errorf("checkout contention: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("orders for one physical specimen: %d", successes)
	}
	checkCart(false)
	var savedSKU, name string
	var quantity, preorder int
	var price int64
	if err = pool.QueryRow(ctx, `SELECT i.sku,i.product_name,i.quantity,i.is_preorder,(i.unit_price*100)::BIGINT FROM order_items i
		JOIN orders o ON o.id=i.order_id WHERE o.email=$1 AND i.discount_return_id=$2 AND i.variant_id=$3`, email, returnID, variantID).Scan(&savedSKU, &name, &quantity, &preorder, &price); err != nil {
		t.Fatal(err)
	}
	if savedSKU != cartKey || !strings.Contains(name, "RET-") || quantity != 1 || preorder != 0 || price != 7501 {
		t.Fatalf("order line %s %s qty=%d preorder=%d price=%d", savedSKU, name, quantity, preorder, price)
	}
	var reserves int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM cashier_stock_reservations r JOIN orders o ON o.id=r.order_id WHERE o.email=$1`, email).Scan(&reserves); err != nil {
		t.Fatal(err)
	}
	if reserves != 0 {
		t.Fatal("discount-only pickup reserved ordinary inventory")
	}
	if _, err = pool.Exec(ctx, `UPDATE orders SET status='cancelled' WHERE email=$1`, email); err != nil {
		t.Fatal(err)
	}
	checkCart(true)
	if _, err = svc.Create(ctx, input); err != nil {
		t.Fatalf("checkout after cancellation: %v", err)
	}
	checkCart(false)
}
