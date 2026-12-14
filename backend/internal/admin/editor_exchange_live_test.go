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

// Real repository/worker boundary with one deliberately stalled WB connection.
func TestEditorSaveRetryAndSlowMarketplaceOnLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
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
	tag := fmt.Sprint(time.Now().UnixNano())
	actor := Actor{Role: RoleManager}
	must(pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Exchange test',now()) RETURNING id`, "exchange-"+tag).Scan(&actor.CustomerID))
	defer exec("DELETE FROM customers WHERE id=$1", actor.CustomerID)
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Exchange " + tag, CatalogSection: "plants", PriceMinor: 10000})
	must(err)
	defer exec("DELETE FROM products WHERE id=$1", product.ID)
	defer exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID)
	variant := int64(0)
	must(pool.QueryRow(ctx, "SELECT id FROM product_variants WHERE product_id=$1", product.ID).Scan(&variant))
	defer exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1", variant)
	defer exec("DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", variant)
	for _, ch := range []string{"ozon", "wb"} {
		id := tag + ch
		exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,$2,'mock',$3,$3)`, variant, ch, id)
		req := ce.Request{ProductID: product.ID, VariantID: variant, Action: "update", ExistingID: id, Name: product.Name}
		raw, err := json.Marshal(req)
		must(err)
		exec(`INSERT INTO catalog_editor_publications(variant_id,channel,fingerprint,payload,status,execution_mode) VALUES($1,$2,'old',$3,'synced','mock')`, variant, ch, raw)
	}
	// A Flowwow link belongs to a publication environment and a particular
	// size. Display it in the catalog without turning it into an editable ID.
	exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'flowwow','live',$2,$2)`, variant, "flow-"+tag)
	for _, mode := range []string{"mock", "live"} {
		cards, err := NewPostgresRepository(pool).WithEditorPublicationMode(mode).ListEditorProducts(ctx, product.ID)
		must(err)
		if len(cards) != 1 || slices.Contains(cards[0].ConnectedChannels, "flowwow") != (mode == "live") {
			t.Fatalf("wrong Flowwow badge in %s mode: %+v", mode, cards)
		}
		for _, id := range cards[0].ExternalIDs {
			if id.Provider == "flowwow" {
				t.Fatal("display-only link became an editable external ID")
			}
		}
	}
	// Establish exactly the same payload the manager's editor will produce next.
	_, err = repo.SyncExistingEditorPlan(ctx, actor, product.ID)
	must(err)
	exec(`UPDATE catalog_editor_publications SET status=CASE WHEN channel='wb' THEN 'failed' ELSE 'synced' END,message='connection refused' WHERE variant_id=$1`, variant)
	assertExchange := func(pending bool, errors int) {
		t.Helper()
		statuses, err := repo.EditorExchangeStatuses(ctx)
		must(err)
		for _, s := range statuses {
			if s.ProductID == product.ID {
				if (pending && !slices.Equal(s.PendingChannels, []string{"wb"})) || (!pending && len(s.PendingChannels) != 0) {
					t.Fatalf("incorrect pending channels: %+v", s)
				}
				if s.Pending != pending || len(s.Errors) != errors || errors > 0 && (s.Errors[0].VariantID != variant || s.Errors[0].Channel != "wb" || s.Errors[0].Message == "") {
					t.Fatalf("incorrect exchange status: %+v", s)
				}
				return
			}
		}
		t.Fatal("missing exchange status")
	}
	assertExchange(false, 1)
	// A waiting price cannot update until this exact card stops blocking it.
	var waitingID int64
	must(pool.QueryRow(ctx, `INSERT INTO catalog_editor_price_publications(product_id,variant_id,channel,target_id,expected_site_price_minor,price_minor,payload,fingerprint,price_origin,status,execution_mode,approved_at)
	VALUES($1,$2,'wb','123',10000,10000,'{"price":{"afterContent":true}}','test','explicit','queued','mock',now()) RETURNING id`, product.ID, variant).Scan(&waitingID))
	exec("UPDATE catalog_editor_publications SET status='needs_attention' WHERE variant_id=$1 AND channel='wb'", variant)
	assertExchange(false, 1)
	exec("UPDATE catalog_editor_publications SET status='prepared' WHERE variant_id=$1 AND channel='wb'", variant)
	exec(`UPDATE catalog_editor_price_publications SET status='needs_attention',payload='{"price":{}}',progress='{"stage":"price-verify"}' WHERE id=$1`, waitingID)
	assertExchange(false, 1)
	blockedView, err := repo.ReadEditorPlan(ctx, product.ID)
	must(err)
	if !slices.ContainsFunc(blockedView.Publications, func(p EditorPublication) bool { return p.Channel == "wb" && p.Status == "blocked" }) {
		t.Fatal("blocked content shown as updating")
	}
	exec("DELETE FROM catalog_editor_price_publications WHERE id=$1", waitingID)
	exec("UPDATE catalog_editor_publications SET status='failed' WHERE variant_id=$1 AND channel='wb'", variant)
	// Before commit a worker cannot see a retry. Rolling back leaves the visible error.
	tx, err := pool.Begin(ctx)
	must(err)
	_, err = repo.enqueueEditorSaveSync(ctx, tx, actor, product.ID, nil)
	must(err)
	assertExchange(false, 1)
	must(tx.Rollback(ctx))
	newSave := func() EditorCommit {
		var revision int64
		var id string
		must(pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&revision, &id))
		return EditorCommit{SaveID: id, Base: &revision}
	}
	input := newSave()
	_, err = repo.CommitEditor(ctx, actor, product.ID, input)
	must(err)
	assertExchange(true, 0)
	entered, release := make(chan string, 1), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	stopped := make(chan error, 1)
	go func() {
		stopped <- ce.PublicationStep(ctx, pool, editorPublisherFunc(func(_ context.Context, ch string, r ce.Request, p ce.Progress) (ce.Result, error) {
			entered <- ch
			select {
			case <-release:
			case <-ctx.Done():
			}
			return ce.Result{Progress: p}, fmt.Errorf("vendor offline")
		}), "mock")
	}()
	select {
	case ch := <-entered:
		if ch != "wb" {
			t.Fatalf("successful channel resent: %s", ch)
		}
	case <-ctx.Done():
		t.Fatal("worker never received the committed retry")
	}
	// Save returns while the marketplace HTTP call is still held open.
	_, err = repo.CommitEditor(ctx, actor, product.ID, newSave())
	must(err)
	close(release)
	released = true
	must(<-stopped)
	assertExchange(false, 1)
	// Transport replay returns the first receipt; an explicit new Save retries WB.
	_, err = repo.CommitEditor(ctx, actor, product.ID, input)
	must(err)
	assertExchange(false, 1)
	_, err = repo.CommitEditor(ctx, actor, product.ID, newSave())
	must(err)
	assertExchange(true, 0)
	var ozonStatus string
	must(pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='ozon'`, variant).Scan(&ozonStatus))
	if ozonStatus != "synced" {
		t.Fatal("successful Ozon receipt changed")
	}
}

func TestOwnerSaveResumesOnlySelectedFailedChannelOnLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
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
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	actor := Actor{Role: RoleOwner}
	must(pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Owner sync test',now()) RETURNING id`, fmt.Sprintf("owner-sync-%d", time.Now().UnixNano())).Scan(&actor.CustomerID))
	defer exec("DELETE FROM customers WHERE id=$1", actor.CustomerID)
	p, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Owner sync", CatalogSection: "plants", PriceMinor: 10000})
	must(err)
	defer exec("DELETE FROM products WHERE id=$1", p.ID)
	defer exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID)
	rows, err := repo.ListProductVariants(ctx, p.ID)
	must(err)
	variant := rows[0].ID
	defer exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1", variant)
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: variant, Saby: EditorSaby{Mode: "create", Category: EditorCategory{ID: "test-category"}, Folder: EditorCategory{ID: "test-folder"}}, Marketplace: EditorMarketplace{WB: EditorChannel{Mode: "link", ExistingID: "123"}, Ozon: EditorChannel{Mode: "link", ExistingID: "seller-456"}}}}}
	save := func() {
		var id string
		var revision int64
		must(pool.QueryRow(ctx, `SELECT gen_random_uuid()::text,editor_revision FROM products WHERE id=$1`, p.ID).Scan(&id, &revision))
		_, err := repo.CommitEditor(ctx, actor, p.ID, EditorCommit{SaveID: id, Base: &revision, Config: &plan})
		must(err)
	}
	save()
	exec(`UPDATE catalog_editor_publications SET status=CASE channel WHEN 'wb' THEN 'failed' WHEN 'ozon' THEN 'synced' ELSE 'processing' END,lease_until='2040-01-01',attempts=17 WHERE variant_id=$1`, variant)
	save()
	var statuses map[string]string
	must(pool.QueryRow(ctx, `SELECT jsonb_object_agg(channel,status) FROM catalog_editor_publications WHERE variant_id=$1`, variant).Scan(&statuses))
	if statuses["wb"] != "queued" || statuses["ozon"] != "synced" || statuses["saby"] != "processing" {
		t.Fatalf("owner repeat: %+v", statuses)
	}
	var attempts int
	var lease bool
	must(pool.QueryRow(ctx, `SELECT attempts,lease_until='2040-01-01' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='saby'`, variant).Scan(&attempts, &lease))
	if attempts != 17 || !lease {
		t.Fatal("owner save reset in-flight lease")
	}
}

func TestClearingLinkedArticlesPreservesLinksAndSkipsEditorQueue(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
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
	tag := fmt.Sprint(time.Now().UnixNano())
	actor := Actor{Role: RoleAdministrator}
	must(pool.QueryRow(ctx, "INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Paused articles',now()) RETURNING id", "pause-"+tag).Scan(&actor.CustomerID))
	defer exec("DELETE FROM customers WHERE id=$1", actor.CustomerID)
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	p, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Pause " + tag, CatalogSection: "plants", PriceMinor: 10000})
	must(err)
	defer exec("DELETE FROM products WHERE id=$1", p.ID)
	defer exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID)
	var variant int64
	must(pool.QueryRow(ctx, "SELECT id FROM product_variants WHERE product_id=$1", p.ID).Scan(&variant))
	defer exec("DELETE FROM catalog_editor_publications WHERE variant_id=$1", variant)
	defer exec("DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", variant)
	for _, ch := range []string{"wb", "ozon", "flowwow"} {
		exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,$2,'mock',$3,$3)", variant, ch, tag+ch)
	}
	exec("INSERT INTO catalog_editor_publications(variant_id,channel,fingerprint,payload,status,execution_mode) VALUES($1,'wb','before-clear','{}','queued','mock'),($1,'ozon','before-clear','{}','failed','mock')", variant)
	ch := EditorChannel{PublicationPaused: true}
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: variant, Marketplace: EditorMarketplace{WB: ch, Ozon: ch}, Flowwow: ch}}}
	for i, config := range []*EditorPlan{&plan, nil} {
		var rev int64
		must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", p.ID).Scan(&rev))
		name := fmt.Sprintf("Saved locally %s %d", tag, i)
		result, err := repo.CommitEditor(ctx, actor, p.ID, EditorCommit{SaveID: fmt.Sprintf("00000000-0000-4000-8000-%012d", p.ID*10+int64(i)), Base: &rev, Config: config, Product: ProductUpdate{Name: &name}})
		must(err)
		if result.Product.Name != name {
			t.Fatal("site edit omitted")
		}
		var links, pubs, unchanged int
		must(pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM catalog_editor_remote_links WHERE variant_id=$1),count(*),count(*) FILTER(WHERE fingerprint='before-clear' AND ((channel='ozon' AND status='failed') OR (channel='wb' AND status='cancelled'))) FROM catalog_editor_publications WHERE variant_id=$1", variant).Scan(&links, &pubs, &unchanged))
		if links != 3 || pubs != 2 || unchanged != 2 {
			t.Fatalf("save %d: links=%d publications=%d expected states=%d", i, links, pubs, unchanged)
		}
		view, err := repo.ReadEditorPlan(ctx, p.ID)
		must(err)
		for _, c := range []string{"wb", "ozon", "flowwow"} {
			if len(view.Config.Variants) != 1 || !view.Config.Variants[0].PublicationPaused(c) {
				t.Fatalf("saved pause missing for %s", c)
			}
		}
	}
}
