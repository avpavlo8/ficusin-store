package admin

import (
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWBCheckPriceReadbackLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated database")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pool, err := pgxpool.New(ctx, dsn)
	must(err)
	defer pool.Close()
	var db string
	must(pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db))
	if db != "ficusin_local_publisher_test" {
		t.Fatal("requires isolated database")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tx, err := pool.Begin(ctx)
	must(err)
	defer tx.Rollback(ctx)
	exec := func(s string, args ...any) { t.Helper(); _, err := tx.Exec(ctx, s, args...); must(err) }
	var pid, v int64
	must(tx.QueryRow(ctx, `INSERT INTO products(name,slug,status,category_id) VALUES('WB proof',$1,'draft',(SELECT id FROM categories WHERE name='Растения' ORDER BY id LIMIT 1)) RETURNING id`, fmt.Sprintf("wb-proof-%d", time.Now().UnixNano())).Scan(&pid))
	must(tx.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor,is_active) VALUES($1,'D10',100000,1) RETURNING id`, pid).Scan(&v))
	ids := ce.RemoteIDs{ProductID: "900701130", OfferID: "самшит 25", Barcode: "2049809422178"}
	exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,barcode) VALUES($1,'wb','mock',$2,$3,$4)`, v, ids.ProductID, ids.OfferID, ids.Barcode)
	for _, c := range []string{"package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm"} {
		exec(`INSERT INTO variant_attribute_values(variant_id,attribute_id,value) SELECT $1,id,'20'::jsonb FROM attribute_definitions WHERE code=$2 ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, v, c)
	}
	first, err := wbReadbackPrice(ctx, tx, v, "mock", ids)
	must(err)
	if first == nil || first.SellerMinor() <= 0 {
		t.Fatal("missing automatic target")
	}
	exec(`UPDATE product_variants SET base_price_minor=200000 WHERE id=$1`, v)
	second, err := wbReadbackPrice(ctx, tx, v, "mock", ids)
	must(err)
	if second == nil || second.SellerMinor() <= first.SellerMinor() {
		t.Fatal("stale target")
	}
	ids.Barcode = "changed"
	if _, err := wbReadbackPrice(ctx, tx, v, "mock", ids); err == nil {
		t.Fatal("changed seller barcode")
	}
	var jobs int
	must(tx.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1`, v).Scan(&jobs))
	if jobs != 0 {
		t.Fatal("readback scheduled a price write")
	}
}
