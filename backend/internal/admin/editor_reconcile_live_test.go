package admin

import (
	"context"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
	"time"
)

func TestFieldRepairAdoptsOnlySelectedField(t *testing.T) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires migrated CRM database")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	tag := fmt.Sprint(time.Now().UnixNano())
	var p, v int64
	if e = pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES('Сверка',$1,'draft','plants') RETURNING id`, "reconcile-"+tag).Scan(&p); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DELETE FROM products WHERE id=$1", p)
	if e = pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D11',10000,1) RETURNING id`, p, tag).Scan(&v); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'wb','mock',$2,$3)`, v, tag, "art-"+tag); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", v)
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint,'marketplace','{"wb":{"article":"old","content":{"name":"WB","description":"WB текст"}},"ozon":{"article":"OZ"}}'::jsonb))))`, p, v); e != nil {
		t.Fatal(e)
	}
	in, e := repo.ReadReconciliation(ctx, p, v, "wb")
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DELETE FROM editor_field_repairs WHERE variant_id=$1", v)
	actor := Actor{Role: RoleManager, CustomerID: 1}
	if e = repo.ReserveFieldRepair(ctx, actor, in, ce.RemoteIDs{ProductID: tag, OfferID: "art-" + tag}, tag, "article", "adopt", "new"); e != nil {
		t.Fatal(e)
	}
	got, e := repo.ReadReconciliation(ctx, p, v, "wb")
	if e != nil {
		t.Fatal(e)
	}
	if got.Revision == in.Revision || got.Request.SellerArticle("wb") != "new" || got.Request.Channel.Content.Description != "WB текст" || got.Request.Marketplace.SellerArticle("ozon") != "OZ" {
		t.Fatal("changed fields outside the selected channel article")
	}
	if e = repo.ReserveFieldRepair(ctx, actor, in, ce.RemoteIDs{ProductID: tag, OfferID: "art-" + tag}, tag+"2", "description", "adopt", "stale"); !errors.Is(e, ErrEditorSiteSaveChanged) {
		t.Fatalf("stale repair: %v", e)
	}
}
