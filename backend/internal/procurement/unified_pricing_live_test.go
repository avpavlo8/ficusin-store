package procurement

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"math"
	"os"
	"testing"
	"time"
)

func TestUnifiedPreviewAndCalculationUseSameWeightedCostWithoutPublishing(t *testing.T) {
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
	live, err := NewPostgresStore(pool).WithFileStorage(newPrivateTestFileStorage()).loadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !validateUnified(live.Economics.Unified, live.Economics.Channels, live.TaxRate) {
		t.Fatal("migrated pricing settings cannot calculate")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	tag := fmt.Sprint(time.Now().UnixNano())
	key := "unified-" + tag
	var product, variant, supplier, order int64
	must(tx.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES('Unified pricing test',$1,'draft','plants') RETURNING id`, key).Scan(&product))
	must(tx.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,saby_id,is_active,base_price_minor) VALUES($1,'D12',$2,1,99900) RETURNING id`, product, key).Scan(&variant))
	_, err = tx.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name) VALUES($1,'Unified pricing test')`, key)
	must(err)
	_, err = tx.Exec(ctx, `INSERT INTO procurement_pricing_packages(variant_id,dimensions) VALUES($1,'{"lengthCm":15,"widthCm":15,"heightCm":40,"source":"Test evidence"}')`, variant)
	must(err)
	must(tx.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'domestic','RUB') RETURNING id`, key).Scan(&supplier))
	must(tx.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,order_number,source_kind,currency,status) VALUES($1,$2,'manual','RUB','received') RETURNING id`, supplier, key).Scan(&order))
	for _, v := range []struct {
		qty  int
		cost float64
	}{{2, 100}, {1, 400}} {
		_, err = tx.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,canonical_variant_id,saby_id,raw_name,ordered_qty,invoiced_qty,unit_cost_rub,match_status,reconciliation_status) VALUES($1,$2,$3,'Unified pricing test',$4,$4,$5,'confirmed','matched')`, order, variant, key, v.qty, v.cost)
		must(err)
	}
	s := unifiedSettings(t)
	s.Version = 123
	var before int
	must(tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items`).Scan(&before))
	preview, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if len(preview.Lines) != 1 || preview.Units != 3 || preview.PricedUnits != 3 || preview.Lines[0].CostRUB != 200 || preview.ContributionRUB != 360 {
		t.Fatalf("wrong weighted preview: %+v", preview)
	}
	must(saveUnifiedOrderQuotes(ctx, tx, s, order))
	rows, err := tx.Query(ctx, `SELECT channel_quotes,unit_cost_rub::float8 FROM procurement_order_lines WHERE procurement_order_id=$1 ORDER BY id`, order)
	must(err)
	for rows.Next() {
		var quotes map[string]ChannelQuote
		var cost float64
		must(rows.Scan(&quotes, &cost))
		if *quotes["ozon"].PriceRUB != *preview.Lines[0].Quotes["ozon"].PriceRUB || math.Abs(*quotes["ozon"].ContributionRUB-120) > 1 {
			t.Fatal("preview differs from saved proposals")
		}
		if cost != 100 && cost != 400 {
			t.Fatal("acquisition costs changed")
		}
	}
	rows.Close()
	must(rows.Err())
	var after int
	var price int64
	must(tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items`).Scan(&after))
	must(tx.QueryRow(ctx, `SELECT base_price_minor FROM product_variants WHERE id=$1`, variant).Scan(&price))
	if before != after || price != 99900 {
		t.Fatal("preview/calculation published a price or enqueued work")
	}
	// A complete PIM box wins; importing MP evidence must not change PIM.
	for _, code := range []string{"package_length_cm", "package_width_cm", "package_height_cm"} {
		_, err = tx.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value,source) SELECT $1,id,'10'::jsonb,'import' FROM attribute_definitions WHERE code=$2 ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, variant, code)
		must(err)
	}
	boxes, err := loadPricingPackages(ctx, tx, []int64{variant})
	must(err)
	if boxes[variant].Liters() != 1 || boxes[variant].Source != "PIM сайта: летняя упаковка" {
		raw, _ := json.Marshal(boxes)
		t.Fatalf("ignored PIM: %s", raw)
	}
	// The hourly worker must preserve the procurement target while the applied
	// retail and parcel match, even if reversing retail would add a ruble.
	_, err = tx.Exec(ctx, "SAVEPOINT approved_prices")
	must(err)
	var batch int64
	_, err = tx.Exec(ctx, `UPDATE procurement_orders SET calculated_at=now(),calculation_version=$2 WHERE id=$1`, order, live.Version)
	must(err)
	must(tx.QueryRow(ctx, `INSERT INTO procurement_action_batches(procurement_order_id,kind,channel,status,approved_at,calculated_at,calculation_version)
	VALUES($1,'prices','site','completed',now(),now(),$2) RETURNING id`, order, live.Version).Scan(&batch))
	quotes := UnifiedChannelQuotes(live, 200, boxes[variant])
	encoded, err := json.Marshal(quotes)
	must(err)
	retail := *quotes["site"].PriceRUB
	_, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET channel_quotes=$2,proposed_retail_rub=$3 WHERE procurement_order_id=$1`, order, encoded, retail)
	must(err)
	_, err = tx.Exec(ctx, `INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,external_article,new_value,status)
	SELECT $1,min(id),'site','fixture',$3,'completed' FROM procurement_order_lines WHERE procurement_order_id=$2`, batch, order, retail)
	must(err)
	for _, channel := range []string{"wb", "ozon"} {
		price, compare, ok, err := EditorRetailMarketplacePrice(ctx, tx, variant, channel, retail*100)
		must(err)
		if !ok || price != *quotes[channel].PriceRUB*100 || compare != 0 {
			t.Fatalf("approved %s quote lost: %d / %d", channel, price, compare)
		}
		price, _, ok, err = EditorRetailMarketplacePrice(ctx, tx, variant, channel, (retail+100)*100)
		must(err)
		if !ok || price == *quotes[channel].PriceRUB*100 {
			t.Fatal("stale procurement quote used for changed retail")
		}
	}
	_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT approved_prices")
	must(err)
	// Winter pricing must not reuse a summer box or seasonless marketplace evidence.
	_, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('cdek.packaging_season','winter') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`)
	must(err)
	boxes, err = loadPricingPackages(ctx, tx, []int64{variant})
	must(err)
	if boxes[variant] != nil {
		t.Fatal("winter pricing fell back to summer dimensions")
	}
	for _, code := range []string{"package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm"} {
		_, err = tx.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value,source) SELECT $1,id,'20'::jsonb,'import' FROM attribute_definitions WHERE code=$2 ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, variant, code)
		must(err)
	}
	boxes, err = loadPricingPackages(ctx, tx, []int64{variant})
	must(err)
	if boxes[variant] == nil || boxes[variant].Liters() != 8 {
		t.Fatal("winter pricing ignored winter dimensions")
	}
	_, err = tx.Exec(ctx, `UPDATE settings SET value='summer' WHERE key='cdek.packaging_season'`)
	must(err)
	boxes, err = loadPricingPackages(ctx, tx, []int64{variant})
	must(err)
	if boxes[variant] == nil || boxes[variant].Liters() != 1 {
		t.Fatal("summer pricing did not restore summer dimensions")
	}
	_, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET unit_cost_rub=NULL WHERE procurement_order_id=$1 AND unit_cost_rub=400`, order)
	must(err)
	missing, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if missing.Units != 3 || missing.PricedUnits != 0 || len(missing.Lines) != 1 || missing.Lines[0].Quotes["wb"].PriceRUB != nil {
		t.Fatal("missing cost was silently dropped or treated as free")
	}
	// Saby-only invoice rows must remain visible even without a site variant.
	// Equal names must not collapse unrelated rows or inflate projected profit.
	for _, qty := range []int{20, 30} {
		_, err = tx.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,ordered_qty,invoiced_qty,unit_cost_rub,match_status,reconciliation_status) VALUES($1,'Unlinked plant',$2,$2,100,'confirmed','matched')`, order, qty)
		must(err)
	}
	unlinked, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if unlinked.Units != 53 || unlinked.PricedUnits != 0 || len(unlinked.Lines) != 3 || unlinked.ContributionRUB != 0 {
		t.Fatalf("unlinked invoice rows were omitted or counted as profit: %+v", unlinked)
	}
	seen := map[int64]bool{}
	for _, line := range unlinked.Lines {
		if line.VariantID != 0 {
			continue
		}
		if line.SourceLineID == 0 || seen[line.SourceLineID] || line.Quotes["wb"].PriceRUB != nil || line.Quotes["site"].PriceRUB != nil || len(line.Quotes["ozon"].Missing) == 0 {
			t.Fatalf("missing identity lost its source or explanation: %+v", line)
		}
		seen[line.SourceLineID] = true
	}
	must(saveUnifiedOrderQuotes(ctx, tx, s, order))
	var altered int
	must(tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_order_lines WHERE procurement_order_id=$1 AND canonical_variant_id IS NULL AND proposed_retail_rub IS NOT NULL`, order).Scan(&altered))
	if len(seen) != 2 || altered != 0 {
		t.Fatal("unlinked rows received publishable prices")
	}
	// A confirmed supplier link can restore the read-only price of an already
	// received Saby-only row, without rewriting the receipt or publishing work.
	var alias int64
	must(tx.QueryRow(ctx, `INSERT INTO procurement_supplier_aliases(supplier_id,raw_name,normalized_name,matched_saby_id,match_status) VALUES($1,'Unlinked plant','unlinked plant',$2,'suggested') RETURNING id`, supplier, key).Scan(&alias))
	_, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET supplier_alias_id=$2 WHERE procurement_order_id=$1 AND canonical_variant_id IS NULL AND ordered_qty=20`, order, alias)
	must(err)
	stillMissing, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if stillMissing.PricedUnits != 0 || len(stillMissing.Lines) != 3 {
		t.Fatal("unconfirmed supplier mapping was used")
	}
	_, err = tx.Exec(ctx, `UPDATE procurement_supplier_aliases SET match_status='confirmed' WHERE id=$1`, alias)
	must(err)
	_, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET unit_cost_rub=400 WHERE procurement_order_id=$1 AND canonical_variant_id=$2 AND unit_cost_rub IS NULL`, order, variant)
	must(err)
	linked, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if linked.Units != 53 || linked.PricedUnits != 23 || len(linked.Lines) != 2 || math.Abs(linked.ContributionRUB-1560) > 0.001 {
		t.Fatalf("confirmed mapping did not restore received preview: %+v", linked)
	}
	for _, line := range linked.Lines {
		if line.VariantID == variant && (line.Quantity != 23 || math.Abs(line.CostRUB-2600.0/23) > 0.001) {
			t.Fatalf("mapped invoice costs were not weighted: %+v", line)
		}
	}
	var untouched bool
	must(tx.QueryRow(ctx, `SELECT canonical_variant_id IS NULL AND unit_cost_rub=100 AND proposed_retail_rub IS NULL FROM procurement_order_lines WHERE procurement_order_id=$1 AND supplier_alias_id=$2`, order, alias).Scan(&untouched))
	var status string
	must(tx.QueryRow(ctx, `SELECT status FROM procurement_orders WHERE id=$1`, order).Scan(&status))
	must(tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items`).Scan(&after))
	must(tx.QueryRow(ctx, `SELECT base_price_minor FROM product_variants WHERE id=$1`, variant).Scan(&price))
	if !untouched || status != "received" || after != before || price != 99900 {
		t.Fatal("read-only mapping changed receipt, retail price, or external work")
	}

	// A historical confirmed Saby row also resolves after its catalog card is
	// created later. A product-level Saby link shared by sizes is ambiguous.
	_, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET saby_id=$2 WHERE procurement_order_id=$1 AND canonical_variant_id IS NULL AND ordered_qty=30`, order, key)
	must(err)
	complete, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if complete.PricedUnits != 53 || len(complete.Lines) != 1 || math.Abs(complete.ContributionRUB-3360) > 0.001 {
		t.Fatalf("confirmed Saby identity did not restore all units: %+v", complete)
	}
	// A pricing-only distribution preserves the original receipt row and total
	// cost while assigning every confirmed component to its own SKU.
	var mixLine int64
	must(tx.QueryRow(ctx, `SELECT id FROM procurement_order_lines WHERE procurement_order_id=$1 AND ordered_qty=20 AND canonical_variant_id IS NULL`, order).Scan(&mixLine))
	parts := []struct {
		key     string
		qty     int
		variant int64
	}{{key, 8, variant}, {key + "-lime", 6, 0}, {key + "-lemon", 6, 0}}
	for i := range parts {
		part := &parts[i]
		if i > 0 {
			var p int64
			must(tx.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES($1,$1,'draft','plants') RETURNING id`, part.key).Scan(&p))
			_, err = tx.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name) VALUES($1,$1)`, part.key)
			must(err)
			must(tx.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,saby_id,is_active) VALUES($1,'D9',$2,1) RETURNING id`, p, part.key).Scan(&part.variant))
			_, err = tx.Exec(ctx, `INSERT INTO procurement_pricing_packages(variant_id,dimensions) VALUES($1,'{"lengthCm":10,"widthCm":10,"heightCm":10,"source":"test"}')`, part.variant)
			must(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO procurement_pricing_line_links(order_line_id,saby_id,quantity,source) VALUES($1,$2,$3,'owner confirmed')`, mixLine, part.key, part.qty)
		must(err)
	}
	distributed, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if distributed.Units != 53 || distributed.PricedUnits != 53 || len(distributed.Lines) != 3 || math.Abs(distributed.ContributionRUB-3360) > 0.001 {
		t.Fatalf("pricing distribution changed invoice totals: %+v", distributed)
	}
	quantities := map[int64]int{}
	for _, line := range distributed.Lines {
		quantities[line.VariantID] = line.Quantity
	}
	if quantities[variant] != 41 || quantities[parts[1].variant] != 6 || quantities[parts[2].variant] != 6 {
		t.Fatalf("wrong split: %v", quantities)
	}
	must(tx.QueryRow(ctx, `SELECT canonical_variant_id IS NULL AND unit_cost_rub=100 AND invoiced_qty=20 FROM procurement_order_lines WHERE id=$1`, mixLine).Scan(&untouched))
	if !untouched {
		t.Fatal("distribution rewrote the receipt")
	}
	// Known incorrect MP dimensions must not masquerade as a confirmed box.
	_, err = tx.Exec(ctx, `UPDATE procurement_pricing_line_links SET requires_pim_package=TRUE WHERE order_line_id=$1 AND saby_id=$2`, mixLine, parts[1].key)
	must(err)
	pendingBox, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if pendingBox.Units != 53 || pendingBox.PricedUnits != 47 {
		t.Fatal("unconfirmed packaging was priced")
	}
	for _, code := range []string{"package_length_cm", "package_width_cm", "package_height_cm"} {
		_, err = tx.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value,source) SELECT $1,id,'10'::jsonb,'import' FROM attribute_definitions WHERE code=$2`, parts[1].variant, code)
		must(err)
	}
	confirmedBox, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if confirmedBox.PricedUnits != 53 {
		t.Fatal("confirmed PIM box did not restore pricing")
	}

	_, err = tx.Exec(ctx, `UPDATE procurement_pricing_line_links SET quantity=5 WHERE order_line_id=$1 AND saby_id=$2`, mixLine, parts[2].key)
	must(err)
	incomplete, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if incomplete.Units != 53 || incomplete.PricedUnits != 33 {
		t.Fatal("partial distribution was priced or dropped units")
	}
	_, err = tx.Exec(ctx, `DELETE FROM procurement_pricing_line_links WHERE order_line_id=$1`, mixLine)
	must(err)

	_, err = tx.Exec(ctx, `UPDATE products SET saby_id=$2 WHERE id=$1`, product, key)
	must(err)
	_, err = tx.Exec(ctx, `INSERT INTO product_variants(product_id,label,is_active) VALUES($1,'D14',1)`, product)
	must(err)
	ambiguous, err := loadUnifiedOrderPreview(ctx, tx, s, order)
	must(err)
	if ambiguous.Units != 53 || ambiguous.PricedUnits != 3 || len(ambiguous.Lines) != 3 {
		t.Fatal("ambiguous Saby link was guessed or existing canonical identity was lost")
	}

	// Price calculation uses the same resolution before filling an empty supplier
	// mapping. An unassigned sibling is not proof of which size an invoice meant.
	must(resolveNewlyImportedProcurementVariants(ctx, tx, order))
	var stored *int64
	readAlias := func() {
		t.Helper()
		must(tx.QueryRow(ctx, "SELECT canonical_variant_id FROM procurement_supplier_aliases WHERE id=$1", alias).Scan(&stored))
	}
	readAlias()
	if stored != nil {
		t.Fatalf("wrote an ambiguous supplier mapping: %d", *stored)
	}
	_, err = tx.Exec(ctx, "UPDATE product_variants SET saby_id=$2 WHERE product_id=$1 AND label='D14'", product, key+"-separate")
	must(err)
	must(resolveNewlyImportedProcurementVariants(ctx, tx, order))
	readAlias()
	if stored == nil || *stored != variant {
		t.Fatalf("did not fill an unambiguous supplier mapping: %v", stored)
	}
	var other int64
	must(tx.QueryRow(ctx, "SELECT id FROM product_variants WHERE product_id=$1 AND label='D14'", product).Scan(&other))
	_, err = tx.Exec(ctx, "UPDATE procurement_supplier_aliases SET canonical_variant_id=$2 WHERE id=$1", alias, other)
	must(err)
	must(resolveNewlyImportedProcurementVariants(ctx, tx, order))
	readAlias()
	if stored == nil || *stored != other {
		t.Fatal("explicit supplier mapping was replaced")
	}

}
