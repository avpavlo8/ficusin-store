package admin

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorExternalPhotoImportLocalDatabase(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var db string
	if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&db); err != nil || db != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", err)
	}
	if err := migrate.Apply(ctx, pool, "../../../timeweb/migrations"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixNano()
	var customer int64
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',now()) RETURNING id`, fmt.Sprintf("%d@example.invalid", now), fmt.Sprintf("+7%010d", now%10000000000)).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresRepository(pool).WithEditorSiteURL("https://store.example.test").WithEditorPublicationMode("mock")
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: fmt.Sprintf("external %d", now), PriceMinor: 123400, CatalogSection: "plants"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		pool.Exec(ctx, "DELETE FROM catalog_editor_commits WHERE product_id=$1", product.ID)
		pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", customer)
		pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product.ID)
		pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", customer)
	}()
	variants, err := repo.ListProductVariants(ctx, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := variants[0].ID
	const remote = "https://flowwow-images.com/test/card-photo.jpg"
	photos := []EditorOrderedPhoto{{URL: remote, MarketplaceOnly: true}}
	var rev int64
	if err := pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", product.ID).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	cmd := EditorCommit{Base: &rev, Config: &EditorPlan{Variants: []EditorVariantPlan{{VariantID: id, PhotoOrder: &photos}}}, Galleries: []EditorGallery{{VariantID: id, Photos: []EditorPhotoRef{{ExternalURL: remote}}}}}
	if err := pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&cmd.SaveID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("MP-only import accepted: %v", err)
	}
	photos[0].MarketplaceOnly = false
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&cmd.SaveID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	rows, err := repo.ListVariantMedia(ctx, id)
	if err != nil || len(rows) != 1 || rows[0].URL != remote {
		t.Fatalf("wrong site gallery: %+v %v", rows, err)
	}
	view, err := repo.ReadEditorPlan(ctx, product.ID)
	if err != nil || len(view.Config.Variants) != 1 || view.Config.Variants[0].PhotoOrder == nil || (*view.Config.Variants[0].PhotoOrder)[0] != photos[0] {
		t.Fatalf("saved photo order not readable: %+v %v", view.Config, err)
	}
	// An existing relative site-only image is edited by its public browser URL.
	if _, err := pool.Exec(ctx, "UPDATE product_media SET object_key='/assets/current.jpg' WHERE variant_id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", product.ID).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	cmd.Galleries = nil
	photos[0].URL = "https://another.example.test/assets/current.jpg"
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); !errors.Is(err, ErrEditorConflict) {
		t.Fatalf("untrusted relative alias accepted: %v", err)
	}
	photos[0].URL = "https://store.example.test/assets/current.jpg"
	if _, err := repo.CommitEditor(ctx, actor, product.ID, cmd); err != nil {
		t.Fatalf("relative site photo: %v", err)
	}
}
