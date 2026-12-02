package admin

import (
	"context"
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
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cleanup, cleanupErr := pgxpool.New(ctx, dsn)
		if cleanupErr != nil {
			t.Error(cleanupErr)
			return
		}
		defer cleanup.Close()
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
	exec("UPDATE settings SET value='winter' WHERE key='cdek.packaging_season'")
	exec("UPDATE settings SET value='winter' WHERE key='cdek.packaging_season'")
	var jobs int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_sync_jobs WHERE product_id=$1 AND packaging_only", product.ID).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("season jobs = %d, error %v", jobs, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		var prepared bool
		if err = pool.QueryRow(ctx, "SELECT prepared FROM catalog_editor_sync_jobs WHERE product_id=$1 AND packaging_only", product.ID).Scan(&prepared); err != nil {
			t.Fatal(err)
		}
		if prepared {
			break
		}
		found, err := repo.prepareNextSeasonPackaging(ctx)
		if err != nil || !found {
			t.Fatalf("worker didn't claim job: found=%t err=%v", found, err)
		}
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

}
