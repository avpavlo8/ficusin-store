package admin

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorFlowwowGalleryLocalDatabase(t *testing.T) {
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
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var product, own, other int64
	if err := tx.QueryRow(ctx, "INSERT INTO products(name,slug) VALUES('flowwow gallery',$1) RETURNING id", fmt.Sprintf("gallery-%d", time.Now().UnixNano())).Scan(&product); err != nil {
		t.Fatal(err)
	}
	variant := func(label string, id *int64) {
		t.Helper()
		if err := tx.QueryRow(ctx, "INSERT INTO product_variants(product_id,label) VALUES($1,$2) RETURNING id", product, label).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	variant("D13", &own)
	variant("D17", &other)
	const base = "https://images.example.test/"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	photo := func(id any, name string, sort, primary int) {
		t.Helper()
		exec("INSERT INTO product_media(product_id,variant_id,object_key,sort_order,is_primary) VALUES($1,$2,$3,$4,$5)", product, id, base+name, sort, primary)
	}
	photo(nil, "shared.jpg", 1, 1)
	photo(own, "video.mp4?token=fixture", 0, 0)
	photo(own, "hidden.jpg", 1, 0)
	exec("INSERT INTO catalog_supplementary_media(product_id,object_key,reason) VALUES($1,$2,'test fixture')", product, base+"hidden.jpg")
	var want []string
	for i := 1; i <= 8; i++ {
		name := fmt.Sprintf("%d.jpg", i)
		primary := 0
		if i == 4 {
			primary = 1
		}
		photo(own, name, 2+i, primary)
		want = append(want, base+name)
	}
	check := func(id int64, expected []string) {
		t.Helper()
		got, err := editorFlowwowGallery(ctx, tx, product, id)
		if err != nil || !slices.Equal(got, expected) {
			t.Fatalf("gallery %d=%v want %v err %v", id, got, expected, err)
		}
	}
	check(own, append([]string{base + "shared.jpg"}, want[:5]...))
	check(other, []string{base + "shared.jpg"})
	exec("UPDATE product_media SET sort_order=100 WHERE product_id=$1 AND object_key=$2", product, want[6])
	check(own, append([]string{base + "shared.jpg"}, want[:5]...))
	exec("DELETE FROM product_media WHERE product_id=$1 AND object_key=$2", product, want[0])
	check(own, append([]string{base + "shared.jpg"}, want[1:6]...))
	exec("UPDATE product_variants SET archived_at=now() WHERE id=$1", other)
	check(other, nil)
}
