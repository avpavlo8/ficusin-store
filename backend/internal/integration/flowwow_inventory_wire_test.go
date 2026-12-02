package integration_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/flowwow"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestUpgradedFlowwowStockWorkerNeverCallsPriceAPI(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var database string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil || database != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", err)
	}
	if err := migrate.Apply(ctx, pool, "../../../timeweb/migrations"); err != nil {
		t.Fatal(err)
	}

	var product, variant int64
	if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status) VALUES('Wire probe',$1,'published') RETURNING id`, fmt.Sprintf("fw-wire-%d", time.Now().UnixNano())).Scan(&product); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product)
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor) VALUES($1,'D13',100000) RETURNING id`, product).Scan(&variant); err != nil {
		t.Fatal(err)
	}
	client := integration.NewFlowwowInventoryWireProbe(t)
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','live','8000000001','STG-PRICE-1')`, variant); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", variant)
	// Receipt written by the previous worker, before synced_remote_id existed.
	if _, err := pool.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,shop_id,offer_id,stock,price_minor,synced_at) VALUES($1,$2,'STG-PRICE-1',4,50200,now())`, variant, client.ShopID()); err != nil {
		t.Fatal(err)
	}
	service := &flowwow.Service{Pool: pool, Client: client, Mode: "live"}
	// Seed a seller card with a different price via the emulator's read fixture.
	if _, _, err := client.Products(ctx, map[string]any{"productIds": []int64{8000000001}}); err != nil {
		t.Fatal(err)
	}
	if err := service.InventoryStep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE product_variants SET is_active=0 WHERE id=$1", variant); err != nil {
		t.Fatal(err)
	}
	if err := service.InventoryStep(ctx); err != nil {
		t.Fatal(err)
	}
	cards, _, err := client.Products(ctx, map[string]any{"productIds": []int64{8000000001}})
	if err != nil || len(cards) != 1 || cards[0].Price != "1490.99" || cards[0].Stock != 0 || cards[0].IsActive == nil || *cards[0].IsActive {
		t.Fatalf("expected hidden, zero-stock card with original seller price, got %+v err=%v", cards, err)
	}
}
