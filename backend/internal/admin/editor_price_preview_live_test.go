package admin

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5/pgxpool"
)

type confirmedPriceFields struct{ ce.SellerPrice }

func (p confirmedPriceFields) ReadSellerPrice(context.Context, string, string, string) (ce.SellerPrice, error) {
	return p.SellerPrice, nil
}

type previewPrices map[string]int64

func (p previewPrices) ReadSellerPrice(ctx context.Context, ch, target, offer string) (ce.SellerPrice, error) {
	return ce.SellerPrice{Minor: p[ch], Shop: "unit-test", Category: 119}, nil
}

type unavailableOzonPrices struct{ previewPrices }

func (p unavailableOzonPrices) ReadSellerPrice(ctx context.Context, ch, target, offer string) (ce.SellerPrice, error) {
	if ch == "ozon" {
		return ce.SellerPrice{}, context.DeadlineExceeded
	}
	return p.previewPrices.ReadSellerPrice(ctx, ch, target, offer)
}

func TestAtomicRetailPreviewAndRetry(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local publisher test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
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
	tag := fmt.Sprint(time.Now().UnixNano())
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	for _, price := range []struct{ retail, want int64 }{
		{100000, 120000}, {100001, 120100}, {123400, 148100}, {1, 100},
	} {
		got, err := ce.FlowwowRetailPrice(ctx, pool, "255831", 14, price.retail)
		must(err)
		if got != price.want {
			t.Fatalf("Flowwow markup for %d kopecks: got %d, want %d", price.retail, got, price.want)
		}
	}
	for _, item := range []struct {
		shop     string
		category int64
	}{{"255831", 15}, {"999999", 14}} {
		fee, e := ce.FlowwowRetailPrice(ctx, pool, item.shop, item.category, 123400)
		must(e)
		if fee != 0 {
			t.Fatal("unconfirmed tariff leaking", fee)
		}
	}
	var cust int64
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',NOW()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&cust))
	actor := Actor{CustomerID: cust, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, e := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Test price " + tag, PriceMinor: 10000, CatalogSection: "plants"})
	must(e)
	variants, e := repo.ListProductVariants(ctx, product.ID)
	must(e)
	v := variants[0].ID
	defer func() {
		for _, table := range []string{"catalog_editor_remote_links", "catalog_editor_publications", "catalog_editor_price_publications"} {
			pool.Exec(ctx, "DELETE FROM "+table+" WHERE variant_id=$1", v)
		}
		pool.Exec(ctx, "DELETE FROM flowwow_item_tariffs WHERE shop_id='unit-test' AND category_id=119")
		pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", cust)
		pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product.ID)
		pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", cust)
	}()
	exec := func(sql string, args ...any) { _, e := pool.Exec(ctx, sql, args...); must(e) }
	exec("UPDATE products SET category_id=(SELECT id FROM categories WHERE name='Растения' ORDER BY id LIMIT 1) WHERE id=$1", product.ID)
	for _, c := range []string{"wb", "ozon", "flowwow"} {
		exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,preserve_price) VALUES($1,$2,'mock',$3,$3,TRUE)", v, c, fmt.Sprint(v+500000))
	}
	for _, c := range []string{"package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm"} {
		exec("INSERT INTO variant_attribute_values(variant_id,attribute_id,value) SELECT $1,id,'20'::jsonb FROM attribute_definitions WHERE code=$2 ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value", v, c)
	}
	t.Run("owner preview and non-compounding auto price", func(t *testing.T) {
		live := NewPostgresRepository(pool).WithEditorPublicationMode("live")
		exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,preserve_price) VALUES($1,'wb','live',$2,$2,TRUE)", v, tag)
		defer exec("DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND execution_mode='live'", v)
		base, _, ok, e := procurement.EditorRetailMarketplacePrice(ctx, pool, v, "wb", 10000)
		must(e)
		if !ok {
			t.Fatal("no quote")
		}
		setPrice := func(n int64) {
			exec("UPDATE marketplace_price_checks SET last_checked_at=now(),observation=jsonb_build_object('status','matches','targetMinor',$2::bigint,'sellerMinor',$2::bigint) WHERE variant_id=$1 AND channel='wb'", v, n)
		}
		setPrice(base)
		in := PlantOfferRequest{Channel: "wb", Percent: 10}
		plan, e := live.PlantOffers(ctx, actor, in)
		must(e)
		if plan.Changed != 1 {
			t.Fatalf("expected one test offer: %v", plan.Lines)
		}
		in.Confirm = plan.Token
		_, e = live.PlantOffers(ctx, actor, in)
		must(e)
		got, _, _, e := procurement.EditorRetailMarketplacePrice(ctx, pool, v, "wb", 10000)
		must(e)
		if got != offerRubles(base/100, 10, 0)*100 {
			t.Fatal(base, got)
		}
		t.Run("WB confirmed increase is independent only of stopped packaging readback", func(t *testing.T) {
			exec(`INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,payload,progress,updated_at)
 VALUES($1,'wb','live','packcheck','needs_attention',jsonb_build_object('action','update','packagingOnly',true,'existingId',$2::text),
 jsonb_build_object('stage','packaging-readback','checks',10,'ids',jsonb_build_object('productId',$2::text,'offerId',$2::text)),now()-interval '1 hour')`, v, tag)
			defer exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1 AND channel='wb'", v)
			old, zero := got-100, int64(0)
			req := ce.Request{VariantID: v, PriceMinor: 10000, Price: &ce.PriceRequest{Automatic: true, TargetID: tag, PriceMinor: got, PreviousMinor: &old, CompareAtMinor: &zero}}
			check := func(want bool) {
				t.Helper()
				busy, err := ce.PriceCommandBusy(ctx, pool, req, "wb", "live", "formula")
				if err != nil || busy != want {
					t.Fatalf("busy=%v want=%v err=%v", busy, want, err)
				}
			}
			check(false)
			req.Price.TargetID = "different"
			check(true)
			req.Price.TargetID = tag
			exec("UPDATE catalog_editor_publications SET status='processing' WHERE variant_id=$1 AND channel='wb'", v)
			check(true)
			exec("UPDATE catalog_editor_publications SET status='needs_attention',progress=jsonb_set(progress,'{checks}','9') WHERE variant_id=$1 AND channel='wb'", v)
			check(true)
		})
		pending, e := live.PlantOffers(ctx, actor, PlantOfferRequest{Channel: "wb", Stock: map[string]int64{tag: 31}})
		must(e)
		if len(pending.Lines) != 1 || pending.Lines[0].Saved != got || pending.Changed != 0 {
			t.Fatal("pending price without acquisition cost", pending)
		}
		exec("UPDATE product_variants SET current_unit_cost_rub=1 WHERE id=$1", v)
		pending, e = live.PlantOffers(ctx, actor, PlantOfferRequest{Channel: "wb", Stock: map[string]int64{tag: 31}})
		must(e)
		if pending.Changed != 1 || pending.Lines[0].Next >= got {
			t.Fatal("pending price must decrease", pending)
		}
		exec("UPDATE product_variants SET current_unit_cost_rub=NULL WHERE id=$1", v)
		setPrice(got)
		in.Confirm = ""
		plan, e = live.PlantOffers(ctx, actor, in)
		must(e)
		if plan.Changed != 0 {
			t.Fatal("compounded")
		}
		in.Percent = 0
		plan, e = live.PlantOffers(ctx, actor, in)
		must(e)
		in.Confirm = plan.Token
		_, e = live.PlantOffers(ctx, actor, in)
		must(e)
		got, _, _, e = procurement.EditorRetailMarketplacePrice(ctx, pool, v, "wb", 10000)
		must(e)
		if got != base {
			t.Fatal("failed to restore")
		}
		setPrice(base)
		exec("UPDATE product_variants SET current_unit_cost_rub=20 WHERE id=$1", v)
		in = PlantOfferRequest{Channel: "wb", Stock: map[string]int64{tag: 20}}
		if _, e = live.PlantOffers(ctx, actor, in); e == nil {
			t.Fatal("low stock allowed")
		}
		in.Stock[tag] = 30
		plan, e = live.PlantOffers(ctx, actor, in)
		must(e)
		if len(plan.Lines) != 1 || plan.Changed != 1 {
			t.Fatal(plan)
		}
		first := plan.Lines[0].Next
		in.Stock[tag] = 31
		plan, e = live.PlantOffers(ctx, actor, in)
		must(e)
		if plan.Changed != 1 || plan.Lines[0].Next >= first {
			t.Fatal("stock markup boundary", plan)
		}
		in.Confirm = plan.Token
		_, e = live.PlantOffers(ctx, actor, in)
		must(e)
		got, _, _, e = procurement.EditorRetailMarketplacePrice(ctx, pool, v, "wb", 10000)
		must(e)
		if got != plan.Lines[0].Next {
			t.Fatal("stock quote mismatch", got)
		}
		exec("UPDATE product_variants SET current_unit_cost_rub=30 WHERE id=$1", v)
		got, _, _, e = procurement.EditorRetailMarketplacePrice(ctx, pool, v, "wb", 10000)
		must(e)
		if got != base {
			t.Fatal("stale cost applied")
		}
		exec("DELETE FROM plant_price_offers WHERE variant_id=$1", v)
		exec("UPDATE product_variants SET current_unit_cost_rub=NULL WHERE id=$1", v)
	})
	t.Run("linked auto Ozon variant can save without an open price preview", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: v, PriceMode: "auto",
			Marketplace: EditorMarketplace{Ozon: EditorChannel{Enabled: true}},
		}}}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, product.ID, plan, true, true); err != nil {
			t.Fatal(err)
		}
		var entries int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='ozon'", v).Scan(&entries); err != nil {
			t.Fatal(err)
		}
		if entries != 0 {
			t.Fatalf("content-only save staged %d Ozon prices", entries)
		}
	})
	prices := previewPrices{"wb": 100, "ozon": 100, "flowwow": 100}
	repo.WithEditorPriceReader(prices)
	t.Run("unchanged retail checks WB in both directions and sends only the approved price", func(t *testing.T) {
		const site = 10000
		change := RetailPriceChange{VariantID: v, SitePriceMinor: site, CheckWBPrice: true}
		for _, old := range []int64{99999999, 100} {
			prices["wb"] = old
			preview, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{change})
			must(err)
			if len(preview.Prices) != 1 {
				t.Fatalf("expected WB comparison: %+v", preview)
			}
			line := preview.Prices[0]
			if line.Channel != "wb" || line.PreviousMinor != old || (old == 100) != (line.NextMinor > old) {
				t.Fatalf("incorrect comparison: %+v", line)
			}
			var rev int64
			var saveID string
			must(pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&rev, &saveID))
			cmd := EditorCommit{Base: &rev, SaveID: saveID, PriceApproval: preview.Fingerprint}
			_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
			must(err)
			_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
			must(err)
			var request ce.Request
			must(pool.QueryRow(ctx, `SELECT payload FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND approved_at IS NOT NULL`, v).Scan(&request))
			base, discount := procurement.WildberriesPriceFields(request.Price.PriceMinor, *request.Price.CompareAtMinor)
			if base*(100-discount) != line.NextMinor || *request.Price.PreviousMinor != old {
				t.Fatalf("queued price differs from approval: %+v", request.Price)
			}
			exec("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", v)
			prices["wb"] = line.NextMinor
			var observed MarketplacePriceObservation
			must(repo.checkMarketplacePrice(ctx, v, "wb", &observed))
			var jobs int
			must(pool.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb'", v).Scan(&jobs))
			if observed.Status != "matches" || jobs != 0 {
				t.Fatalf("matching WB seller price scheduled an update: %+v, jobs=%d", observed, jobs)
			}
			same, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{change})
			must(err)
			if len(same.Prices) != 0 {
				t.Fatalf("unchanged WB prompted: %+v", same)
			}
		}
		prices["wb"] = 0
		warning, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{change})
		must(err)
		if len(warning.Prices) != 0 || len(warning.Warnings) != 1 {
			t.Fatalf("unavailable price: %+v", warning)
		}
		var rev int64
		var saveID string
		must(pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&rev, &saveID))
		_, err = repo.CommitEditor(ctx, actor, product.ID, EditorCommit{Base: &rev, SaveID: saveID, PriceApproval: warning.Fingerprint})
		must(err)
		prices["wb"] = 100
		manual := int64(234500)
		change.WBPriceMinor = &manual
		preview, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{change})
		must(err)
		if len(preview.Prices) != 1 {
			t.Fatalf("manual price not compared: %+v", preview)
		}
		conf := EditorPlan{Variants: []EditorVariantPlan{{VariantID: v, PriceMode: "manual", WBPrice: "2345", PriceSyncExcluded: []string{"wb"}, Marketplace: EditorMarketplace{Ozon: EditorChannel{PublicationPaused: true}}, Flowwow: EditorChannel{PublicationPaused: true}}}}
		must(pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&rev, &saveID))
		cmd := EditorCommit{Base: &rev, SaveID: saveID, Config: &conf}
		if _, err = repo.CommitEditor(ctx, actor, product.ID, cmd); err == nil {
			t.Fatal("unconfirmed manual price accepted")
		}
		cmd.PriceApproval = preview.Fingerprint
		_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
		must(err)
		var explicit ce.Request
		must(pool.QueryRow(ctx, `SELECT payload FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND price_origin='explicit' AND approved_at IS NOT NULL`, v).Scan(&explicit))
		if explicit.Price.PriceMinor != manual {
			t.Fatalf("wrong manual price %+v", explicit.Price)
		}
		exec("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", v)
		exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1", v)
		exec("DELETE FROM catalog_editor_plans WHERE product_id=$1", product.ID)
	})
	next := int64(123400)
	packageEdits := map[string]any{"package_length_cm": float64(25), "package_winter_length_cm": float64(25)}
	changes := []RetailPriceChange{{VariantID: v, SitePriceMinor: next, Attributes: packageEdits}}
	preview, e := repo.PreviewEditorPrices(ctx, actor, product.ID, changes)
	must(e)
	if len(preview.Warnings) != 1 || len(preview.Prices) != 2 {
		t.Fatal(preview)
	}
	exec("INSERT INTO flowwow_item_tariffs VALUES('unit-test',119,false,1100,250,2200,'fixture only',now(),20)")
	t.Run("hourly comparison fixes each marketplace and respects opt-outs before dispatch", func(t *testing.T) {
		for _, ch := range []string{"wb", "ozon", "flowwow"} {
			must(repo.checkMarketplacePrice(ctx, v, ch, &MarketplacePriceObservation{}))
			must(repo.checkMarketplacePrice(ctx, v, ch, &MarketplacePriceObservation{}))
			var jobs int
			must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel=$2 AND status='queued' AND created_by IS NULL AND payload#>>'{price,automatic}'='true'`, v, ch).Scan(&jobs))
			if jobs != 1 {
				t.Fatalf("%s: expected exactly one automatic job, got %d", ch, jobs)
			}
		}
		exec(`UPDATE catalog_editor_price_publications SET status='needs_attention', updated_at=now()-interval '2 hours',
 message='Площадка продолжает возвращать другую цену или скидку после отправки.',
 progress='{"stage":"price-verify","checks":90,"ambiguous":true}' WHERE channel='wb' AND variant_id=$1`, v)
		must(repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}))
		var stuck int
		must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='needs_attention'`, v).Scan(&stuck))
		if stuck != 1 {
			t.Fatal("ambiguous request was retried")
		}
		reader := repo.editorPriceReader
		defer func() { repo.editorPriceReader = reader }()
		zero := int64(0)
		repo.editorPriceReader = confirmedPriceFields{ce.SellerPrice{Minor: prices["wb"], WBBaseMinor: prices["wb"], WBDiscount: &zero, WBClubDiscount: &zero, WBClubMinor: prices["wb"]}}
		exec(`UPDATE catalog_editor_price_publications SET message='Не удалось прочитать цену' WHERE channel='wb' AND variant_id=$1`, v)
		if err := repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}); err == nil || !strings.Contains(err.Error(), "ещё проверяется") {
			t.Fatalf("expected unresolved comparison, got %v", err)
		}
		must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='needs_attention'`, v).Scan(&stuck))
		if stuck != 1 {
			t.Fatal("failed read permitted resubmission")
		}
		exec(`UPDATE catalog_editor_price_publications SET message='Площадка продолжает возвращать другую цену или скидку после отправки.' WHERE channel='wb' AND variant_id=$1`, v)
		must(repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}))
		must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='superseded'`, v).Scan(&stuck))
		if stuck != 1 {
			t.Fatal("expired comparison blocked new automatic command")
		}
		var current ce.Request
		must(pool.QueryRow(ctx, `SELECT payload FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='queued'`, v).Scan(&current))
		base, discount := procurement.WildberriesPriceFields(current.Price.PriceMinor, *current.Price.CompareAtMinor)
		repo.editorPriceReader = confirmedPriceFields{ce.SellerPrice{Minor: base * (100 - discount), WBBaseMinor: base * 100, WBDiscount: &discount, WBClubDiscount: &zero}}
		exec(`UPDATE catalog_editor_price_publications SET status='needs_attention', updated_at=now()-interval '2 hours',
 message='Площадка продолжает возвращать другую цену или скидку после отправки.',
 progress='{"stage":"price-verify","checks":90}' WHERE channel='wb' AND variant_id=$1 AND status='queued'`, v)
		must(repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}))
		must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status<>'superseded'`, v).Scan(&stuck))
		if stuck != 0 {
			t.Fatal("obsolete mismatch left active despite confirmed fields")
		}
		// A different seller base with the same final price must wake the worker.
		net := base * (100 - discount)
		otherDiscount, otherBase := int64(50), net*2
		if discount == otherDiscount {
			otherDiscount, otherBase = 0, net
		}
		repo.editorPriceReader = confirmedPriceFields{ce.SellerPrice{Minor: net, WBBaseMinor: otherBase, WBDiscount: &otherDiscount, WBClubDiscount: &zero}}
		var drift MarketplacePriceObservation
		must(repo.checkMarketplacePrice(ctx, v, "wb", &drift))
		if drift.Status != "queued" {
			t.Fatal("reference price drift ignored")
		}
		exec(`UPDATE catalog_editor_price_publications SET status='failed',progress='{"stage":"price-rejected"}',message='WB отклонил загрузку' WHERE channel='wb' AND variant_id=$1 AND status='queued'`, v)
		repo.editorPriceReader = confirmedPriceFields{ce.SellerPrice{Minor: net, WBBaseMinor: base * 100, WBDiscount: &discount, WBClubDiscount: &zero}}
		var confirmed MarketplacePriceObservation
		must(repo.checkMarketplacePrice(ctx, v, "wb", &confirmed))
		must(pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='superseded' AND message='WB отклонил загрузку'`, v).Scan(&stuck))
		if stuck != 1 || confirmed.Status != "matches" {
			t.Fatal("confirmed seller price retained active rejection or lost its receipt")
		}
		repo.editorPriceReader = prices
		must(repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}))
		plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: v, PriceMode: "auto", PriceSyncExcluded: []string{"wb"}}}}
		exec("INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,$2) ON CONFLICT(product_id) DO UPDATE SET config=excluded.config", product.ID, plan)
		var pending ce.Request
		must(pool.QueryRow(ctx, "SELECT payload FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='wb' AND status='queued'", v).Scan(&pending))
		reason, err := ce.PriceSnapshotCurrent(ctx, pool, pending, "wb", "mock", "formula")
		must(err)
		if reason == "" {
			t.Fatal("queued WB write survived opt-out")
		}
		exec("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", v)
		must(repo.checkMarketplacePrice(ctx, v, "wb", &MarketplacePriceObservation{}))
		must(repo.checkMarketplacePrice(ctx, v, "ozon", &MarketplacePriceObservation{}))
		var channels []string
		must(pool.QueryRow(ctx, "SELECT array_agg(channel) FROM catalog_editor_price_publications WHERE variant_id=$1", v).Scan(&channels))
		if len(channels) != 1 || channels[0] != "ozon" {
			t.Fatalf("opt-out affected wrong channels: %v", channels)
		}
		exec("UPDATE marketplace_price_checks SET due_at=now()+interval '1 hour' WHERE variant_id=$1", v)
		exec("UPDATE product_variants SET base_price_minor=base_price_minor WHERE id=$1", v)
		var due int
		must(pool.QueryRow(ctx, "SELECT count(*) FROM marketplace_price_checks WHERE variant_id=$1 AND due_at<=now()", v).Scan(&due))
		if due != 3 {
			t.Fatalf("site write scheduled %d checks", due)
		}
		originalOzon := prices["ozon"]
		defer func() { prices["ozon"] = originalOzon }()
		var queuedOzon ce.Request
		must(pool.QueryRow(ctx, "SELECT payload FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='ozon'", v).Scan(&queuedOzon))
		prices["ozon"] = queuedOzon.Price.PriceMinor
		workerCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			repo.RunMarketplacePriceChecks(workerCtx, "ozon", slog.New(slog.NewTextHandler(io.Discard, nil)))
		}()
		defer func() { stop(); <-done }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			var hourly bool
			must(pool.QueryRow(ctx, `SELECT COALESCE(last_checked_at IS NOT NULL AND observation->>'status'='matches' AND observation->>'targetMinor'=observation->>'sellerMinor' AND message='' AND due_at BETWEEN last_checked_at+interval '59 minutes' AND last_checked_at+interval '61 minutes',false) FROM marketplace_price_checks WHERE variant_id=$1 AND channel='ozon'`, v).Scan(&hourly))
			if hourly {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("worker did not schedule the next hourly check")
			}
			time.Sleep(10 * time.Millisecond)
		}
		exec("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", v)
		exec("DELETE FROM catalog_editor_plans WHERE product_id=$1", product.ID)
	})
	preview, e = repo.PreviewEditorPrices(ctx, actor, product.ID, changes)
	must(e)
	if len(preview.Prices) != 3 {
		t.Fatal(preview)
	}
	wantFlow := int64(148100)
	for _, line := range preview.Prices {
		if line.Channel == "flowwow" && line.NextMinor != wantFlow {
			t.Fatalf("Flowwow %d want %d", line.NextMinor, wantFlow)
		}
		if line.Channel == "wb" {
			prices["wb"] = line.NextMinor
		}
	}
	preview, e = repo.PreviewEditorPrices(ctx, actor, product.ID, changes)
	must(e)
	if len(preview.Prices) != 2 {
		t.Fatal("WB should be equal already", preview)
	}
	revision := func() int64 {
		var ver int64
		must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", product.ID).Scan(&ver))
		return ver
	}
	base := revision()
	cmd := EditorCommit{Base: &base, SaveID: fmt.Sprintf("00000000-0000-4000-8000-%012d", v), Product: ProductUpdate{Variants: []VariantEdit{{ID: v, PriceMinor: &next, Attributes: packageEdits}}}}
	if _, e = repo.CommitEditor(ctx, actor, product.ID, cmd); e == nil {
		t.Fatal("unconfirmed site price committed")
	}
	cmd.PriceApproval = preview.Fingerprint
	_, e = repo.CommitEditor(ctx, actor, product.ID, cmd)
	must(e)
	_, e = repo.CommitEditor(ctx, actor, product.ID, cmd)
	must(e)
	var jobs int
	must(pool.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND approved_at IS NOT NULL", v).Scan(&jobs))
	if jobs != 2 {
		t.Fatal(jobs)
	}
	exec("UPDATE catalog_editor_price_publications SET status=CASE WHEN channel='flowwow' THEN 'failed' ELSE 'synced' END,progress='{\"stage\":\"price-rejected\"}' WHERE variant_id=$1 AND approved_at IS NOT NULL", v)
	base = revision()
	cmd = EditorCommit{Base: &base, SaveID: fmt.Sprintf("10000000-0000-4000-8000-%012d", v)}
	_, e = repo.CommitEditor(ctx, actor, product.ID, cmd)
	must(e)
	var ch string
	must(pool.QueryRow(ctx, "SELECT channel FROM catalog_editor_price_publications WHERE variant_id=$1 AND status='queued'", v).Scan(&ch))
	if ch != "flowwow" {
		t.Fatal(ch)
	}
	t.Run("an unavailable automatic channel is checked after the site price is saved", func(t *testing.T) {
		exec("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", v)
		repo.WithEditorPriceReader(unavailableOzonPrices{prices})
		retail := next + 10000
		quote, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{{VariantID: v, SitePriceMinor: retail}})
		must(err)
		if quote.Fingerprint == "" || len(quote.Prices) != 2 || len(quote.Warnings) != 1 || !strings.Contains(quote.Warnings[0], "Ozon: истекло время ожидания") {
			t.Fatalf("unexpected quote: %+v", quote)
		}
		base := revision()
		command := EditorCommit{
			Base: &base, SaveID: fmt.Sprintf("20000000-0000-4000-8000-%012d", v), PriceApproval: quote.Fingerprint,
			Product: ProductUpdate{Variants: []VariantEdit{{ID: v, PriceMinor: &retail}}},
		}
		_, err = repo.CommitEditor(ctx, actor, product.ID, command)
		must(err)
		var saved int64
		var waiting bool
		must(pool.QueryRow(ctx, "SELECT base_price_minor FROM product_variants WHERE id=$1", v).Scan(&saved))
		must(pool.QueryRow(ctx, "SELECT due_at<=now() FROM marketplace_price_checks WHERE variant_id=$1 AND channel='ozon'", v).Scan(&waiting))
		if saved != retail || !waiting {
			t.Fatalf("site price=%d, background check due=%t", saved, waiting)
		}
		assertOzonJobs := func(want int) {
			t.Helper()
			var count int
			must(pool.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel='ozon' AND expected_site_price_minor=$2", v, retail).Scan(&count))
			if count != want {
				t.Fatalf("Ozon price jobs=%d, want %d", count, want)
			}
		}
		assertOzonJobs(0)
		if err = repo.checkMarketplacePrice(ctx, v, "ozon", &MarketplacePriceObservation{}); err == nil {
			t.Fatal("the reader is still unavailable")
		}
		assertOzonJobs(0)
		repo.WithEditorPriceReader(prices)
		must(repo.checkMarketplacePrice(ctx, v, "ozon", &MarketplacePriceObservation{}))
		assertOzonJobs(1)
	})
	t.Run("convert existing inactive variant into a three plant kit with linked WB", func(t *testing.T) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		p, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Kit " + tag, PriceMinor: 165000, CatalogSection: "plants"})
		must(err)
		items, err := repo.ListProductVariants(ctx, p.ID)
		must(err)
		kit := items[0].ID
		exec("UPDATE product_variants SET is_active=0 WHERE id=$1", kit)
		exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'wb','mock',$2,$2)", kit, tag)
		exec("INSERT INTO variant_attribute_values(variant_id,attribute_id,value) SELECT $1,attribute_id,value FROM variant_attribute_values WHERE variant_id=$2 ON CONFLICT DO NOTHING", kit, v)
		bundle := &VariantBundle{Discount: 10}
		exec("DELETE FROM inventory WHERE variant_id=$1", kit)
		exec("INSERT INTO warehouses(saby_id,name,city,address,is_active) VALUES('saby-ryazan-main','Main','Ryazan','Test',1) ON CONFLICT(saby_id) DO UPDATE SET is_active=1")
		for i, qty := range []int{40, 30, 43} {
			var sku string
			var partID int64
			ref := fmt.Sprint(kit*10 + int64(i))
			exec("INSERT INTO saby_nomenclature(saby_id,name,balance) VALUES($1,'Plant',$2)", ref, qty)
			must(pool.QueryRow(ctx, `WITH part AS (INSERT INTO products(name,slug,saby_fields) VALUES('Plant',$1,ARRAY['stock']) RETURNING id)
				INSERT INTO product_variants(product_id,label,base_price_minor,saby_id) SELECT id,'D10',55000,$2 FROM part RETURNING id,sku`, tag+ref, ref).Scan(&partID, &sku))
			exec("INSERT INTO inventory(variant_id,warehouse_id,available_qty) SELECT $1,id,$2 FROM warehouses WHERE saby_id='saby-ryazan-main'", partID, qty)
			bundle.Parts = append(bundle.Parts, BundlePart{SKU: sku, Quantity: 1})
		}
		retail := int64(148500)
		preview, err := repo.PreviewEditorPrices(ctx, actor, p.ID, []RetailPriceChange{{VariantID: kit, SitePriceMinor: retail}})
		must(err)
		if len(preview.Prices) != 1 {
			t.Fatalf("missing linked price: %+v", preview)
		}
		var rev int64
		var saveID string
		must(pool.QueryRow(ctx, "SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1", p.ID).Scan(&rev, &saveID))
		result, err := repo.CommitEditor(ctx, actor, p.ID, EditorCommit{Base: &rev, SaveID: saveID, PriceApproval: preview.Fingerprint, Product: ProductUpdate{Variants: []VariantEdit{{ID: kit, PriceMinor: &retail}}}, Bundles: map[int64]*VariantBundle{kit: bundle}})
		must(err)
		items, err = repo.ListProductVariants(ctx, p.ID)
		must(err)
		if len(items) != 1 || items[0].Stock != 30 || items[0].Active {
			t.Fatalf("expected 30 kits without enabling sales: %+v", items)
		}
		var price, parts, jobs int64
		must(pool.QueryRow(ctx, `SELECT base_price_minor,(SELECT count(*) FROM variant_bundle_parts WHERE bundle_id=$1),(SELECT count(*) FROM catalog_editor_price_publications WHERE variant_id=$1 AND approved_at IS NOT NULL) FROM product_variants WHERE id=$1`, kit).Scan(&price, &parts, &jobs))
		if price != retail || parts != 3 || jobs != 0 || !strings.Contains(strings.Join(result.Warnings, " "), "Wildberries") {
			t.Fatalf("price=%d parts=%d jobs=%d warnings=%v", price, parts, jobs, result.Warnings)
		}
	})
}

func TestOptionalWBChecksShareBudgetAndWarning(t *testing.T) {
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		reader sellerPriceReader
	}{
		{"shared deadline", expired, previewPrices{"wb": 123400}}, {"unconfigured", context.Background(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := PostgresRepository{editorPriceReader: tc.reader}
			rows := []frozenSellerPrice{{OptionalWB: true, Retail: 100}, {OptionalWB: true, Retail: 100}, {OptionalWB: true, Retail: 100}}
			out := EditorPricePreview{}
			err := repo.compareSellerPrices(context.Background(), tc.ctx, rows, nil, &out)
			if err != nil || len(out.Prices) != 0 || len(out.Warnings) != 1 {
				t.Fatalf("unexpected result %+v %v", out, err)
			}
			for _, row := range rows {
				if !row.UnavailableWB {
					t.Fatal("unverified price could be sent")
				}
			}
		})
	}
}
