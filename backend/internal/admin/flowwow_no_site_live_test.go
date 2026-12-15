package admin

import (
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFlowwowCurrentWithoutSitePhotosLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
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
	must(pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db))
	if db != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tag := fmt.Sprint(time.Now().UnixNano())
	var actorID, productID, variantID int64
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Read without site images',now()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&actorID))
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actorID)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	}()
	must(pool.QueryRow(ctx, `INSERT INTO products(name,slug) VALUES('Антуриум Блэк Бьюти',$1) RETURNING id`, "seller-only-"+tag).Scan(&productID))
	must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,site_gallery_explicit) VALUES($1,'D17',true) RETURNING id`, productID).Scan(&variantID))
	actor := Actor{CustomerID: actorID, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	req := ce.Request{Action: "update", ProductID: productID, VariantID: variantID, ExistingID: "851", SKU: "851"}
	p := ce.Progress{Stage: ce.GalleryConflictStage, IDs: ce.RemoteIDs{OfferID: "851", ProductID: "77577308"}}
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock','77577308','851')`, variantID)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,payload,progress,fingerprint) VALUES($1,'flowwow','mock','needs_attention',$2,$3,'test')`, variantID, req, p)
	must(err)
	must(repo.VerifyCurrentGallery(ctx, actor, productID, variantID, "flowwow"))
	var status string
	var saved ce.Progress
	must(pool.QueryRow(ctx, `SELECT status,progress FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, variantID).Scan(&status, &saved))
	if status != "queued" || saved.Stage != ce.CurrentGalleryCheck || len(saved.CheckSitePhotos) != 0 || saved.IDs.ProductID != p.IDs.ProductID {
		t.Fatal(status, saved)
	}
}
