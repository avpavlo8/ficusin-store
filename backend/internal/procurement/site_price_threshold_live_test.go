package procurement

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The procurement threshold is measured against the storefront variant, even
// when Saby has a different retail price. Each destination remains an action.
func TestProcurementPriceActionsUseSitePriceThresholdOnLiveDatabase(t *testing.T) {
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
	store := NewPostgresStore(pool).WithFileStorage(newPrivateTestFileStorage())
	var threshold float64
	if err := pool.QueryRow(ctx, `SELECT price_change_threshold::DOUBLE PRECISION FROM procurement_pricing_settings WHERE id=1`).Scan(&threshold); err != nil {
		t.Fatal(err)
	}
	if threshold <= 0 || threshold >= 1 {
		t.Fatalf("test requires a positive configured threshold below 1, got %v", threshold)
	}
	unique := time.Now().UnixNano()
	var actorID, supplierID int64
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at)
		VALUES($1,$2,'Threshold owner',CURRENT_TIMESTAMP) RETURNING id`, fmt.Sprintf("threshold-%d@example.invalid", unique), fmt.Sprintf("+79%09d", unique%1000000000)).Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency)
		VALUES($1,'domestic','RUB') RETURNING id`, fmt.Sprintf("Threshold supplier %d", unique)).Scan(&supplierID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM procurement_suppliers WHERE id=$1`, supplierID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	})
	// Use a large baseline so rounding to whole rubles cannot cross the
	// configured threshold by accident.
	const sitePrice = int64(100000)
	cases := []struct {
		name       string
		proposed   int64
		sabyPrice  int64
		wantAction bool
	}{
		{"inside_site_threshold_despite_different_saby_price", sitePrice + int64(math.Floor(float64(sitePrice)*threshold/2)), sitePrice * 2, false},
		{"above_site_threshold_even_when_saby_already_matches", sitePrice + int64(math.Ceil(float64(sitePrice)*(threshold+0.05))), 0, true},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sabyID := fmt.Sprintf("site-threshold-%d-%d", unique, i)
			var productID, variantID, orderID int64
			t.Cleanup(func() {
				if orderID != 0 {
					_, _ = pool.Exec(ctx, `DELETE FROM procurement_orders WHERE id=$1`, orderID)
				}
				if productID != 0 {
					_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
				}
				_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, sabyID)
			})
			sabyPrice := tc.sabyPrice
			if sabyPrice == 0 {
				sabyPrice = tc.proposed
			}
			if _, err := pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name,balance,price_minor)
				VALUES($1,$1,'Threshold plant',0,$2)`, sabyID, sabyPrice*100); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section)
				VALUES('Threshold plant',$1,'draft','plants') RETURNING id`, fmt.Sprintf("%d", unique+int64(i))).Scan(&productID); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,saby_id,label,base_price_minor,is_active)
				VALUES($1,$2,'D12',$3,1) RETURNING id`, productID, sabyID, sitePrice*100).Scan(&variantID); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,order_number,source_kind,currency,status,created_by)
				VALUES($1,$2,'payment_invoice','RUB','ready_to_receive',$3) RETURNING id`, supplierID, fmt.Sprintf("SITE-THRESHOLD-%d-%d", unique, i), actorID).Scan(&orderID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,saby_id,canonical_variant_id,raw_name,
				ordered_qty,invoiced_qty,unit_price,match_status,reconciliation_status,proposed_retail_rub,proposed_marketplace_rub,proposed_marketplace_strike_rub,baseline_site_price_minor)
				VALUES($1,$2,$3,'Threshold plant',1,1,100,'confirmed','matched',$4,$4,$4,$5)`, orderID, sabyID, variantID, tc.proposed, sitePrice*100); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE procurement_orders SET calculation_version=(SELECT version FROM procurement_pricing_settings WHERE id=1),calculated_at=CURRENT_TIMESTAMP WHERE id=$1`, orderID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE procurement_order_lines SET channel_quotes=jsonb_build_object(
              'site',jsonb_build_object('priceRub',$2::BIGINT,'breakEvenRub',100,'contributionRub',500,'missing','[]'::JSONB),
              'wb',jsonb_build_object('priceRub',$2::BIGINT,'breakEvenRub',100,'contributionRub',500,'missing','[]'::JSONB),
              'ozon',jsonb_build_object('priceRub',$2::BIGINT,'breakEvenRub',100,'contributionRub',500,'missing','[]'::JSONB)) WHERE procurement_order_id=$1`, orderID, tc.proposed); err != nil {
				t.Fatal(err)
			}
			batch, err := store.PrepareBatch(ctx, Actor{CustomerID: actorID, Role: "owner"}, orderID, "prices", []string{"site"})
			if err != nil {
				t.Fatal(err)
			}
			sabyBatch, err := store.PrepareBatch(ctx, Actor{CustomerID: actorID, Role: "owner"}, orderID, "prices", []string{"saby_price"})
			if err != nil {
				t.Fatal(err)
			}
			items := map[string]ActionItem{}
			for _, item := range append(batch.Items, sabyBatch.Items...) {
				items[item.Channel] = item
			}
			if !tc.wantAction {
				if len(items) != 0 {
					t.Fatalf("site price change within threshold created actions: %+v", batch.Items)
				}
				if _, err = pool.Exec(ctx, "UPDATE marketplace_price_checks SET due_at=now()+interval '1 hour' WHERE variant_id=$1", variantID); err != nil {
					t.Fatal(err)
				}
				if _, err = store.ApproveBatch(ctx, Actor{CustomerID: actorID, Role: "owner"}, batch.ID, nil); err != nil {
					t.Fatal(err)
				}
				var due int
				if err = pool.QueryRow(ctx, "SELECT count(*) FROM marketplace_price_checks WHERE variant_id=$1 AND due_at<=now()", variantID).Scan(&due); err != nil || due != 3 {
					t.Fatalf("site approval should schedule all three price checks even inside threshold: %d %v", due, err)
				}
				return
			}
			if len(items) != 2 {
				t.Fatalf("expected separate site and Saby actions, got %+v", batch.Items)
			}
			if site := items["site"]; site.OldValue == nil || *site.OldValue != float64(sitePrice) || site.NewValue != float64(tc.proposed) {
				t.Fatalf("site action should compare with storefront price: %+v", site)
			}
			if saby := items["saby_price"]; saby.OldValue == nil || *saby.OldValue != float64(sabyPrice) {
				t.Fatalf("Saby action should retain its own old price: %+v", saby)
			}
			actor := Actor{CustomerID: actorID, Role: "owner"}
			if _, err := store.ApprovedSabyPriceExportLines(ctx, orderID); err == nil {
				t.Fatal("Saby XLSX available before site price approval")
			}
			if _, err := store.ApproveBatch(ctx, actor, sabyBatch.ID, map[string]bool{"saby_price": true}); err == nil {
				t.Fatal("external price approved before site price")
			} else {
				var userError *UserFacingError
				if !errors.As(err, &userError) {
					t.Fatalf("expected actionable error, got %v", err)
				}
			}
			if _, err := store.ApproveBatch(ctx, actor, batch.ID, nil); err != nil {
				t.Fatalf("approve site price: %v", err)
			}
			exportLines, err := store.ApprovedSabyPriceExportLines(ctx, orderID)
			if err != nil || len(exportLines) != 1 || exportLines[0].ProposedRetailRUB == nil || *exportLines[0].ProposedRetailRUB != tc.proposed {
				t.Fatalf("Saby XLSX must use approved proposal after current site price changed: lines=%+v err=%v", exportLines, err)
			}
			if _, count, err := BuildSabyPriceXLSX(exportLines); err != nil || count != 1 {
				t.Fatalf("build approved Saby XLSX: count=%d err=%v", count, err)
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET saby_id=NULL WHERE id=$1`, variantID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ApprovedSabyPriceExportLines(ctx, orderID); err == nil {
				t.Fatal("Saby XLSX available after variant lost its Saby link")
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET saby_id=$2 WHERE id=$1`, variantID, sabyID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=$2 WHERE id=$1`, variantID, (tc.proposed+1)*100); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ApprovedSabyPriceExportLines(ctx, orderID); err == nil {
				t.Fatal("Saby XLSX available after a later site price edit")
			}
			if _, err := store.ApproveBatch(ctx, actor, sabyBatch.ID, map[string]bool{"saby_price": true}); err == nil {
				t.Fatal("external price approved after site price changed again")
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=$2 WHERE id=$1`, variantID, tc.proposed*100); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE procurement_orders SET calculation_version=COALESCE(calculation_version,0)+1 WHERE id=$1`, orderID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ApprovedSabyPriceExportLines(ctx, orderID); err == nil {
				t.Fatal("Saby XLSX available after recalculation")
			}
			if _, err := store.ApproveBatch(ctx, actor, sabyBatch.ID, map[string]bool{"saby_price": true}); err == nil {
				t.Fatal("external price approved after a newer invoice calculation")
			}
			if _, err := pool.Exec(ctx, `UPDATE procurement_orders SET calculation_version=(SELECT version FROM procurement_pricing_settings WHERE id=1) WHERE id=$1`, orderID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ApproveBatch(ctx, actor, sabyBatch.ID, map[string]bool{"saby_price": true}); err != nil {
				t.Fatalf("approve external price after matching site approval: %v", err)
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=$2 WHERE id=$1`, variantID, (tc.proposed+2)*100); err != nil {
				t.Fatal(err)
			}
			current, err := store.GuardClaimedPriceActions(ctx, []ActionItem{items["saby_price"]})
			if err != nil || current {
				t.Fatalf("queued external price survived a later site edit: current=%v err=%v", current, err)
			}
			var actionStatus string
			if err := pool.QueryRow(ctx, `SELECT status FROM procurement_action_items WHERE id=$1`, items["saby_price"].ID).Scan(&actionStatus); err != nil || actionStatus != "skipped" {
				t.Fatalf("stale external price status=%s err=%v", actionStatus, err)
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=$2,marketplace_scope='marketplaces' WHERE id=$1`, variantID, sitePrice*100); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,status,is_primary)
			VALUES ($1,$2,'wildberries','nm_id',$3,'active',TRUE), ($1,$2,'ozon','offer_id',$4,'active',TRUE)`,
				productID, variantID, fmt.Sprint(unique), sabyID); err != nil {
				t.Fatal(err)
			}
			allowedBatch, err := store.PrepareBatch(ctx, actor, orderID, "prices", []string{"wb", "ozon"})
			if err != nil || len(allowedBatch.Items) != 2 {
				t.Fatalf("allowed marketplace preview: items=%+v err=%v", allowedBatch.Items, err)
			}
			if _, err := pool.Exec(ctx, `UPDATE product_variants SET marketplace_scope='site_only' WHERE id=$1`, variantID); err != nil {
				t.Fatal(err)
			}
			blockedBatch, err := store.PrepareBatch(ctx, actor, orderID, "prices", []string{"wb", "ozon"})
			var blocked *UserFacingError
			if !errors.As(err, &blocked) || len(blockedBatch.Items) != 0 {
				t.Fatalf("site-only SKU must have no marketplace proposals: items=%+v err=%v", blockedBatch.Items, err)
			}
		})
	}
}
