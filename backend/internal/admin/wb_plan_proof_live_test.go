package admin

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWBCurrentPlanReadOnLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var db string
	must(pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db))
	if db != "ficusin_local_publisher_test" {
		t.Skip("requires isolated publisher fixture database")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tag := fmt.Sprint(time.Now().UnixNano())
	var actorID, productID, variantID int64
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'WB retry fixture',NOW()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&actorID))
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actorID)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	}()
	actor := Actor{CustomerID: actorID, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "WB retry " + tag, Description: "Описание", PriceMinor: 10000, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13, "height_cm": 28}})
	must(err)
	productID = product.ID
	variants, err := repo.ListProductVariants(ctx, productID)
	must(err)
	if len(variants) != 1 {
		t.Fatal("fixture variant missing")
	}
	variantID = variants[0].ID
	exec := func(query string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, query, args...); must(err) }
	exec(`INSERT INTO product_media(product_id,variant_id,object_key) VALUES($1,$2,'https://images.example.test/photo.jpg')`, productID, variantID)
	for _, c := range []string{"package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm"} {
		exec(`INSERT INTO variant_attribute_values(variant_id,attribute_id,value) SELECT $1,id,'20'::jsonb FROM attribute_definitions WHERE code=$2 ON CONFLICT(variant_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`, variantID, c)
	}
	for i, mode := range []string{"link", "create"} {
		ids := ce.RemoteIDs{OfferID: "самшит 25", ProductID: "900701130", Barcode: "2049809422178"}
		stage, message := "price", "Связь WB изменилась. Цена не отправлялась"
		if i == 1 {
			ids = ce.RemoteIDs{OfferID: "филодендрон оранж.", ProductID: "788219208", Barcode: "2048625253058"}
			stage, message = ce.WBLinkedGalleryReadback, "В карточке 8 фото, ожидалось 10. Проверьте галерею в кабинете Wildberries."
		}
		name := "Актуальный текст"
		w := ce.Channel{Enabled: i == 0, Mode: mode, Article: &ids.OfferID, ExistingID: ids.ProductID, Name: &name}
		plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: variantID, Marketplace: ce.Marketplace{WB: w}}}}
		exec(`INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,$2) ON CONFLICT(product_id) DO UPDATE SET config=excluded.config`, productID, plan)
		exec(`DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, variantID)
		exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,barcode) VALUES($1,'wb','mock',$2,$3,$4)`, variantID, ids.ProductID, ids.OfferID, ids.Barcode)
		raw := ce.Request{Action: "update", ProductID: productID, VariantID: variantID, ExistingID: "obsolete"}
		count := 10
		receipt := ce.Progress{Stage: stage, IDs: ids, PhotoCount: &count}
		exec(`INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,payload,progress,message,fingerprint)
 VALUES($1,'wb','mock','needs_attention',$2,$3,$4,'old') ON CONFLICT(variant_id,channel) DO UPDATE SET status='needs_attention',payload=$2,progress=$3,message=$4`, variantID, raw, receipt, message)
		view, err := repo.ReadEditorPlan(ctx, productID)
		must(err)
		if len(view.Publications) != 1 || !view.Publications[0].CanCheckCurrent {
			t.Fatal("missing explicit plan check", view.Publications)
		}
		must(repo.VerifyCurrentGallery(ctx, actor, productID, variantID, "wb"))
		reader := wbProofReader(func(p ce.Progress) ce.Result {
			if p.Stage != ce.CurrentGalleryCheck || p.CurrentWBPlan == nil || p.CurrentWBPlan.ExistingID != ids.ProductID || p.CurrentWBPlan.Action != "update" || *p.CurrentWBPlan.Channel.Name != name || p.CurrentWBPlan.Barcode != ids.Barcode {
				t.Fatal("invalid current plan", p)
			}
			if i == 1 {
				exec(`UPDATE catalog_editor_remote_links SET remote_id='changed' WHERE variant_id=$1`, variantID)
			}
			return ce.Result{Status: "synced", Progress: p, Message: "proof"}
		})
		must(ce.PublicationStep(ctx, pool, reader, "mock"))
		var state, remote string
		must(pool.QueryRow(ctx, `SELECT j.status,l.remote_id FROM catalog_editor_publications j JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode) WHERE j.variant_id=$1`, variantID).Scan(&state, &remote))
		if i == 0 && (state != "synced" || remote != ids.ProductID) || i == 1 && (state != "needs_attention" || remote != "changed") {
			t.Fatalf("unverified proof accepted %s %s", state, remote)
		}
	}
}

type wbProofReader func(ce.Progress) ce.Result

func (reader wbProofReader) Advance(_ context.Context, _ string, _ ce.Request, p ce.Progress) (ce.Result, error) {
	return reader(p), nil
}
