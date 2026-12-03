package procurement

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestUnifiedReceivedPublicationPreservesReceiptAndGuardsQueuedPrices(t *testing.T) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CRM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store := NewPostgresStore(pool).WithFileStorage(newPrivateTestFileStorage())
	settings, err := store.loadSettings(ctx)
	must(err)
	tag := fmt.Sprint(time.Now().UnixNano())
	var actorID, supplier, order, line int64
	products, variants := []int64{}, []int64{}
	keys := []string{}
	defer func() {
		if order > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM procurement_orders WHERE id=$1`, order)
		}
		if len(products) > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id=ANY($1)`, products)
		}
		if supplier > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM procurement_suppliers WHERE id=$1`, supplier)
		}
		if len(keys) > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=ANY($1)`, keys)
		}
		if actorID > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
		}
	}()
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Unified publication',now()) RETURNING id`, "unified-publish-"+tag+"@example.invalid", "+75"+tag[len(tag)-9:]).Scan(&actorID))
	actor := Actor{CustomerID: actorID, Role: "owner"}
	must(pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'international','EUR') RETURNING id`, "unified-publish-"+tag).Scan(&supplier))
	codes := []string{"X615770892", "X525558640", "X740063870"}
	for i, code := range codes {
		key := fmt.Sprintf("unified-publish-%s-%d", tag, i)
		keys = append(keys, key)
		_, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,$3)`, key, code, []string{"Calamondin D9", "Lime D9", "Lemon D9"}[i])
		must(err)
		var product, variant int64
		must(pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES($1,$1,'draft','plants') RETURNING id`, key).Scan(&product))
		products = append(products, product)
		must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,saby_id,is_active,base_price_minor) VALUES($1,'D9',$2,1,99900) RETURNING id`, product, key).Scan(&variant))
		variants = append(variants, variant)
		_, err = pool.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,status,is_primary) VALUES($1,$2,'ozon','offer_id',$3,'active',TRUE)`, product, variant, key)
		must(err)
		for _, dim := range []struct{ code, value string }{{"package_length_cm", "15"}, {"package_width_cm", "15"}, {"package_height_cm", "50"}} {
			_, err = pool.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value,source) SELECT $1,id,$3::jsonb,'import' FROM attribute_definitions WHERE code=$2`, variant, dim.code, dim.value)
			must(err)
		}
	}
	must(pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,order_number,source_kind,currency,status,exchange_rate,delivery_to_moscow_rub,calculated_at,calculation_version) VALUES($1,'8208515','manual','EUR','received',122,200900,now(),$2) RETURNING id`, supplier, settings.Version).Scan(&order))
	// Exactly the production distinction: Russian plan name, Latin invoice name.
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,invoice_raw_name,ordered_qty,invoiced_qty,unit_cost_rub,proposed_retail_rub,match_status,reconciliation_status) VALUES($1,'Цитрус микс','Citr Mix',20,20,743.12,1561,'confirmed','matched') RETURNING id`, order).Scan(&line))
	migration, err := os.ReadFile("../../../timeweb/migrations/20261019_zzz_citrus_invoice_pricing_links.sql")
	must(err)
	seed := strings.Split(strings.TrimSpace(string(migration)), "ALTER TABLE")[0]
	_, err = pool.Exec(ctx, seed)
	must(err)
	var parts, qty int
	must(pool.QueryRow(ctx, `SELECT COUNT(*),COALESCE(SUM(quantity),0) FROM procurement_pricing_line_links WHERE order_line_id=$1`, line).Scan(&parts, &qty))
	if parts != 3 || qty != 20 {
		t.Fatalf("invoice label seed failed: %d parts, %d units", parts, qty)
	}
	preview, err := loadUnifiedOrderPreview(ctx, pool, settings, order)
	must(err)
	if preview.PricedUnits != 20 || len(preview.Lines) != 3 {
		t.Fatalf("incomplete composition: %+v", preview)
	}
	for _, p := range preview.Lines {
		want := 6
		if p.VariantID == variants[0] {
			want = 8
		}
		if p.Quantity != want {
			t.Fatalf("wrong composition: %+v", p)
		}
	}
	// The same catalogue variants can be used by a purchase awaiting receipt.
	t.Run("ready order filters destinations independently", func(t *testing.T) {
		var readyOrder int64
		if err := pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,order_number,source_kind,currency,status,calculated_at,calculation_version)
			VALUES($1,'CHANNELS','manual','EUR','ready_to_receive',now(),$2) RETURNING id`, supplier, settings.Version).Scan(&readyOrder); err != nil {
			t.Fatal(err)
		}
		defer pool.Exec(ctx, `DELETE FROM procurement_orders WHERE id=$1`, readyOrder)
		wbArticle := fmt.Sprint(time.Now().UnixNano()%1000000000 + 1000000000)
		if _, err := pool.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,status,is_primary)
			VALUES($1,$2,'wildberries','nm_id',$3,'active',TRUE)`, products[0], variants[0], wbArticle); err != nil {
			t.Fatal(err)
		}
		defer pool.Exec(ctx, `DELETE FROM product_external_ids WHERE variant_id=$1 AND provider='wildberries'`, variants[0])
		// SKU 0 has a calculable WB price but no Ozon rate. The other SKU has
		// a valid Ozon price and no linked WB card.
		for i, oz := range []string{`{"missing":["нет норматива Ozon"]}`, `{"priceRub":1300,"contributionRub":90}`} {
			if _, err := pool.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,canonical_variant_id,ordered_qty,invoiced_qty,
				unit_cost_rub,proposed_retail_rub,baseline_site_price_minor,match_status,reconciliation_status,channel_quotes)
				VALUES($1,$2,$3,1,1,500,999,99900,'confirmed','matched', jsonb_build_object('wb','{"priceRub":1200,"contributionRub":80}'::jsonb,'ozon',$4::jsonb))`,
				readyOrder, keys[i], variants[i], oz); err != nil {
				t.Fatal(err)
			}
		}
		for _, test := range []struct {
			ch, reason string
			skip       int64
		}{{"wb", "Нет связи", variants[1]}, {"ozon", "нет норматива", variants[0]}} {
			b, err := store.PrepareBatch(ctx, actor, readyOrder, "prices", []string{test.ch})
			if err != nil {
				t.Fatal(err)
			}
			if len(b.Items) != 1 || len(b.PriceOmissions) != 1 || b.PriceOmissions[0].VariantID != test.skip || !strings.Contains(b.PriceOmissions[0].Reason, test.reason) {
				t.Fatalf("wrong %s eligibility: %+v", test.ch, b)
			}
			b, err = store.ApproveBatch(ctx, actor, b.ID, map[string]bool{test.ch: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(b.Items) != 1 || b.Items[0].Status != "queued" || len(b.PriceOmissions) != 1 {
				t.Fatalf("wrong %s upload: %+v", test.ch, b)
			}
		}
	})

	batch, err := store.PrepareBatch(ctx, actor, order, "prices", []string{"ozon"})
	must(err)
	repeated, err := store.PrepareBatch(ctx, actor, order, "prices", []string{"ozon"})
	must(err)
	if repeated.ID != batch.ID || len(batch.Items) != 3 {
		t.Fatal("preparation is not idempotent")
	}
	for _, item := range batch.Items {
		if item.Status != "draft" || item.CompareAtValue != nil || item.NewValue != 4407 {
			t.Fatalf("not an exact review-only seller price: %+v", item)
		}
	}
	if _, err = store.ApproveBatch(ctx, actor, batch.ID, map[string]bool{}); err == nil {
		t.Fatal("unconfigured channel approved")
	}
	// Packaging can change after preview. Approval must recheck current inputs.
	_, err = pool.Exec(ctx, `UPDATE variant_attribute_values SET value='40'::jsonb WHERE variant_id=$1 AND attribute_id=(SELECT id FROM attribute_definitions WHERE code='package_height_cm')`, variants[0])
	must(err)
	if _, err = store.ApproveBatch(ctx, actor, batch.ID, map[string]bool{"ozon": true}); err == nil {
		t.Fatal("stale box approved")
	}
	_, err = pool.Exec(ctx, `UPDATE variant_attribute_values SET value='50'::jsonb WHERE variant_id=$1 AND attribute_id=(SELECT id FROM attribute_definitions WHERE code='package_height_cm')`, variants[0])
	must(err)
	// Mutating an item cannot bypass the immutable snapshot either.
	_, err = pool.Exec(ctx, `UPDATE procurement_action_items SET new_value=new_value+1 WHERE id=$1`, batch.Items[0].ID)
	must(err)
	if _, err = store.ApproveBatch(ctx, actor, batch.ID, map[string]bool{"ozon": true}); err == nil {
		t.Fatal("altered proposal approved")
	}
	_, err = pool.Exec(ctx, `UPDATE procurement_action_items SET new_value=new_value-1 WHERE id=$1`, batch.Items[0].ID)
	must(err)
	approved, err := store.ApproveBatch(ctx, actor, batch.ID, map[string]bool{"ozon": true})
	must(err)
	if approved.Status != "processing" {
		t.Fatalf("not queued: %+v", approved)
	}
	for _, item := range approved.Items {
		if item.Status != "queued" {
			t.Fatalf("unexpected status: %+v", item)
		}
	}
	current, err := store.GuardClaimedPriceActions(ctx, approved.Items)
	must(err)
	if !current {
		t.Fatal("fresh prices blocked")
	}
	var unchanged bool
	must(pool.QueryRow(ctx, `SELECT o.status='received' AND o.exchange_rate=122 AND o.delivery_to_moscow_rub=200900 AND l.canonical_variant_id IS NULL AND l.unit_cost_rub=743.12 AND l.proposed_retail_rub=1561 AND l.invoiced_qty=20 FROM procurement_orders o JOIN procurement_order_lines l ON l.procurement_order_id=o.id WHERE l.id=$1`, line).Scan(&unchanged))
	if !unchanged {
		t.Fatal("publication changed receipt or acquisition cost")
	}
	var altered int
	must(pool.QueryRow(ctx, `SELECT COUNT(*) FROM product_variants WHERE id=ANY($1) AND (base_price_minor<>99900 OR current_unit_cost_rub IS NOT NULL)`, variants).Scan(&altered))
	if altered != 0 {
		t.Fatal("publication changed site prices or stock cost")
	}
	// The guard runs again immediately before an upload and stops a changed link.
	_, err = pool.Exec(ctx, `UPDATE product_external_ids SET external_id=external_id||'-changed' WHERE variant_id=$1 AND provider='ozon'`, variants[0])
	must(err)
	current, err = store.GuardClaimedPriceActions(ctx, approved.Items)
	must(err)
	if current {
		t.Fatal("changed marketplace link uploaded")
	}
	var queued int
	must(pool.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items WHERE batch_id=$1 AND status IN ('queued','processing')`, batch.ID).Scan(&queued))
	if queued != 0 {
		t.Fatal("stale uploads remained queued")
	}
	// A previously received SKU may now be disabled. It remains in the cost
	// preview but must be an explicit skipped price item, not abort the batch.
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET canonical_variant_id=$2 WHERE id=$1`, line, variants[0])
	must(err)
	_, err = pool.Exec(ctx, `UPDATE product_variants SET is_active=0 WHERE id=$1`, variants[0])
	must(err)
	var extraLine int64
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,ordered_qty,invoiced_qty,unit_cost_rub,canonical_variant_id,match_status,reconciliation_status) VALUES($1,'Active SKU',1,1,743.12,$2,'confirmed','matched') RETURNING id`, order, variants[1]).Scan(&extraLine))
	inactive, err := store.PrepareBatch(ctx, actor, order, "prices", []string{"ozon"})
	must(err)
	if len(inactive.Items) != 1 || len(inactive.PriceOmissions) != 1 || inactive.PriceOmissions[0].VariantID != variants[0] ||
		!strings.Contains(inactive.PriceOmissions[0].Reason, "отключён") {
		t.Fatalf("disabled variant should be reported separately: %+v", inactive)
	}
	approvedInactive, err := store.ApproveBatch(ctx, actor, inactive.ID, map[string]bool{"ozon": true})
	must(err)
	if len(approvedInactive.Items) != 1 || approvedInactive.Items[0].Status != "queued" || len(approvedInactive.PriceOmissions) != 1 {
		t.Fatalf("inactive SKU queued or active SKU lost: %+v", approvedInactive)
	}

	// Jobs approved before the rollout carried unlinked/archived rows as
	// skipped items in the immutable snapshot. The eligible action still runs.
	_, err = pool.Exec(ctx, `WITH legacy_item AS (
		SELECT (unified_price_snapshot->'items'->0)||jsonb_build_object('variantId',$2::bigint,'lineId',$3::bigint,
			'article',$4::text,'blockReason','Архив') AS x FROM procurement_action_batches WHERE id=$1
	) UPDATE procurement_action_batches b SET unified_price_snapshot=jsonb_set(unified_price_snapshot,'{items}',
		jsonb_build_array(legacy_item.x)||(unified_price_snapshot->'items')),price_omissions='[]' FROM legacy_item WHERE b.id=$1`,
		inactive.ID, variants[0], line, keys[0])
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,external_article,new_value,status,error_message,pricing_variant_id)
		VALUES($1,$2,'ozon',$3,$4,'skipped','Архив',$5)`, inactive.ID, line, keys[0], approvedInactive.Items[0].NewValue, variants[0])
	must(err)
	current, err = store.GuardClaimedPriceActions(ctx, approvedInactive.Items)
	must(err)
	if !current {
		t.Fatal("legacy skipped row prevented a previously approved valid price")
	}
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET canonical_variant_id=NULL WHERE id=$1`, line)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE product_variants SET is_active=1 WHERE id=$1`, variants[0])
	must(err)
	// A historical failed upload stays visible but cannot occupy the active
	// batch slot forever when the owner prepares a replacement price list.
	var historicalBatch, historicalItem int64
	must(pool.QueryRow(ctx, `INSERT INTO procurement_action_batches(procurement_order_id,kind,channel,status,created_by) VALUES($1,'prices','wb','partially_completed',$2) RETURNING id`, order, actorID).Scan(&historicalBatch))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,external_article,new_value,status,error_message) VALUES($1,$2,'wb','123456',999,'failed','Historical marketplace rejection') RETURNING id`, historicalBatch, line).Scan(&historicalItem))
	// No WB link means no external action and no empty draft to approve.
	if _, err = store.PrepareBatch(ctx, actor, order, "prices", []string{"wb"}); err == nil || !strings.Contains(err.Error(), "Нет связи") {
		t.Fatalf("unlinked list did not explain its omission: %v", err)
	}
	var drafts int
	must(pool.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_batches WHERE procurement_order_id=$1 AND channel='wb' AND status='draft'`, order).Scan(&drafts))
	if drafts != 0 {
		t.Fatal("empty draft was saved")
	}
	// Add a real WB link for just one SKU. Its oversized box has no Ozon
	// tariff, while the independent WB per-litre calculation is valid.
	article := fmt.Sprint(time.Now().UnixNano()%1000000000 + 1000000000)
	_, err = pool.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,status,is_primary)
		VALUES($1,$2,'wildberries','nm_id',$3,'active',TRUE)`, products[1], variants[1], article)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE variant_attribute_values SET value='190'::jsonb WHERE variant_id=$1 AND attribute_id IN
		(SELECT id FROM attribute_definitions WHERE code IN ('package_width_cm','package_height_cm'))`, variants[1])
	must(err)
	wb, err := store.PrepareBatch(ctx, actor, order, "prices", []string{"wb"})
	must(err)
	if len(wb.Items) != 1 || wb.Items[0].ExternalArticle != article || wb.Items[0].NewValue <= 0 || len(wb.PriceOmissions) != 2 {
		t.Fatalf("valid WB price was lost or an unlinked row included: %+v", wb)
	}
	var preserved bool
	must(pool.QueryRow(ctx, `SELECT b.status='cancelled' AND i.status='failed' AND i.error_message='Historical marketplace rejection' FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id WHERE i.id=$1`, historicalItem).Scan(&preserved))
	if !preserved {
		t.Fatal("replacement erased historical outcome")
	}
	if _, err = store.RetryBatch(ctx, actor, historicalBatch, map[string]bool{"wb": true}); err == nil {
		t.Fatal("superseded historical upload can still be retried")
	}
	approvedWB, err := store.ApproveBatch(ctx, actor, wb.ID, map[string]bool{"wb": true})
	must(err)
	if len(approvedWB.Items) != 1 || approvedWB.Items[0].Status != "queued" {
		t.Fatalf("valid WB SKU not queued: %+v", approvedWB)
	}
	current, err = store.GuardClaimedPriceActions(ctx, approvedInactive.Items)
	must(err)
	if current {
		t.Fatal("obsolete Ozon payload could still be sent")
	}
	ozon, err := store.PrepareBatch(ctx, actor, order, "prices", []string{"ozon"})
	must(err)
	if len(ozon.Items) != 2 || len(ozon.PriceOmissions) != 1 || ozon.PriceOmissions[0].VariantID != variants[1] || !strings.Contains(ozon.PriceOmissions[0].Reason, "норматива Ozon") {
		t.Fatalf("linked oversized Ozon SKU blocked valid rows or disappeared without a reason: %+v", ozon)
	}
}
