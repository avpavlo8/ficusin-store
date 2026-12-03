package procurement

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInvoiceOnlyLineLinksToExactSiteVariantWithoutSaby(t *testing.T) {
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
	store := NewPostgresStore(pool)
	unique := time.Now().UnixNano()
	code := fmt.Sprintf("%d", unique)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var supplier, product, variant, order, alias, line, actor int64
	defer func() {
		_, _ = pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", order)
		_, _ = pool.Exec(ctx, "DELETE FROM procurement_suppliers WHERE id=$1", supplier)
		_, _ = pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product)
		_, _ = pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", actor)
	}()
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Site catalogue buyer',NOW()) RETURNING id`, code+"@example.invalid", fmt.Sprintf("+79%09d", unique%1000000000)).Scan(&actor))
	must(pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES('Aglaonema for site',$1,'draft','plants') RETURNING id`, code).Scan(&product))
	must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D12',100000,1) RETURNING id`, product, code).Scan(&variant))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'domestic','RUB') RETURNING id`, code).Scan(&supplier))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,source_kind,currency,status,created_by) VALUES($1,'invoice','RUB','review',$2) RETURNING id`, supplier, actor).Scan(&order))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_supplier_aliases(supplier_id,raw_name,match_status) VALUES($1,'Invoice plant','unmatched') RETURNING id`, supplier).Scan(&alias))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,supplier_alias_id,raw_name,ordered_qty,invoiced_qty,unit_price,reconciliation_status,match_status) VALUES($1,$2,'Invoice plant',0,8,650,'added','unmatched') RETURNING id`, order, alias).Scan(&line))
	matches, err := store.SearchSiteNomenclature(ctx, code)
	must(err)
	if len(matches) != 1 || matches[0].VariantID != variant || matches[0].SabyID != "" {
		t.Fatalf("unexpected exact variant result: %+v", matches)
	}
	_, err = store.ResolveAlias(ctx, Actor{CustomerID: actor}, alias, AliasResolution{MatchStatus: "confirmed", VariantID: variant, OrderLineID: line})
	must(err)
	var accepted bool
	must(pool.QueryRow(ctx, `SELECT comparison_accepted AND match_status='confirmed' AND canonical_variant_id=$2 AND saby_id IS NULL FROM procurement_order_lines WHERE id=$1`, line, variant).Scan(&accepted))
	if !accepted {
		t.Fatal("invoice-only row was not confirmed against the exact site variant")
	}
	_, err = pool.Exec(ctx, `UPDATE procurement_orders SET status='ready_to_receive',calculated_at=NOW(),calculation_version=(SELECT version FROM procurement_pricing_settings WHERE id=1) WHERE id=$1`, order)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET proposed_retail_rub=1700,baseline_site_price_minor=100000,channel_quotes='{"site":{"priceRub":1700,"breakEvenRub":650,"contributionRub":100}}' WHERE id=$1`, line)
	must(err)
	batch, err := store.PrepareBatch(ctx, Actor{CustomerID: actor}, order, "prices", []string{"site"})
	must(err)
	if len(batch.Items) != 1 || batch.Items[0].Channel != "site" || batch.Items[0].LineID != line {
		t.Fatalf("site-only variant missing from price proposal: %+v", batch.Items)
	}

	// Old invoice rows may predate the supplier alias link. They can still be
	// matched through the same resolution transaction as new imports.
	var legacyLine int64
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,ordered_qty,invoiced_qty,unit_price,reconciliation_status,match_status)
VALUES($1,'Legacy invoice plant',0,2,500,'added','new_product') RETURNING id`, order).Scan(&legacyLine))
	_, err = store.UpdateOrderLine(ctx, Actor{CustomerID: actor}, legacyLine, OrderLineUpdate{SiteVariantID: &variant})
	must(err)
	must(pool.QueryRow(ctx, `SELECT comparison_accepted AND match_status='confirmed' AND canonical_variant_id=$2
  AND supplier_alias_id IS NOT NULL AND saby_id IS NULL FROM procurement_order_lines WHERE id=$1`, legacyLine, variant).Scan(&accepted))
	if !accepted {
		t.Fatal("legacy invoice-only row without an alias could not select the site variant")
	}

	// Reproduce purchase 23: first pair an unknown plan with two invoice names,
	// then reload and select one site variant for the whole group.
	store = store.WithFileStorage(newPrivateTestFileStorage())
	buyer := Actor{CustomerID: actor, Role: "owner"}
	pot, height := 9.0, 20.0
	input := PlanCreate{SupplierID: supplier, SourceKind: "manual", Items: []PlanItem{{RawName: "Аглаонема микс", Quantity: 12, ExpectedUnitPrice: 4.25, PotDiameterCM: &pot, HeightCM: &height}}}
	plan, err := store.CreatePlan(ctx, buyer, input)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", plan.ID)
	parsed := ParsedDocument{ParserKind: "domestic_payment_invoice", DocumentNumber: code, Currency: "RUB", ArithmeticOK: true, ProductSubtotal: 51, DocumentTotal: 51, CalculatedTotal: 51}
	for i, name := range []string{"Aglao Mix", "Aglao Assorted"} {
		parsed.Lines = append(parsed.Lines, ParsedLine{SourcePage: 1, SourceLine: i + 1, RawName: name, Quantity: 6, UnitPrice: 4.25, LineTotal: 25.5, PotDiameterCM: &pot, HeightCM: &height, LoadUnit: "1"})
	}
	_, err = store.ImportDocument(ctx, buyer, DocumentUpload{SupplierID: supplier, OrderID: plan.ID, FileName: "aglao.pdf", ContentType: "application/pdf", Content: []byte("%PDF-" + code)}, parsed)
	must(err)
	detail, err := store.OrderDetail(ctx, plan.ID)
	must(err)
	var parent int64
	var ids []int64
	for _, row := range detail.Lines {
		if row.OrderedQuantity > 0 {
			parent = row.ID
		} else {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) != 2 || parent == 0 {
		t.Fatalf("missing invoice fixture: %+v", detail.Lines)
	}
	_, err = store.UpdateOrderLine(ctx, buyer, parent, OrderLineUpdate{InvoiceLineIDs: ids})
	must(err)
	detail, err = store.OrderDetail(ctx, plan.ID)
	must(err)
	if len(detail.Lines) != 1 || detail.Lines[0].CanonicalVariantID != nil || detail.Lines[0].MatchStatus != "unmatched" || detail.Lines[0].ReconciliationStatus != "matched" || detail.Lines[0].Quantity != 12 || detail.Lines[0].UnitPrice != 4.25 || detail.Validation.CanCalculate {
		t.Fatalf("pending site selection after reload: %+v", detail)
	}
	if _, err = store.UpdateOrderLine(ctx, buyer, parent, OrderLineUpdate{InvoiceLineIDs: ids}); err == nil {
		t.Fatal("duplicate invoice selection succeeded")
	}
	var learned int
	countLearned := func() int {
		must(pool.QueryRow(ctx, `SELECT count(*) FROM procurement_supplier_aliases WHERE supplier_id=$1 AND raw_name IN ('Aglao Mix','Aglao Assorted','Аглаонема микс') AND canonical_variant_id=$2 AND match_status='confirmed'`, supplier, variant).Scan(&learned))
		return learned
	}
	if countLearned() != 0 {
		t.Fatal("prematurely learned supplier names")
	}
	_, err = store.UpdateOrderLine(ctx, buyer, parent, OrderLineUpdate{SiteVariantID: &variant})
	must(err)
	if countLearned() != 3 {
		t.Fatalf("learned %d of 3 names", learned)
	}

	input.Items[0].SiteVariantID = variant
	known, err := store.CreatePlan(ctx, buyer, input)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", known.ID)
	parsed.DocumentNumber += "-2"
	_, err = store.ImportDocument(ctx, buyer, DocumentUpload{SupplierID: supplier, OrderID: known.ID, FileName: "aglao-repeat.pdf", ContentType: "application/pdf", Content: []byte("%PDF-repeat-" + code)}, parsed)
	must(err)
	detail, err = store.OrderDetail(ctx, known.ID)
	must(err)
	if len(detail.Lines) != 1 || detail.Lines[0].CanonicalVariantID == nil || *detail.Lines[0].CanonicalVariantID != variant || detail.Lines[0].Quantity != 12 || detail.Lines[0].MatchStatus != "confirmed" {
		t.Fatalf("next order lost the site card: %+v", detail.Lines)
	}

	if !detail.Validation.CanCalculate {
		t.Fatalf("invoice sizes must allow calculation before arrival: %+v", detail.Validation)
	}
	correctedPot := 17.0
	detail, err = store.UpdateOrderLine(ctx, buyer, detail.Lines[0].ID, OrderLineUpdate{PotDiameterCM: &correctedPot})
	must(err)
	updated := detail.Lines[0]
	if updated.InvoicePotDiameterCM == nil || *updated.InvoicePotDiameterCM != correctedPot || updated.InvoiceHeightCM == nil || *updated.InvoiceHeightCM != height || updated.DimensionsReviewed || updated.ReceiptPotDiameterCM != nil {
		t.Fatalf("invoice correction must be used for costing only: %+v", updated)
	}
	// Older invoices store an absent packaging amount as NULL.
	_, err = pool.Exec(ctx, `UPDATE procurement_documents SET package_total=NULL WHERE procurement_order_id=$1`, known.ID)
	must(err)
	detail, err = store.CalculateOrder(ctx, buyer, known.ID, CalculationInput{ExchangeRate: 1})
	must(err)
	if detail.Order.Status != "ready_to_receive" || detail.Lines[0].ProposedRetailRUB == nil {
		t.Fatal("measured site-only plant did not reach pricing")
	}

	// Reusing an identical supplier label for a sibling SKU on another plan
	// must not change the first plan, or teach the shared alias a new SKU.
	var sibling int64
	must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D14',100000,1) RETURNING id`, product, code+"1").Scan(&sibling))
	input.Items[0].SiteVariantID = sibling
	another, err := store.CreatePlan(ctx, buyer, input)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", another.ID)
	must(pool.QueryRow(ctx, `SELECT canonical_variant_id=$2 AND supplier_alias_id IS NULL FROM procurement_order_lines WHERE procurement_order_id=$1`, another.ID, sibling).Scan(&accepted))
	if !accepted || countLearned() != 3 {
		t.Fatal("second plan replaced the first plan's supplier mapping")
	}

	// An invoice article alone cannot attach an unrelated accounting card
	// to the site-only variant selected when ordering.
	accountingID := code + "-accounting"
	_, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name,balance) VALUES($1,$1,'Invoice accounting card',0)`, accountingID)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM saby_nomenclature WHERE saby_id=$1", accountingID)
	input.Items[0].SupplierArticle = "SHARED"
	conflict, err := store.CreatePlan(ctx, buyer, input)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", conflict.ID)
	_, err = pool.Exec(ctx, `INSERT INTO procurement_supplier_aliases(supplier_id,raw_name,normalized_name,supplier_article,pot_diameter_cm,height_cm,matched_saby_id,match_status) VALUES($1,'Invoice accounting card','invoice accounting card','SHARED',$2,$3,$4,'confirmed')`, supplier, pot, height, accountingID)
	must(err)
	parsed.DocumentNumber += "-conflict"
	parsed.Lines = parsed.Lines[:1]
	parsed.Lines[0].RawName = "Invoice accounting card"
	parsed.Lines[0].SupplierArticle = "SHARED"
	parsed.Lines[0].Quantity = 12
	parsed.Lines[0].LineTotal = 51
	_, err = store.ImportDocument(ctx, buyer, DocumentUpload{SupplierID: supplier, OrderID: conflict.ID, FileName: "conflict.pdf", ContentType: "application/pdf", Content: []byte("%PDF-conflict-" + code)}, parsed)
	must(err)
	must(pool.QueryRow(ctx, `SELECT saby_id IS NULL AND canonical_variant_id=$2 AND procurement_document_id IS NULL FROM procurement_order_lines WHERE procurement_order_id=$1 AND ordered_qty>0`, conflict.ID, sibling).Scan(&accepted))
	if !accepted {
		t.Fatal("conflicting accounting card attached to an explicit site variant")
	}

	// Existing requests with an exact site SKU take precedence over a shared
	// accounting ID. Older requests without a SKU can still use that ID.
	tx, err := pool.Begin(ctx)
	must(err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name,balance) VALUES($1,$1,'Shared accounting card',0)`, code)
	must(err)
	_, err = tx.Exec(ctx, `INSERT INTO procurement_requests(kind,saby_id,canonical_variant_id,requested_name,quantity) VALUES('customer_order',$1,$2,'other SKU',1),('customer_order',$1,$3,'selected SKU',1)`, code, sibling, variant)
	must(err)
	must(allocateRequests(ctx, tx, parent, code, 2))
	var allocated int
	must(tx.QueryRow(ctx, `SELECT count(*) FROM procurement_request_allocations a JOIN procurement_requests r ON r.id=a.request_id WHERE a.procurement_order_line_id=$1 AND r.canonical_variant_id=$2`, parent, sibling).Scan(&allocated))
	if allocated != 0 {
		t.Fatal("purchase covered a request for another site SKU")
	}
	must(tx.QueryRow(ctx, `SELECT count(*) FROM procurement_request_allocations a JOIN procurement_requests r ON r.id=a.request_id WHERE a.procurement_order_line_id=$1 AND r.canonical_variant_id=$2`, parent, variant).Scan(&allocated))
	if allocated != 1 {
		t.Fatal("purchase did not cover the requested site SKU")
	}

}
