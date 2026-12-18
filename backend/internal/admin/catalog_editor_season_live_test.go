package admin

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorSeasonPackagingQueuesLinkedVariants(t *testing.T) {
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
	var database string
	if err = pool.QueryRow(ctx, "select current_database()").Scan(&database); err != nil || database != "ficusin_season_local" {
		t.Skip("requires isolated local seasonal publisher database")
	}
	if err = migrate.Apply(ctx, pool, "../../../timeweb/migrations"); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	var actor Actor
	actor.Role = RoleAdministrator
	if err = pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at)
		VALUES('editor-season-'||gen_random_uuid(),'Editor season test',NOW()) RETURNING id`).Scan(&actor.CustomerID); err != nil {
		t.Fatal(err)
	}
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{
		Name: "Editor season test", CatalogSection: "plants", PriceMinor: 10000,
		VariantAttributes: map[string]any{
			"package_length_cm": 20, "package_width_cm": 10, "package_height_cm": 30,
			"package_winter_length_cm": 31, "package_winter_width_cm": 21, "package_winter_height_cm": 41, "package_weight_grams": 1250,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var variantID int64
	if err = pool.QueryRow(ctx, "SELECT id FROM product_variants WHERE product_id=$1", product.ID).Scan(&variantID); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("season-load-%d-", product.ID)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cleanup, cleanupErr := pgxpool.New(ctx, dsn)
		if cleanupErr != nil {
			t.Error(cleanupErr)
			return
		}
		defer cleanup.Close()
		if _, err := cleanup.Exec(ctx, `DELETE FROM catalog_editor_publications pub USING products p,product_variants v WHERE starts_with(p.slug,$1) AND v.product_id=p.id AND pub.variant_id=v.id`, prefix); err != nil {
			t.Error(err)
		}
		if _, err := cleanup.Exec(ctx, "DELETE FROM products WHERE starts_with(slug,$1)", prefix); err != nil {
			t.Error(err)
		}
		for _, step := range []struct {
			query string
			id    int64
		}{
			{"DELETE FROM catalog_editor_publications WHERE variant_id=$1", variantID},
			{"DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", variantID},
			{"DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID},
			{"DELETE FROM products WHERE id=$1", product.ID},
			{"DELETE FROM customers WHERE id=$1", actor.CustomerID},
		} {
			if _, err := cleanup.Exec(ctx, step.query, step.id); err != nil {
				t.Error(err)
			}
		}
	})
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE product_variants SET is_active=1 WHERE id=$1", variantID)
	exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'wb','mock','season-wb','season-offer'),($1,'ozon','mock','season-ozon','season-ozon-offer'),
		($1,'flowwow','mock','season-flowwow','season-flowwow-offer')`, variantID)
	exec(`INSERT INTO settings(key,value) VALUES('cdek.packaging_season','summer')
		ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`)
	exec("DELETE FROM catalog_editor_sync_jobs WHERE product_id=$1", product.ID)
	exec(`WITH p AS (INSERT INTO products(name,slug)
	SELECT 'Season import', $1::text||n FROM generate_series(1,2048) n RETURNING id),
	v AS (INSERT INTO product_variants(product_id,label) SELECT id,'D13' FROM p RETURNING id,product_id)
	INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id)
	SELECT product_id,id,'ozon','offer_id',$1||id FROM v`, prefix)
	exec("UPDATE settings SET value='winter' WHERE key='cdek.packaging_season'")
	exec("UPDATE settings SET value='winter' WHERE key='cdek.packaging_season'")
	var jobs int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_sync_jobs WHERE product_id=$1 AND packaging_only", product.ID).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("season jobs = %d, error %v", jobs, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var drained bool
	for i := 0; i < 8; i++ {
		var prepared bool
		if err = pool.QueryRow(ctx, "SELECT prepared FROM catalog_editor_sync_jobs WHERE product_id=$1 AND packaging_only", product.ID).Scan(&prepared); err != nil {
			t.Fatal(err)
		}
		var irrelevant int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM catalog_editor_sync_jobs j JOIN products p ON p.id=j.product_id
			WHERE starts_with(p.slug,$1) AND prepared AND publications='[]' AND errors='[]'`, prefix).Scan(&irrelevant); err != nil {
			t.Fatal(err)
		}
		if prepared && irrelevant == 2048 {
			drained = true
			break
		}
		found, err := repo.prepareNextSeasonPackaging(ctx)
		if err != nil || !found {
			t.Fatalf("worker didn't claim job: found=%t err=%v", found, err)
		}
	}
	if !drained {
		t.Fatal("2048 unrelated imports blocked a linked seasonal update")
	}
	var refs []editorSyncPublication
	var issues []EditorSyncIssue
	var prepared bool
	if err = pool.QueryRow(ctx, "SELECT prepared,publications,errors FROM catalog_editor_sync_jobs WHERE product_id=$1 AND packaging_only", product.ID).Scan(&prepared, &refs, &issues); err != nil || !prepared || len(refs) != 3 || len(issues) != 0 {
		t.Fatalf("prepared=%v refs=%+v issues=%+v err=%v", prepared, refs, issues, err)
	}
	for _, ref := range refs {
		var payload ce.Request
		if err = pool.QueryRow(ctx, "SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2", variantID, ref.Channel).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		want := ce.Packaging{Season: "winter", Length: 31, Width: 21, Height: 41, Weight: 1250}
		if !payload.PackagingOnly || payload.Packaging != want || payload.Price != nil || len(payload.Images) != 0 || payload.Name != "" {
			t.Fatalf("unexpected %s packaging payload: %+v", ref.Channel, payload)
		}
	}
	sent := map[string]bool{}
	publisher := editorPublisherFunc(func(_ context.Context, ch string, req ce.Request, progress ce.Progress) (ce.Result, error) {
		if req.VariantID != variantID || !req.PackagingOnly || progress.Stage == "packaging-obsolete" {
			t.Fatalf("wrong publication: %s %+v %+v", ch, req, progress)
		}
		sent[ch] = true
		return ce.Result{Progress: progress, Status: "synced", Message: "verified fixture"}, nil
	})
	for i := 0; i < 3; i++ {
		if err = ce.PublicationStep(ctx, pool, publisher, "mock"); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 3 {
		t.Fatalf("published channels %v", sent)
	}

	// Only a confirmed difference may queue a write, and a concurrent edit wins.
	if _, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET updated_at=now()-interval '2 hours' WHERE variant_id=$1`, variantID); err != nil {
		t.Fatal(err)
	}
	checked := 0
	check := func(ctx context.Context, ch, id string, pack ce.Packaging) (bool, error) {
		checked++
		if pack.Season != "winter" || pack.Length != 31 || id == "" {
			t.Fatal(id, pack)
		}
		return ch == "ozon", nil
	}
	if err = repo.reconcileSeasonSlot(ctx, 0, check); err != nil || checked != 2 {
		t.Fatal(err, checked)
	}
	assertStatus := func(ch, want string) {
		t.Helper()
		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2`, variantID, ch).Scan(&status); err != nil || status != want {
			t.Fatal(ch, status, err)
		}
	}
	assertStatus("wb", "prepared")
	assertStatus("ozon", "synced")
	if err = repo.reconcileSeasonCard(ctx, variantID, "ozon", func(ctx context.Context, ch, id string, p ce.Packaging) (bool, error) {
		_, err := pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention' WHERE variant_id=$1 AND channel=$2`, variantID, ch)
		return false, err
	}); err != nil {
		t.Fatal(err)
	}
	assertStatus("ozon", "needs_attention")
	if _, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='synced' WHERE variant_id=$1`, variantID); err != nil {
		t.Fatal(err)
	}
	// Reproduce a backlog already materialized by the previous deployment.
	// Older bulk work must not hold up a new card or starve under new edits.
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,payload,status,next_attempt_at)
		SELECT v.id,'flowwow','mock','load-'||v.id,jsonb_build_object('variantId',v.id,'productId',p.id,
		'packagingOnly',mod(v.id,2)=0),'prepared',CASE WHEN mod(v.id,2)=0 THEN now()-interval '1 hour' ELSE now() END
		FROM products p JOIN product_variants v ON p.id=v.product_id WHERE starts_with(p.slug,$1)`, prefix); err != nil {
		t.Fatal(err)
	}
	workerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var lanes []bool
	fake := editorPublisherFunc(func(_ context.Context, _ string, req ce.Request, _ ce.Progress) (ce.Result, error) {
		lanes = append(lanes, req.PackagingOnly)
		if len(lanes) == 16 {
			cancel()
		}
		return ce.Result{Status: "synced"}, nil
	})
	ce.RunPublisher(workerCtx, pool, fake, "mock", slog.Default())
	if len(lanes) != 16 {
		t.Fatalf("processed %d ready rows in a mock batch", len(lanes))
	}
	for i, bulk := range lanes {
		if bulk != (i%4 == 3) {
			t.Fatalf("worker order %v", lanes)
		}
	}

}
