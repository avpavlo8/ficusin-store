package admin

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	fw "github.com/avpavlo8/ficusin-store/backend/internal/flowwow"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFlowwowPublicationLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	var db string
	if e = pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db); e != nil || db != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", e)
	}
	if e = migrate.Apply(ctx, pool, "../../../timeweb/migrations"); e != nil {
		t.Fatal(e)
	}
	tag := fmt.Sprint(time.Now().UnixNano())
	var customer int64
	if e = pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Flowwow test',NOW()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&customer); e != nil {
		t.Fatal(e)
	}
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	p, e := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Flowwow site " + tag, Description: "Site description", PriceMinor: 123400, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13, "height_cm": 30}})
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_price_publications WHERE product_id=$1`, p.ID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, p.ID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, p.ID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, customer)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, p.ID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, customer)
	}()
	variants, e := repo.ListProductVariants(ctx, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	id := variants[0].ID
	const oldCover, newCover = "https://images.example.test/old-cover.jpg", "https://images.example.test/new-cover.jpg"
	const variantPhoto = "https://images.example.test/variant-photo.jpg"
	if _, e = pool.Exec(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,sort_order,is_primary) VALUES
		($1,NULL,$3,0,1),($1,NULL,'https://images.example.test/shared-extra.jpg',0,0),($1,$2,$4,1,1)`, p.ID, id, oldCover, variantPhoto); e != nil {
		t.Fatal(e)
	}
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: id, Saby: EditorSaby{Mode: "create", Category: EditorCategory{ID: "local"}, Folder: EditorCategory{ID: "local"}}, Marketplace: EditorMarketplace{Name: "Must not replace site name", Description: "Must not replace site description"}, Flowwow: EditorChannel{Enabled: true, Mode: "create", PriceMinor: 167890, Category: EditorCategory{ID: "101"}, Attributes: map[string]any{"stock": 3, "height": map[string]any{"val": 30, "measure": 3}}}}}}
	// A linked marketplace with a missing price must not block a Flowwow-only save.
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'ozon','mock',$2,$2),($1,'wb','mock',$2,$2)`, id, tag); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e == nil {
		t.Fatal("ordinary multi-channel save must still require linked marketplace prices")
	}
	plan.FlowwowOnly = true
	view, e := repo.SaveEditorPlan(ctx, actor, p.ID, plan, true)
	if e != nil {
		t.Fatal(e)
	}
	if view.Config.FlowwowOnly || len(view.Publications) != 1 || view.Publications[0].Channel != "flowwow" {
		t.Fatalf("Flowwow-only save must queue only Flowwow and remain one-time: %+v", view)
	}
	plan.FlowwowOnly = false
	if _, e = pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel IN ('ozon','wb')`, id); e != nil {
		t.Fatal(e)
	}
	client := integration.NewMockFlowwowClient()
	// At creation time Saby need not have published its first balance yet.
	mockService := &fw.Service{Pool: pool, Client: client, Mode: "mock"}
	if e = ce.PublicationStep(ctx, pool, ce.ChannelPublishers{"flowwow": mockService}, "mock"); e != nil {
		t.Fatal(e)
	}
	var waitingStatus, waitingMessage string
	if e = pool.QueryRow(ctx, `SELECT status,message FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&waitingStatus, &waitingMessage); e != nil || waitingStatus != "prepared" || !strings.Contains(waitingMessage, "ждём доступный остаток") {
		t.Fatalf("waiting for stock: %s %s %v", waitingStatus, waitingMessage, e)
	}
	sabyID := "flowwow-test-" + tag
	if _, e = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name) VALUES($1,'Test source')`, sabyID); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, sabyID)
	if _, e = pool.Exec(ctx, `UPDATE products SET status='published',saby_fields=ARRAY['stock'] WHERE id=$1`, p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET saby_id=$2,is_active=1 WHERE id=$1`, id, sabyID); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO inventory(variant_id,warehouse_id,available_qty,reserved_qty,synced_at) SELECT $1,id,5,0,NOW() FROM warehouses WHERE saby_id='saby-ryazan-main' ON CONFLICT(warehouse_id,variant_id) DO UPDATE SET available_qty=5,reserved_qty=0,synced_at=NOW()`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at=NOW() WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	publisher := ce.ChannelPublishers{"flowwow": mockService}
	for i := 0; i < 4; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	var status, remote, offer string
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&status); e != nil || status != "synced" {
		t.Fatalf("status %s %v", status, e)
	}
	if e = pool.QueryRow(ctx, `SELECT remote_id,offer_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='mock'`, id).Scan(&remote, &offer); e != nil {
		t.Fatal(e)
	}
	items, _, e := client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Name != p.Name || items[0].Description != "Site description" || items[0].Stock != 5 || items[0].Price != "1678.90" ||
		!slices.Equal(items[0].Images, []string{oldCover, variantPhoto}) {
		t.Fatalf("site content, stock and independent initial price %+v %v", items, e)
	}
	// Unchecked saves keep the link without publishing content.
	plan.Variants[0].Flowwow.Enabled = false
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=234567 WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Price != "1678.90" {
		t.Fatalf("unchecked save changed Flowwow: %+v %v", items, e)
	}
	plan.Variants[0].Flowwow.Enabled = true
	view, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true)
	if e != nil || len(view.Config.Variants) != 1 || view.Config.Variants[0].Flowwow.Enabled {
		t.Fatalf("save selection persisted: %+v %v", view.Config, e)
	}
	lockedAttempts := 0
	withLock := ce.ChannelPublishers{"flowwow": editorPublisherFunc(func(ctx context.Context, channel string, request ce.Request, progress ce.Progress) (ce.Result, error) {
		if progress.Stage != "update" {
			return mockService.Advance(ctx, channel, request, progress)
		}
		lockedAttempts++
		now := time.Now()
		progress.FlowwowLockedSince = &now
		return ce.Result{Progress: progress, Status: "queued", RetryAfter: 2 * time.Minute}, nil
	})}
	for range 2 {
		if e = ce.PublicationStep(ctx, pool, withLock, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	// Save the identical plan again while the lock delay is active.
	plan.Variants[0].Flowwow.Enabled = true
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	if e = ce.PublicationStep(ctx, pool, withLock, "mock"); e != nil {
		t.Fatal(e)
	}
	var retryScheduled bool
	if e = pool.QueryRow(ctx, `SELECT status='queued' AND next_attempt_at > NOW()+INTERVAL '1 minute'
		FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&retryScheduled); e != nil || !retryScheduled {
		t.Fatalf("Flowwow retry was not scheduled with a delay: %v", e)
	}
	if lockedAttempts != 1 {
		t.Fatalf("expected one rejected write before the retry delay, got %d", lockedAttempts)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at=NOW() WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || fmt.Sprint(items[0].ProductID) != remote || items[0].Price != "1678.90" {
		t.Fatalf("linked update %+v %v", items, e)
	}

	// The stored Flowwow connection can be reused after the
	// main branch's permission split, without changing channel identity or price.
	if _, e = pool.Exec(ctx, `UPDATE products SET description='Administrator saved content' WHERE id=$1`, p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_media SET object_key=$3 WHERE product_id=$1 AND object_key=$2`, p.ID, oldCover, newCover); e != nil {
		t.Fatal(e)
	}
	syncResult, e := repo.SyncExistingEditorPlan(ctx, Actor{CustomerID: customer, Role: RoleAdministrator}, p.ID, id)
	if e != nil || syncResult.Queued < 1 {
		t.Fatalf("stored Flowwow sync %+v %v", syncResult, e)
	}
	for i := 0; i < 3; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Description != "Administrator saved content" || fmt.Sprint(items[0].ProductID) != remote ||
		!slices.Equal(items[0].Images, []string{newCover, variantPhoto}) {
		t.Fatalf("stored content sync %+v %v", items, e)
	}
	// Confirm only Flowwow while a Flowwow content publication is pending.
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'ozon','mock',$2,$2),($1,'wb','mock',$2,$2)`, id, tag); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.SyncExistingEditorPlan(ctx, Actor{CustomerID: customer, Role: RoleAdministrator}, p.ID, id); e != nil {
		t.Fatal(e)
	}
	jobs, e := repo.ConfirmMarketplacePrices(ctx, actor, p.ID, 0, []MarketplacePriceVariant{{
		VariantID: id, SitePriceMinor: 234567, Prices: []MarketplacePriceChoice{{Channel: "flowwow", PriceMinor: 812345}},
	}})
	if e != nil || len(jobs) != 1 {
		t.Fatalf("confirm Flowwow only: %v %v", jobs, e)
	}
	if _, e = pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel IN ('ozon','wb')`, id); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 6; i++ {
		if _, e = pool.Exec(ctx, `UPDATE catalog_editor_price_publications SET next_attempt_at=NOW() WHERE id=$1`, jobs[0]); e != nil {
			t.Fatal(e)
		}
		if e = ce.PricePublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	var priceStatus string
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_price_publications WHERE id=$1`, jobs[0]).Scan(&priceStatus); e != nil || priceStatus != "synced" {
		t.Fatalf("selected price not confirmed behind content: %q %v", priceStatus, e)
	}
	var unselected int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE product_id=$1 AND approved_at IS NOT NULL AND channel<>'flowwow'`, p.ID).Scan(&unselected); e != nil || unselected != 0 {
		t.Fatalf("unselected prices were approved: %d %v", unselected, e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Price != "8123.45" {
		t.Fatalf("approved separate Flowwow price: %+v %v", items, e)
	}

	var supplierID, orderID int64
	if e = pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'domestic','RUB') RETURNING id`, "Flowwow "+tag).Scan(&supplierID); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, `DELETE FROM procurement_suppliers WHERE id=$1`, supplierID)
	if e = pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,currency,status) VALUES($1,'RUB','received') RETURNING id`, supplierID).Scan(&orderID); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, `DELETE FROM procurement_orders WHERE id=$1`, orderID)
	if _, e = pool.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,canonical_variant_id,raw_name,invoiced_qty,match_status)
		VALUES($1,$2,'Matched Flowwow unit',1,'confirmed')`, orderID, id); e != nil {
		t.Fatal(e)
	}
	quoted, e := repo.ProcurementFlowwowPrices(ctx, actor, orderID)
	if e != nil || len(quoted) != 1 || quoted[0].VariantID != id || quoted[0].PriceMinor != 812345 {
		t.Fatalf("procurement Flowwow candidates: %+v %v", quoted, e)
	}
	if _, e = repo.ConfirmMarketplacePrices(ctx, actor, 0, orderID, []MarketplacePriceVariant{{
		VariantID: id, SitePriceMinor: 234567, Prices: []MarketplacePriceChoice{{Channel: "wb", PriceMinor: 480000}},
	}}); e == nil {
		t.Fatal("order's Flowwow endpoint accepted another channel")
	}
	jobs, e = repo.ConfirmMarketplacePrices(ctx, actor, 0, orderID, []MarketplacePriceVariant{{
		VariantID: id, SitePriceMinor: 234567, Prices: []MarketplacePriceChoice{{Channel: "flowwow", PriceMinor: 820017}},
	}})
	if e != nil || len(jobs) != 1 {
		t.Fatalf("confirm order Flowwow price: %v %v", jobs, e)
	}
	for i := 0; i < 3; i++ {
		if _, e = pool.Exec(ctx, `UPDATE catalog_editor_price_publications SET next_attempt_at=NOW() WHERE id=$1`, jobs[0]); e != nil {
			t.Fatal(e)
		}
		if e = ce.PricePublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Price != "8200.17" {
		t.Fatalf("confirmed order price not applied: %+v %v", items, e)
	}

	var leaked int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM product_external_ids WHERE variant_id=$1 AND provider IN ('flowwow','wildberries','ozon')`, id).Scan(&leaked); e != nil || leaked != 0 {
		t.Fatal("mock IDs leaked", leaked, e)
	}

	// Exercise the inventory worker with a network-isolated API adapter and live
	// receipt namespace. A stale Saby snapshot must send zero, not its old balance.
	if _, e = pool.Exec(ctx, `INSERT INTO inventory(variant_id,warehouse_id,available_qty,reserved_qty,synced_at) SELECT $1,id,5,0,NOW() FROM warehouses WHERE saby_id='saby-ryazan-main' ON CONFLICT(warehouse_id,variant_id) DO UPDATE SET available_qty=5,reserved_qty=0,synced_at=NOW()`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','live',$2,$3)`, id, remote, offer); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET execution_mode='live' WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	service := &fw.Service{Pool: pool, Client: client, Mode: "live"}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 5 || items[0].IsActive == nil || !*items[0].IsActive {
		t.Fatalf("fresh stock %+v %v", items, e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET preserve_price=true WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='live'`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE inventory SET available_qty=0,synced_at=NOW() WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 0 || items[0].IsActive == nil || *items[0].IsActive || items[0].Price != "8200.17" {
		t.Fatalf("fresh zero must hide and preserve price %+v %v", items, e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET preserve_price=false WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='live'`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE inventory SET available_qty=5,synced_at=NOW()-INTERVAL '3 hours' WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=345678 WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 0 || items[0].Price != "8200.17" || items[0].IsActive == nil || *items[0].IsActive {
		t.Fatalf("stale stock/price %+v %v", items, e)
	}
	if _, e = pool.Exec(ctx, `UPDATE inventory SET available_qty=7,synced_at=NOW() WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 7 || items[0].IsActive == nil || !*items[0].IsActive || items[0].Price != "8200.17" {
		t.Fatalf("confirmed restock did not restore the card and preserve the price: %+v %v", items, e)
	}
	var hiddenID string
	if e = pool.QueryRow(ctx, `SELECT hidden_remote_id FROM flowwow_inventory_sync WHERE variant_id=$1`, id).Scan(&hiddenID); e != nil || hiddenID != "" {
		t.Fatalf("restored card still marked hidden: %q %v", hiddenID, e)
	}

	if e = pool.QueryRow(ctx, `SELECT last_error FROM flowwow_inventory_sync WHERE variant_id=$1`, id).Scan(&status); e != nil || status != "" {
		t.Fatal("inventory failed", status, e)
	}
	if _, e = pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND execution_mode='live'`, id); e != nil {
		t.Fatal(e)
	}
	repo.WithEditorPublicationMode("disabled")
	plan.Variants[0].Flowwow.Enabled = true
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	if e = ce.PublicationStep(ctx, pool, publisher, "live"); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&status); e != nil || status != "prepared" {
		t.Fatal("disabled preparation was promoted", status, e)
	}
}
