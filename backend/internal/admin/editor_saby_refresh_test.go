package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

type codeSource struct {
	ce.SabyMetadataReader
	lookup func(context.Context, string) (ce.SabyMetadata, string, error)
}

func (s codeSource) Configured() bool { return true }
func (s codeSource) LookupEditorSabyCode(ctx context.Context, code string) (ce.SabyMetadata, string, error) {
	return s.lookup(ctx, code)
}

func TestEditorSabyCodeRefresh(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local publisher database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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
		t.Skip("requires isolated local publisher database")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tag := fmt.Sprint(time.Now().UnixNano())
	code := "X" + tag
	var customer, pid, vid, rev int64
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',NOW()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&customer))
	must(pool.QueryRow(ctx, "INSERT INTO products(name,slug,status) VALUES('Молочай D7',$1,'draft') RETURNING id,editor_revision", tag).Scan(&pid, &rev))
	must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,base_price_minor,saby_id) VALUES($1,'D7',28000,$2) RETURNING id", pid, tag).Scan(&vid))
	defer func() {
		clean := func(query string, arg int64) {
			if _, e := pool.Exec(ctx, query, arg); e != nil {
				t.Error(e)
			}
		}
		clean("DELETE FROM catalog_editor_price_publications WHERE variant_id=$1", vid)
		clean("DELETE FROM catalog_editor_publications WHERE variant_id=$1", vid)
		clean("DELETE FROM catalog_editor_commits WHERE product_id=$1", pid)
		clean("DELETE FROM product_external_ids WHERE product_id=$1", pid)
		clean("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", customer)
		clean("DELETE FROM products WHERE id=$1", pid)
		if _, e := pool.Exec(ctx, "DELETE FROM saby_nomenclature WHERE saby_id=$1", tag); e != nil {
			t.Error(e)
		}
		clean("DELETE FROM customers WHERE id=$1", customer)
	}()
	must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", pid).Scan(&rev))
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	name := "Молочай"
	cmd := EditorCommit{SaveID: fmt.Sprintf("00000000-0000-4000-8001-%012d", pid), Base: &rev, Product: ProductUpdate{Name: &name}, Config: &EditorPlan{Variants: []EditorVariantPlan{{VariantID: vid, Saby: EditorSaby{Mode: "link", ExistingCode: code}}}}}
	calls := 0
	reader := codeSource{lookup: func(ctx context.Context, query string) (ce.SabyMetadata, string, error) {
		calls++
		if query != code {
			t.Fatal(query)
		}
		_, e := pool.Exec(ctx, "SELECT 1 FROM products WHERE id=$1 FOR UPDATE NOWAIT", pid)
		must(e)
		if calls == 1 {
			return ce.SabyMetadata{}, "", nil
		}
		return ce.SabyMetadata{Code: code, ID: tag, UUID: "00000000-0000-4000-8000-000000000001"}, name, nil
	}}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("live").WithEditorSabyMetadata(reader, "production", 1)
	if _, err = repo.CommitEditor(ctx, actor, pid, cmd); !errors.Is(err, ErrInvalidInput) || EditorRejectionReason(err) != "saby_code_missing" {
		t.Fatal(err)
	}
	_, err = repo.CommitEditor(ctx, actor, pid, cmd)
	must(err)
	_, err = repo.CommitEditor(ctx, actor, pid, cmd)
	must(err)
	var ok bool
	must(pool.QueryRow(ctx, `SELECT p.name=$1 AND n.code=$2 AND n.missing_since IS NULL AND v.base_price_minor=28000 AND p.editor_revision<>$3 FROM products p JOIN product_variants v ON p.id=v.product_id JOIN saby_nomenclature n ON n.saby_id=v.saby_id WHERE v.id=$4`, name, code, rev, vid).Scan(&ok))
	if !ok || calls != 2 {
		t.Fatalf("saved=%v reads=%d", ok, calls)
	}

	// An old sibling retains a local code but no active mirror record.
	var retired int64
	must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,base_price_minor,saby_id) VALUES($1,'D8',28000,$2) RETURNING id", pid, "old"+tag).Scan(&retired))
	_, err = pool.Exec(ctx, "INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,source) VALUES($1,$2,'saby','code',$3,'manual')", pid, retired, "OLD"+tag)
	must(err)
	must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", pid).Scan(&rev))
	cmd.SaveID = fmt.Sprintf("00000000-0000-4000-8002-%012d", pid)
	cmd.Config.Variants[0].Flowwow = EditorChannel{Enabled: true, Mode: "link", ExistingID: tag, Article: &tag}
	cmd.Config.Variants = append(cmd.Config.Variants, EditorVariantPlan{VariantID: retired, Saby: EditorSaby{Mode: "link", ExistingCode: "OLD" + tag}})
	_, err = repo.CommitEditor(ctx, actor, pid, cmd)
	must(err)
	must(pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow')
 AND NOT EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$2 AND channel='saby')
 AND EXISTS(SELECT 1 FROM product_variants WHERE id=$2 AND saby_id=$3)`, vid, retired, "old"+tag).Scan(&ok))
	if !ok || calls != 2 {
		t.Fatalf("independent publication=%v reads=%d", ok, calls)
	}
	must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", pid).Scan(&rev))
	cmd.SaveID = fmt.Sprintf("00000000-0000-4000-8003-%012d", pid)
	cmd.Config.Variants[1].Saby.ExistingCode = "NEW" + tag
	reader.lookup = func(context.Context, string) (ce.SabyMetadata, string, error) { return ce.SabyMetadata{}, "", nil }
	repo.WithEditorSabyMetadata(reader, "production", 1)
	if _, err = repo.CommitEditor(ctx, actor, pid, cmd); EditorRejectionReason(err) != "saby_code_missing" {
		t.Fatal(err)
	}
}
