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

func TestOzonCurrentPlanReadOnLocalDatabase(t *testing.T) {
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
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Ozon retry fixture',NOW()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&actorID))
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actorID)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	}()
	actor := Actor{CustomerID: actorID, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Ozon retry " + tag, Description: "Описание", PriceMinor: 10000, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13, "height_cm": 28}})
	must(err)
	productID = product.ID
	variants, err := repo.ListProductVariants(ctx, productID)
	must(err)
	if len(variants) != 1 {
		t.Fatal("fixture variant missing")
	}
	variantID = variants[0].ID
	offer, name := "самшит 25", "Бонсай Самшит Харланда"
	market := ce.Marketplace{Ozon: ce.Channel{Article: &offer, Name: &name, Attributes: map[string]any{"9024": offer, "4191": "старое<br/>описание"}}}
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: variantID, Marketplace: market}}}
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,$2)`, productID, plan)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,sku,barcode) VALUES($1,'ozon','mock','3830388560',$2,'3698607827','barcode')`, variantID, offer)
	must(err)
	old := ce.Request{VariantID: variantID, ProductID: productID, ExistingID: "старый артикул", Action: "update"}
	next := old
	next.ExistingID = offer
	next.Channel = market.Ozon
	for _, task := range []int64{0, 123} {
		receipt := ce.Progress{TaskID: task, Stage: "update", IDs: ce.RemoteIDs{OfferID: "old"}}
		message := "В Ozon больше 15 фото. Изменения (название, характеристика №9024) не отправлены, чтобы сохранить галерею."
		if task > 0 {
			receipt.Stage = ce.OzonImportSkipped
			message = "Ozon не подтвердил изменения (описание, характеристика №4191). Повторной отправки не было."
		}
		_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,payload,progress,message,fingerprint,pending_payload,pending_fingerprint)
    VALUES($1,'ozon','mock','needs_attention',$2,$3,$4,'old',$5,'new') ON CONFLICT(variant_id,channel) DO UPDATE SET status='needs_attention',payload=$2,progress=$3,message=$4,fingerprint='old',pending_payload=$5,pending_fingerprint='new'`, variantID, old, receipt, message, next)
		must(err)
		must(repo.RetryEditorPublication(ctx, actor, productID, variantID, "ozon"))
		calls := 0
		check := ozonPlanReadFixture(func(s ce.Progress) ce.Result {
			calls++
			p := s.CurrentOzonPlan
			if s.Stage != ce.OzonPlanRead || !p.Valid() || p.Target.OfferID != offer || p.Target.ProductID != "3830388560" || p.Pending == nil ||
				task == 0 && p.Name != name || task > 0 && p.Description != "Описание" {
				t.Fatalf("incorrect live selection: %+v", p)
			}
			if task > 0 {
				_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET remote_id='different' WHERE variant_id=$1`, variantID)
				must(err)
			}
			return ce.Result{Progress: s, Status: "synced", Message: "OK"}
		})
		must(ce.PublicationStep(ctx, pool, check, "mock"))
		var status, hash string
		var pending bool
		must(pool.QueryRow(ctx, `SELECT status,fingerprint,pending_payload IS NOT NULL FROM catalog_editor_publications WHERE variant_id=$1`, variantID).Scan(&status, &hash, &pending))
		if task == 0 {
			var confirmed ce.Progress
			must(pool.QueryRow(ctx, `SELECT progress FROM catalog_editor_publications WHERE variant_id=$1`, variantID).Scan(&confirmed))
			if confirmed.IDs.OfferID != offer || confirmed.IDs.ProductID != "3830388560" {
				t.Fatal("stale confirmation", confirmed.IDs)
			}
		}
		if calls != 1 || task == 0 && (status != "synced" || hash != "new" || pending) || task > 0 && (status != "needs_attention" || hash != "old" || !pending) {
			t.Fatalf("unexpected result: %d %s %s %t", calls, status, hash, pending)
		}
	}
}

type ozonPlanReadFixture func(ce.Progress) ce.Result

func (f ozonPlanReadFixture) Advance(_ context.Context, _ string, _ ce.Request, p ce.Progress) (ce.Result, error) {
	return f(p), nil
}
