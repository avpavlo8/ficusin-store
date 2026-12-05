package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

type procurementFlowwowFixturePrices struct{ amount int64 }

func (*procurementFlowwowFixturePrices) ReadSellerPrice(context.Context, string, string, string) (ce.SellerPrice, error) {
	return ce.SellerPrice{}, errors.New("expected batched read")
}
func (p *procurementFlowwowFixturePrices) ReadFlowwowSellerPrices(_ context.Context, targets map[string]string) (map[string]ce.SellerPrice, error) {
	values := map[string]ce.SellerPrice{}
	for target := range targets {
		values[target] = ce.SellerPrice{Minor: p.amount, Shop: "255831", Category: 14}
	}
	return values, nil
}

func TestProcurementFlowwowPricesLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local publisher test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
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
	must(pool.QueryRow(ctx, "SELECT current_database()").Scan(&db))
	if db != "ficusin_local_publisher_test" {
		t.Skip("requires isolated local publisher test database")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tag := fmt.Sprint(time.Now().UnixNano())
	var customer, supplier, order int64
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',now()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&customer))
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	exec := func(q string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, q, args...); must(err) }
	must(pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'international','EUR') RETURNING id`, tag).Scan(&supplier))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,status,currency) VALUES($1,'ready_to_receive','EUR') RETURNING id`, supplier).Scan(&order))
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	prices := &procurementFlowwowFixturePrices{amount: 9900}
	repo.WithEditorPriceReader(prices)
	var products []int64
	var sabyIDs []string
	defer func() {
		pool.Exec(ctx, "DELETE FROM procurement_cost_history WHERE procurement_order_id=$1", order)
		pool.Exec(ctx, "DELETE FROM procurement_orders WHERE id=$1", order)
		pool.Exec(ctx, "DELETE FROM procurement_suppliers WHERE id=$1", supplier)
		pool.Exec(ctx, "DELETE FROM catalog_editor_price_publications WHERE product_id=ANY($1)", products)
		pool.Exec(ctx, "DELETE FROM catalog_editor_remote_links WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=ANY($1))", products)
		pool.Exec(ctx, "DELETE FROM products WHERE id=ANY($1)", products)
		pool.Exec(ctx, "DELETE FROM saby_nomenclature WHERE saby_id=ANY($1)", sabyIDs)
		pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", customer)
		pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", customer)
	}()
	makeSize := func(name string) int64 {
		t.Helper()
		product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: name + tag, PriceMinor: 10000, CatalogSection: "plants"})
		must(err)
		products = append(products, product.ID)
		variants, err := repo.ListProductVariants(ctx, product.ID)
		must(err)
		return variants[0].ID
	}
	linked, child, excluded, client := makeSize("обычный"), makeSize("из микса"), makeSize("исключённый"), makeSize("под клиента")
	addLine := func(variant int64, mode string, excluded bool, parent *int64) int64 {
		t.Helper()
		var line int64
		must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,canonical_variant_id,match_status,reconciliation_status,invoiced_qty,ordered_qty,receiving_mode,invoice_excluded,receiving_parent_line_id) VALUES($1,'plant',$2,'confirmed','matched',1,1,$3,$4,$5) RETURNING id`, order, variant, mode, excluded, parent).Scan(&line))
		return line
	}
	addLine(linked, "catalog", false, nil)
	addLine(linked, "catalog", false, nil)
	parent := addLine(excluded, "assortment", false, nil)
	addLine(child, "catalog", false, &parent)
	addLine(excluded, "catalog", true, nil)
	addLine(client, "customer_handoff", false, nil)
	target := fmt.Sprint(linked + 10000000)
	exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,preserve_price) VALUES($1,'flowwow','mock',$2,$2,true)", linked, target)
	get := func() ProcurementFlowwowPreview {
		t.Helper()
		out, err := repo.ProcurementFlowwowPrices(ctx, actor, order, "", false)
		must(err)
		return out
	}
	reader := Actor{CustomerID: customer, Role: RoleManager}
	readOnly, err := repo.ProcurementFlowwowPrices(ctx, reader, order, "", false)
	must(err)
	if readOnly.Fingerprint != "" || len(readOnly.Items) != 2 {
		t.Fatalf("invalid reader preview: %+v", readOnly)
	}
	var readerTokens int
	must(pool.QueryRow(ctx, "SELECT count(*) FROM procurement_flowwow_price_previews WHERE order_id=$1", order).Scan(&readerTokens))
	if readerTokens != 0 {
		t.Fatal("reader GET persisted approval")
	}

	view := get()
	if len(view.Items) != 2 || view.Items[0].VariantID != linked || view.Items[0].Status != "ready" || *view.Items[0].CurrentMinor != 9900 || *view.Items[0].NextMinor != 12000 || view.Items[1].VariantID != child || view.Items[1].Status != "unlinked" || view.Fingerprint == "" || get().Fingerprint != view.Fingerprint {
		t.Fatalf("unexpected scope, price, readback or reused token: %+v", view)
	}
	prices.amount = 10000
	_, err = repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, false)
	if !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("changed remote price accepted: %v", err)
	}
	view = get()
	exec("UPDATE product_variants SET base_price_minor=11000 WHERE id=$1", linked)
	_, err = repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, false)
	if !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("changed website price accepted: %v", err)
	}
	exec("UPDATE procurement_orders SET status='received' WHERE id=$1", order)
	view = get()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			out, err := repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, false)
			if err != nil || len(out.Items) != 2 || out.Items[0].Status != "queued" {
				t.Errorf("concurrent approval: %+v %v", out, err)
			}
		})
	}
	wg.Wait()
	var count int
	must(pool.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1", linked).Scan(&count))
	if count != 1 {
		t.Fatalf("want exactly one publication, got %d", count)
	}
	current := get()
	if current.Items[0].Status != "queued" || current.Fingerprint != "" {
		t.Fatalf("queue hidden: %+v", current)
	}
	exec("UPDATE catalog_editor_price_publications SET status='failed' WHERE variant_id=$1 AND channel='flowwow'", linked)
	// Historical failures before the first write have empty progress. They need
	// a fresh approval even when the previous remote price has since changed.
	view = get()
	if view.Items[0].Status != "failed" || view.Fingerprint == "" {
		t.Fatalf("no approval for safe failure: %+v", view)
	}
	_, err = repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, false)
	if !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("normal approval retried a failed row: %v", err)
	}
	_, err = repo.ProcurementFlowwowPrices(ctx, reader, order, view.Fingerprint, true)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only role could retry: %v", err)
	}
	prices.amount = 10100
	_, err = repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, true)
	if !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("stale seller price accepted for retry: %v", err)
	}
	setProgress := func(status, progress string) {
		t.Helper()
		exec(`UPDATE catalog_editor_price_publications SET status=$2,progress=$3,updated_at=now() WHERE id=(
			SELECT max(id) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='flowwow')`, linked, status, progress)
	}
	for _, progress := range []string{`{"stage":"price-verify"}`, `{"stage":"price-rejected","ambiguous":true}`, `{"stage":"price-send"}`} {
		setProgress("failed", progress)
		unknown := get()
		if unknown.Items[0].Status != "needs_attention" || unknown.Fingerprint != "" {
			t.Fatalf("offered resend with progress %s: %+v", progress, unknown)
		}
	}
	setProgress("needs_attention", `{"stage":"price-verify","ambiguous":true}`)
	if got := get(); got.Items[0].Status != "needs_attention" || got.Fingerprint != "" {
		t.Fatalf("offered resend after an ambiguous write: %+v", got)
	}
	prices.amount = *view.Items[0].NextMinor
	confirmed := get()
	if confirmed.Items[0].Status != "synced" || confirmed.Fingerprint != "" {
		t.Fatalf("read-only confirmation after ambiguous write: %+v", confirmed)
	}
	prices.amount = 10100
	setProgress("failed", `{"stage":"price-rejected"}`)
	childTarget := fmt.Sprint(child + 10000000)
	exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock',$2,$2)", child, childTarget)
	view = get()
	if view.Items[1].Status != "ready" {
		t.Fatalf("missing unrelated ready price: %+v", view)
	}
	for range 2 {
		wg.Go(func() {
			out, err := repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, true)
			if err != nil || len(out.Items) != 2 || out.Items[0].Status != "queued" || out.Items[1].Status != "ready" {
				t.Errorf("retry selected unrelated prices, or lost its receipt: %+v %v", out, err)
			}
		})
	}
	wg.Wait()
	_, err = repo.ProcurementFlowwowPrices(ctx, actor, order, view.Fingerprint, false)
	if !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("normal approval accepted a consumed retry token: %v", err)
	}
	var totalJobs, queuedJobs, sentOther int
	var previous int64
	must(pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER(WHERE status='queued'),
		count(*) FILTER(WHERE channel<>'flowwow' OR variant_id<>$1),
		max((payload#>>'{price,previousMinor}')::bigint) FILTER(WHERE status='queued')
		FROM catalog_editor_price_publications WHERE variant_id IN($1,$2)`, linked, child).Scan(&totalJobs, &queuedJobs, &sentOther, &previous))
	if totalJobs != 2 || queuedJobs != 1 || sentOther != 0 || previous != prices.amount {
		t.Fatalf("retry queue total=%d queued=%d unrelated=%d previous=%d", totalJobs, queuedJobs, sentOther, previous)
	}
	exec("DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow'", child)
	setProgress("failed", `{"stage":"price-rejected"}`)
	exec("UPDATE product_variants SET base_price_minor=12000 WHERE id=$1", linked)
	if get().Items[0].Status != "ready" {
		t.Fatal("old failure hid new price")
	}
	prices.amount = 14400
	if get().Items[0].Status != "synced" {
		t.Fatal("expected current readback")
	}
	// Older received orders can identify stock via a completed split or posted lot.
	historical := makeSize("из старого разбора")
	actual := makeSize("фактически оприходован")
	sabyIDs = []string{"fw-" + tag, "fw-lot-" + tag}
	for j, size := range []int64{historical, actual} {
		exec("INSERT INTO saby_nomenclature(saby_id,name,code) VALUES($1,'historic',$1)", sabyIDs[j])
		exec("UPDATE product_variants SET saby_id=$2 WHERE id=$1", size, sabyIDs[j])
	}
	line := addLine(excluded, "catalog", false, nil)
	exec("UPDATE procurement_order_lines SET canonical_variant_id=NULL,invoiced_qty=2 WHERE id=$1", line)
	exec("INSERT INTO procurement_pricing_line_links(order_line_id,saby_id,quantity,source) VALUES($1,$2,1,'test')", line, sabyIDs[0])
	if n := len(get().Items); n != 2 {
		t.Fatalf("incomplete split leaked, %d rows", n)
	}
	exec("UPDATE procurement_pricing_line_links SET quantity=2 WHERE order_line_id=$1", line)
	lot := addLine(excluded, "catalog", false, nil)
	exec("INSERT INTO procurement_cost_history(canonical_variant_id,saby_id,procurement_order_id,procurement_order_line_id,unit_cost_rub,cost_kind,source,effective_at) VALUES($1,$2,$3,$4,20,'actual','fixture',now())", actual, sabyIDs[1], order, lot)
	got := get()
	if len(got.Items) != 4 || got.Items[2].VariantID != historical || got.Items[3].VariantID != actual {
		t.Fatalf("historical stock and split: %+v", got)
	}
}
