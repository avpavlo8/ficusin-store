package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorSabyTwoSizesKeepSeparateLinks(t *testing.T) {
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
	var customer, product int64
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',NOW()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&customer))
	must(pool.QueryRow(ctx, "INSERT INTO products(name,slug,status) VALUES('Самшит',$1,'draft') RETURNING id", tag).Scan(&product))
	defer func() {
		pool.Exec(ctx, "DELETE FROM catalog_editor_publications WHERE product_id=$1", product)
		pool.Exec(ctx, "DELETE FROM catalog_editor_references WHERE scope LIKE $1", tag+"%")
		pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", customer)
		pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product)
		pool.Exec(ctx, "DELETE FROM saby_nomenclature WHERE saby_id LIKE $1", tag+"%")
		pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", customer)
	}()
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	plan := EditorPlan{}
	type size struct {
		label, code, id string
		variant         int64
	}
	sizes := []size{{label: "D13", code: "X8472414-" + tag, id: tag + "13"}, {label: "D17", code: "X504417259-" + tag, id: tag + "17"}, {label: "без связей"}}
	for i := range sizes {
		s := &sizes[i]
		must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,base_price_minor,is_active) VALUES($1,$2,10000,1) RETURNING id", product, s.label).Scan(&s.variant))
		v := EditorVariantPlan{VariantID: s.variant}
		if s.code != "" {
			name := "Самшит " + s.label
			_, e := pool.Exec(ctx, "INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,$3)", s.id, s.code, name)
			must(e)
			metadata := ce.SabyMetadata{ID: s.id, UUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", s.variant), Code: s.code, Category: EditorCategory{ID: "plants", Name: "Растения"}, Folder: EditorCategory{ID: "bonsai", Name: "Бонсай " + s.label}}
			raw, e := json.Marshal(metadata)
			must(e)
			must(repo.CacheEditorReference(ctx, "saby", "linked-card", s.id, raw))
			hits, e := repo.SearchSabyLinkCandidates(ctx, s.code)
			must(e)
			if len(hits) != 1 || hits[0].ID != s.id || hits[0].Name != name || hits[0].Category == nil || *hits[0].Category != metadata.Category || hits[0].Folder == nil || *hits[0].Folder != metadata.Folder {
				t.Fatalf("%s candidates %+v", s.label, hits)
			}
			v.Saby = EditorSaby{Mode: "link", ExistingCode: s.code}
		}
		plan.Variants = append(plan.Variants, v)
	}
	save := func(n int) error {
		var rev int64
		must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", product).Scan(&rev))
		_, e := repo.CommitEditor(ctx, actor, product, EditorCommit{SaveID: fmt.Sprintf("00000000-0000-4000-8000-%012d", product*10+int64(n)), Base: &rev, Config: &plan})
		return e
	}
	must(save(0))
	check := func() {
		t.Helper()
		view, e := repo.ReadEditorPlan(ctx, product)
		must(e)
		for _, s := range sizes {
			link, ok := view.SabyLinks[s.variant]
			if s.code == "" {
				if ok {
					t.Fatal("empty variant inherited a link")
				}
				continue
			}
			if !ok || link.Code != s.code || link.ID != s.id || link.Name != "Самшит "+s.label || link.Folder.Name != "Бонсай "+s.label || link.Category.Name != "Растения" {
				t.Fatalf("%s reopens as %+v", s.label, link)
			}
		}
	}
	check()
	for i, code := range []string{"X-not-found", "", sizes[1].code, sizes[0].code} {
		if i == 3 {
			_, e := pool.Exec(ctx, "INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Duplicate')", tag+"duplicate", code)
			must(e)
		}
		plan.Variants[0].Saby.ExistingCode = code
		if e := save(i + 1); e == nil {
			t.Fatalf("invalid replacement accepted: %q", code)
		}
		check()
	}
}
