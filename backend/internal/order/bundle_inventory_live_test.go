package order

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBundleInventoryLiveDatabase(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires PostgreSQL")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(query string, args ...any) int64 {
		t.Helper()
		var result int64
		if err := tx.QueryRow(ctx, query, args...).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	w := id(`INSERT INTO warehouses(saby_id,name,city,address,is_active) VALUES('saby-ryazan-main','Main','Ryazan','Test',1) ON CONFLICT(saby_id) DO UPDATE SET is_active=1 RETURNING id`)
	product := id(`INSERT INTO products(name,slug,saby_fields) VALUES('Plant','kit-stock-test',ARRAY['stock']) RETURNING id`)
	variant := func(code string, qty int) int64 {
		exec(`INSERT INTO saby_nomenclature(saby_id,name,balance) VALUES($1,'Plant',$2)`, code, qty)
		v := id(`INSERT INTO product_variants(product_id,saby_id,label,base_price_minor) VALUES($1,$2,'D6',82100) RETURNING id`, product, code)
		exec(`INSERT INTO inventory(variant_id,warehouse_id,available_qty) VALUES($1,$2,$3)`, v, w, qty)
		return v
	}
	a, b, k := variant("test-part-a", 24), variant("test-part-b", 5), variant("test-kit", 0)
	c := variant("test-part-c", 7)
	exec(`INSERT INTO variant_bundle_parts VALUES($1,$2,1),($1,$3,1),($1,$4,1)`, k, a, b, c)
	exec(`UPDATE product_variants SET bundle_discount=10 WHERE id=$1`, k)
	check := func(v, want int64) {
		t.Helper()
		if got := id(`SELECT available_qty-reserved_qty FROM order_sale_inventory WHERE variant_id=$1 AND warehouse_id=$2`, v, w); got != want {
			t.Fatalf("variant %d got %d want %d", v, got, want)
		}
	}
	check(k, 5)
	exec(`UPDATE inventory SET available_qty=3 WHERE variant_id=$1`, c)
	check(k, 3)
	exec(`UPDATE inventory SET available_qty=0 WHERE variant_id=$1`, b)
	check(k, 0)
	exec(`UPDATE inventory SET available_qty=5 WHERE variant_id=$1`, b)
	exec(`UPDATE inventory SET available_qty=7 WHERE variant_id=$1`, c)
	check(k, 5)
	order := id(`INSERT INTO orders(order_number,customer_name,phone,email,address,comment,delivery_method,delivery_fee,subtotal,total) VALUES('KIT-STOCK-TEST','Kit','+70000000000','test@example.invalid','','','pickup',0,100,100) RETURNING id`)
	reservation := id(`INSERT INTO cashier_stock_reservations(order_id,warehouse_id) VALUES($1,$2) RETURNING id`, order, w)
	exec(`INSERT INTO cashier_stock_layers(reservation_id,variant_id,quantity) VALUES($1,$2,1)`, reservation, k)
	check(k, 4)
	check(a, 23)
	check(b, 4)
	check(c, 6)
	exec(`UPDATE cashier_stock_reservations SET cancelled_at=NOW() WHERE id=$1`, reservation)
	check(k, 5)
	check(a, 24)
	check(b, 5)
	check(c, 7)
	exec(`DELETE FROM variant_bundle_parts WHERE bundle_id=$1 AND component_id IN ($2,$3)`, k, b, c)
	exec(`UPDATE variant_bundle_parts SET quantity=3 WHERE bundle_id=$1`, k)
	check(k, 8)
	parts, err := checkoutParts(ctx, tx, []int64{k, a})
	if err != nil {
		t.Fatal(err)
	}
	used := map[int64]int{}
	if short, err := consumeComponents(ctx, tx, purchasableItem{VariantID: k, Quantity: 8}, parts, used); short || err != nil {
		t.Fatalf("full kit cart: %v %v", short, err)
	}
	if short, err := consumeComponents(ctx, tx, purchasableItem{VariantID: a, Quantity: 1}, parts, used); !short || err != nil {
		t.Fatalf("shared component: %v %v", short, err)
	}
	exec(`UPDATE cashier_stock_reservations SET cancelled_at=NULL WHERE id=$1`, reservation)
	check(k, 7)
	check(a, 21)
	if got := id(`SELECT order_sale_owned_quantity($1,$2,$3)`, order, w, k); got != 1 {
		t.Fatalf("owned %d", got)
	}
	exec(`UPDATE cashier_stock_reservations SET cancelled_at=NOW() WHERE id=$1`, reservation)
	check(k, 8)
	exec(`INSERT INTO variant_bundle_parts VALUES($1,$2,1)`, k, b)
	check(k, 5)
	exec(`UPDATE inventory SET available_qty=11 WHERE variant_id=$1`, a)
	check(k, 3)
	exec(`UPDATE inventory SET synced_at=NOW()-INTERVAL '3 hours' WHERE variant_id=$1`, b)
	check(k, 0)
	exec(`DELETE FROM inventory WHERE variant_id=$1`, b)
	check(k, 0)
}
