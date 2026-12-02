package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAmbiguousOzonSelectionScopeAndSiteSave(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires local PostgreSQL")
	}
	ctx := t.Context()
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
	exec := func(q string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, q, args...); must(err) }
	tag := fmt.Sprintf("%d", time.Now().UnixNano())
	actor := Actor{Role: RoleManager}
	must(pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Manager',now()) RETURNING id`, tag).Scan(&actor.CustomerID))
	defer exec("DELETE FROM customers WHERE id=$1", actor.CustomerID)
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Boxwood " + tag, CatalogSection: "plants", PriceMinor: 10000})
	must(err)
	defer exec("DELETE FROM products WHERE id=$1", product.ID)
	defer exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID)
	var d17, d13 int64
	must(pool.QueryRow(ctx, "UPDATE product_variants SET label='D17' WHERE product_id=$1 RETURNING id", product.ID).Scan(&d17))
	must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label) VALUES($1,'D13') RETURNING id", product.ID).Scan(&d13))
	defer exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1", d17)
	defer exec("DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", d17)
	first, second, small := "самшит-"+tag, "Самшит Харланда-"+tag, "самшит 25-"+tag
	exec(`INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,is_primary)
 VALUES($1,$2,'ozon','offer_id',$4,true),($1,$2,'ozon','offer_id',$5,false),($1,$3,'ozon','offer_id',$6,true)`, product.ID, d17, d13, first, second, small)
	plan, e := repo.ReadEditorPlan(ctx, product.ID)
	must(e)
	options := plan.ArticleCandidates[d17]["ozon"]
	if len(options) != 2 || !slices.Contains(options, first) || !slices.Contains(options, second) || plan.Links[d13]["ozon"] != small {
		t.Fatalf("wrong candidates: %+v %+v", plan.Links, options)
	}
	retail := int64(11000)
	preview, e := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{{VariantID: d17, SitePriceMinor: retail}})
	must(e)
	if len(preview.Prices) > 0 || preview.Fingerprint != "" {
		t.Fatalf("ambiguous channel priced: %+v", preview)
	}
	req := ce.Request{ProductID: product.ID, VariantID: d17, Action: "update", ExistingID: first, PriceMinor: 10000, Price: &ce.PriceRequest{PriceMinor: 12000, TargetID: first}}
	reason, e := ce.PriceSnapshotCurrent(ctx, pool, req, "ozon", "mock", "manual")
	must(e)
	if reason == "" {
		t.Fatal("old price approval could use an ambiguous offer")
	}
	b, e := json.Marshal(req)
	must(e)
	exec(`INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,payload,next_attempt_at)
 VALUES($1,'ozon','mock','prior','prepared',$2,now()-interval '2 days')`, d17, b)
	must(ce.PublicationStep(ctx, pool, editorPublisherFunc(func(context.Context, string, ce.Request, ce.Progress) (ce.Result, error) {
		t.Fatal("old ambiguous publication reached vendor")
		return ce.Result{}, nil
	}), "mock"))
	save := func(ch EditorChannel, price *int64) {
		var rev int64
		var saveID string
		must(pool.QueryRow(ctx, "SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1", product.ID).Scan(&rev, &saveID))
		v := EditorVariantPlan{VariantID: d17, Marketplace: EditorMarketplace{Ozon: ch}}
		in := EditorCommit{SaveID: saveID, Base: &rev, Config: &EditorPlan{Variants: []EditorVariantPlan{v}}}
		if price != nil {
			in.Product.Variants = []VariantEdit{{ID: d17, PriceMinor: price}}
		}
		_, err := repo.CommitEditor(ctx, actor, product.ID, in)
		must(err)
	}
	save(EditorChannel{}, &retail)
	var state string
	must(pool.QueryRow(ctx, "SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='ozon'", d17).Scan(&state))
	if state != "failed" {
		t.Fatalf("unselected job retried: %s", state)
	}
	choice := EditorChannel{Mode: "link", Enabled: true, ReplaceLink: true, Article: &second, ExistingID: "id:851"}
	save(choice, nil)
	must(ce.PublicationStep(ctx, pool, editorPublisherFunc(func(_ context.Context, ch string, r ce.Request, _ ce.Progress) (ce.Result, error) {
		if r.Action != "link" || r.Channel.ExistingID != "id:851" || r.SellerArticle(ch) != second || r.VariantID != d17 {
			t.Fatalf("wrong link request %+v", r)
		}
		return ce.Result{Status: "linked", Progress: ce.Progress{IDs: ce.RemoteIDs{ProductID: "851", OfferID: second}}}, nil
	}), "mock"))
	after, e := repo.ReadEditorPlan(ctx, product.ID)
	must(e)
	if after.Links[d17]["ozon"] != second || len(after.ArticleCandidates[d17]) != 0 || after.Links[d13]["ozon"] != small {
		t.Fatalf("selection lost or leaked %+v", after.Links)
	}
	// Verify both a previous pause and a simultaneous change of price and destinations.
	tx, e := pool.Begin(ctx)
	must(e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'wb','mock','713',$2),($1,'flowwow','mock','714',$3)`, d17, "wb-"+tag, "fw-"+tag)
	must(e)
	config := EditorPlan{Variants: []EditorVariantPlan{{VariantID: d17, Marketplace: EditorMarketplace{Ozon: EditorChannel{PublicationPaused: true}}, Flowwow: EditorChannel{PublicationPaused: true}}}}
	_, e = tx.Exec(ctx, "UPDATE catalog_editor_plans SET config=$1 WHERE product_id=$2", config, product.ID)
	must(e)
	change := RetailPriceChange{VariantID: d17, SitePriceMinor: retail + 100}
	got, e := retailTargets(ctx, tx, product.ID, []RetailPriceChange{change}, "mock")
	must(e)
	if len(got) != 1 || got[0].Channel != "wb" {
		t.Fatalf("saved pause ignored: %+v", got)
	}
	change.ExcludedChannels = []string{"wb", "ozon"}
	got, e = retailTargets(ctx, tx, product.ID, []RetailPriceChange{change}, "mock")
	must(e)
	if len(got) != 1 || got[0].Channel != "flowwow" {
		t.Fatalf("proposed destinations ignored: %+v", got)
	}

}
