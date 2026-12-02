package admin

import (
	"context"

	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorMoveD13IntoD17LeavesArchivedSource(t *testing.T) {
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
	var cust, a, b, d13, d17, archive int64
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',NOW()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&cust))
	card := func(s string) int64 {
		var id int64
		must(pool.QueryRow(ctx, "INSERT INTO products(name,slug,status,description,care_instructions) VALUES($1,$2,'published',$1,'Общий уход') RETURNING id", s, tag+s).Scan(&id))
		return id
	}
	a = card("Самшит D17")
	b = card("Самшит D13")
	defer func() {
		pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", cust)
		pool.Exec(ctx, "DELETE FROM products WHERE id=ANY($1)", []int64{a, b})
		pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", cust)
	}()
	variant := func(pid int64, label, code string) int64 {
		var id int64
		must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,saby_id,base_price_minor,is_active) VALUES($1,$2,$3,10000,1) RETURNING id", pid, label, tag+code).Scan(&id))
		return id
	}
	d17 = variant(a, "D17", "X504417259")
	d13 = variant(b, "D13", "X8472414")
	archive = variant(b, "archive", "arch")
	exec := func(sql string, args ...any) { _, e := pool.Exec(ctx, sql, args...); must(e) }
	exec("UPDATE product_variants SET archived_at=now(),is_active=0 WHERE id=$1", archive)
	for _, x := range []struct {
		id    int64
		label string
	}{{a, "17"}, {b, "13"}} {
		exec("INSERT INTO product_media(product_id,object_key,is_primary) VALUES($1,$2,1)", x.id, "image-"+x.label)
		exec("INSERT INTO product_external_ids(product_id,provider,id_type,external_id,source) VALUES($1,'ozon','offer_id',$2,'test')", x.id, tag+x.label)
		exec("INSERT INTO product_external_ids(product_id,provider,id_type,external_id,source) VALUES($1,'wildberries','vendor_code',$2,'test')", x.id, tag+"wb"+x.label)
	}
	repo := NewPostgresRepository(pool)
	actor := Actor{CustomerID: cust, Role: RoleManager}
	cmd := PublishedMergeRequest{SourceProductIDs: []int64{b}, TargetProductID: a, SourceVariantID: d13}
	preview, e := repo.PreviewPublishedMerge(ctx, actor, cmd)
	must(e)
	if !preview.Ready || preview.IdentityWarning == "" {
		t.Fatalf("preview %+v", preview)
	}
	cmd.TargetRevision, cmd.SourceRevision = preview.TargetRevision, preview.SourceRevision
	if e = repo.MergePublishedProducts(ctx, actor, cmd); e == nil {
		t.Fatal("merged without confirmation")
	}
	cmd.IdentityConfirmation = preview.IdentityWarning
	must(repo.MergePublishedProducts(ctx, actor, cmd))
	var status string
	must(pool.QueryRow(ctx, "SELECT status FROM products WHERE id=$1", b).Scan(&status))
	if status != "archived" {
		t.Fatal(status)
	}
	var oldSize, redirect int64
	must(pool.QueryRow(ctx, "SELECT product_id FROM product_variants WHERE id=$1", archive).Scan(&oldSize))
	must(pool.QueryRow(ctx, "SELECT product_id FROM product_url_aliases WHERE alias=lower($1)", tag+"Самшит D13").Scan(&redirect))
	if oldSize != b || redirect != a {
		t.Fatal(oldSize, redirect)
	}
	store := catalog.NewPostgresRepository(pool)
	detail, e := store.DetailBySlug(ctx, tag+"Самшит D13")
	must(e)
	if detail.Name != "Самшит D17" || len(detail.Variants) != 2 {
		t.Fatalf("old URL no longer resolves to both sizes: %+v", detail)
	}
	for _, item := range detail.Variants {
		if item.ID == d13 && (item.ContentOverrides["name"] != "Самшит D13" || item.ContentOverrides["description"] != "Самшит D13" || len(item.Images) != 1) {
			t.Fatalf("storefront lost size fields: %+v", item)
		}
	}
	view, e := repo.ReadEditorPlan(ctx, a)
	must(e)
	for id, label := range map[int64]string{d13: "13", d17: "17"} {
		if view.Articles[id]["ozon"] != tag+label || view.Articles[id]["wb"] != tag+"wb"+label {
			t.Fatalf("marketplace links on reopen: %+v", view.Articles)
		}
	}
	reopened, e := repo.ListProductVariants(ctx, a)
	must(e)
	if len(reopened) != 2 {
		t.Fatal(reopened)
	}
	for _, v := range reopened {
		var code string
		must(pool.QueryRow(ctx, "SELECT saby_id FROM product_variants WHERE id=$1", v.ID).Scan(&code))
		if len(v.ExternalIDs) != 2 {
			t.Fatal(v.ExternalIDs)
		}
		switch v.ID {
		case d13:
			if code != tag+"X8472414" || v.ExternalIDs[0].ExternalID != tag+"13" || v.ContentOverrides["name"] != "Самшит D13" || v.ContentOverrides["description"] != "Самшит D13" || v.ContentOverrides["careInstructions"] != nil || len(v.Images) != 1 || v.Images[0] != "image-13" {
				t.Fatalf("D13 %+v", v)
			}
		case d17:
			if code != tag+"X504417259" || v.ExternalIDs[0].ExternalID != tag+"17" || len(v.ContentOverrides) != 0 {
				t.Fatalf("D17 %+v", v)
			}
		default:
			t.Fatalf("unexpected size: %+v", v)
		}
	}
}
