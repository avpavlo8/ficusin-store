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

	// Purchase 23: the same quantities and prices identify neither bonsai.
	// Selecting the site SKU identifies its plan despite a different load unit
	// and absent PDF dimensions. An explicitly excluded plan stays excluded.
	bonsaiPlan, err := store.CreatePlan(ctx, buyer, PlanCreate{SupplierID: supplier, SourceKind: "manual", Items: []PlanItem{
		{RawName: "Бирючина", SiteVariantID: variant, Quantity: 10, ExpectedUnitPrice: 8.75, PotDiameterCM: &pot, HeightCM: &height},
		{RawName: "Вяз", SiteVariantID: sibling, Quantity: 10, ExpectedUnitPrice: 8.75, PotDiameterCM: &pot, HeightCM: &height},
	}})
	must(err)
	defer pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", bonsaiPlan.ID)
	bonsaiDoc := ParsedDocument{ParserKind: "domestic_payment_invoice", DocumentNumber: code + "-bonsai", Currency: "RUB",
		ArithmeticOK: true, ProductSubtotal: 175, CalculatedTotal: 175, DocumentTotal: 175}
	for index, name := range []string{"Ligustrum", "Zelkova"} {
		bonsaiDoc.Lines = append(bonsaiDoc.Lines, ParsedLine{SourcePage: 1, SourceLine: index + 1, RawName: name, Quantity: 10, UnitPrice: 8.75, LineTotal: 87.5, LoadUnit: "1"})
	}
	_, err = store.ImportDocument(ctx, buyer, DocumentUpload{SupplierID: supplier, OrderID: bonsaiPlan.ID, FileName: "bonsai.pdf", ContentType: "application/pdf", Content: []byte("%PDF-bonsai-" + code)}, bonsaiDoc)
	must(err)
	var firstInvoice, secondInvoice, firstPlan, secondPlan int64
	for name, id := range map[string]*int64{"Бирючина": &firstPlan, "Вяз": &secondPlan, "Ligustrum": &firstInvoice, "Zelkova": &secondInvoice} {
		must(pool.QueryRow(ctx, `SELECT id FROM procurement_order_lines WHERE procurement_order_id=$1 AND raw_name=$2`, bonsaiPlan.ID, name).Scan(id))
	}
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET comparison_accepted=TRUE WHERE id=$1`, firstInvoice)
	must(err)
	detail, err = store.UpdateOrderLine(ctx, buyer, firstInvoice, OrderLineUpdate{SiteVariantID: &variant})
	must(err)
	if len(detail.Lines) != 3 {
		t.Fatalf("card selection did not consolidate exactly one pair: %+v", detail.Lines)
	}
	var paired bool
	must(pool.QueryRow(ctx, `SELECT l.reconciliation_status='matched' AND l.invoiced_qty=10 AND l.unit_price=8.75
 AND l.invoice_raw_name='Ligustrum' AND l.load_unit='1' AND l.canonical_variant_id=$2 AND sz.pot_diameter_cm IS NULL
 FROM procurement_order_lines l JOIN procurement_invoice_dimensions sz ON sz.line_id=l.id WHERE l.id=$1`, firstPlan, variant).Scan(&paired))
	if !paired {
		t.Fatal("paired site variant lost the original invoice or attached to the wrong plant")
	}
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET invoice_excluded=TRUE WHERE id=$1`, secondPlan)
	must(err)
	detail, err = store.UpdateOrderLine(ctx, buyer, secondInvoice, OrderLineUpdate{SiteVariantID: &sibling})
	must(err)
	if len(detail.Lines) != 3 {
		t.Fatal("selecting a site card revived the excluded plan")
	}

	// The user restores the missing plan and chooses an accepted PDF row
	// manually. A quantity difference remains visible for review.
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET invoice_excluded=false,ordered_qty=11 WHERE id=$1`, secondPlan)
	must(err)
	// Both representations of an explicit pair must protect a confirmed
	// invoice SKU from a conflicting plan, and retain prior price edits.
	for _, patch := range []OrderLineUpdate{
		{InvoiceLineID: &secondInvoice}, {InvoiceLineIDs: []int64{secondInvoice}},
	} {
		_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET canonical_variant_id=$2 WHERE id=$1`, secondPlan, variant)
		must(err)
		if _, err = store.UpdateOrderLine(ctx, buyer, secondPlan, patch); err == nil {
			t.Fatal("paired an already accepted invoice to a conflicting SKU")
		}
		_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET canonical_variant_id=$2 WHERE id=$1`, secondPlan, sibling)
		must(err)
		_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET retail_override_rub=777 WHERE id=$1`, secondInvoice)
		must(err)
		if _, err = store.UpdateOrderLine(ctx, buyer, secondPlan, patch); err == nil {
			t.Fatal("lost the saved price on an accepted invoice row")
		}
		_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET retail_override_rub=NULL WHERE id=$1`, secondInvoice)
		must(err)
	}
	detail, err = store.UpdateOrderLine(ctx, buyer, secondPlan, OrderLineUpdate{InvoiceLineIDs: []int64{secondInvoice}})
	must(err)
	if len(detail.Lines) != 2 {
		t.Fatalf("manual pairing left duplicate lines: %+v", detail.Lines)
	}
	must(pool.QueryRow(ctx, `SELECT reconciliation_status='changed' AND NOT comparison_accepted AND canonical_variant_id=$2
 AND ordered_qty=11 AND invoiced_qty=10 AND invoice_raw_name='Zelkova' AND load_unit='1'
 FROM procurement_order_lines WHERE id=$1`, secondPlan, sibling).Scan(&paired))
	if !paired {
		t.Fatal("manual pairing lost the chosen SKU or invoice discrepancy")
	}
	if _, err = store.UpdateOrderLine(ctx, buyer, secondPlan, OrderLineUpdate{InvoiceLineIDs: []int64{secondInvoice}}); err == nil {
		t.Fatal("manual pairing applied the same invoice twice")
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

	must(tx.Rollback(ctx))
	// A matched plan may be attached to a bundle by mistake. Replacing it
	// must keep the original invoice components and reprice the selected SKU.
	_, err = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=69000 WHERE id=$1`, sibling)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE procurement_order_lines SET retail_override_rub=2050,channel_prices='{"wb":2990}',baseline_site_price_minor=205000 WHERE id=$1`, parent)
	must(err)
	// Another line in the same order already had its own price published.
	var unrelatedLine, sentBatch int64
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,reconciliation_status) VALUES($1,'Unrelated plant','superseded') RETURNING id`, plan.ID).Scan(&unrelatedLine))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_action_batches(procurement_order_id,kind,status) VALUES($1,'prices','completed') RETURNING id`, plan.ID).Scan(&sentBatch))
	_, err = pool.Exec(ctx, `INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,status,new_value) VALUES($1,$2,'site','completed',900)`, sentBatch, unrelatedLine)
	must(err)
	detail, err = store.UpdateOrderLine(ctx, buyer, parent, OrderLineUpdate{SiteVariantID: &sibling})
	must(err)
	proposal := detail.Lines[0]
	if detail.Order.Status != "review" || proposal.ID != parent || proposal.CanonicalVariantID == nil || *proposal.CanonicalVariantID != sibling || proposal.CurrentRetailRUB != 690 || proposal.ProposedRetailRUB != nil || proposal.RetailOverrideRUB != nil || len(proposal.ChannelPrices) != 0 || proposal.Quantity != 12 || proposal.UnitPrice != 4.25 || proposal.ReconciliationStatus != "matched" {
		t.Fatalf("replacing a linked site card lost invoice facts or retained old prices: %+v", proposal)
	}
	var componentAliases int
	must(pool.QueryRow(ctx, `SELECT count(*) FROM procurement_order_lines l CROSS JOIN jsonb_array_elements(l.invoice_components) part
 JOIN procurement_supplier_aliases a ON a.id=(part->>'aliasId')::bigint WHERE l.id=$1 AND a.canonical_variant_id=$2`, parent, sibling).Scan(&componentAliases))
	if componentAliases != 2 {
		t.Fatalf("expected both invoice aliases to follow the selected card, got %d", componentAliases)
	}
	detail, err = store.CalculateOrder(ctx, buyer, plan.ID, CalculationInput{ExchangeRate: 1})
	must(err)
	if detail.Order.Status != "ready_to_receive" || detail.Lines[0].CurrentRetailRUB != 690 || detail.Lines[0].ProposedRetailRUB == nil {
		t.Fatalf("new card was not repriced: %+v", detail.Lines[0])
	}
	_, err = pool.Exec(ctx, `INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,status,new_value) VALUES($1,$2,'site','completed',690)`, sentBatch, parent)
	must(err)
	if _, err = store.UpdateOrderLine(ctx, buyer, parent, OrderLineUpdate{SiteVariantID: &variant}); err == nil {
		t.Fatal("sent prices allowed a change of destination card")
	}
	must(pool.QueryRow(ctx, `SELECT canonical_variant_id=$2 FROM procurement_order_lines WHERE id=$1`, parent, sibling).Scan(&paired))
	if !paired {
		t.Fatal("failed replacement changed the active card")
	}

}
