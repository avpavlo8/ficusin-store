package admin

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
)

func TestVariantBundleRepricesOnComponentChange(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires PostgreSQL")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var product int64
	if err = tx.QueryRow(ctx, `INSERT INTO products(name,slug) VALUES('Проверка комплекта','bundle-test') RETURNING id`).Scan(&product); err != nil {
		t.Fatal(err)
	}
	variant := func(price int) (int64, string) {
		var id int64
		var sku string
		if err := tx.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor) VALUES($1,'D10',$2) RETURNING id,sku`, product, price).Scan(&id, &sku); err != nil {
			t.Fatal(err)
		}
		return id, sku
	}
	a, skuA := variant(100000)
	other, skuB := variant(120000)
	id, _ := variant(500)
	b := VariantBundle{Discount: 10, Parts: []BundlePart{{skuA, 1}, {skuB, 1}}}
	if err = saveVariantBundle(ctx, tx, product, id, &b); err != nil {
		t.Fatal(err)
	}
	price := func(want int) {
		var got int
		if err := tx.QueryRow(ctx, `SELECT base_price_minor FROM product_variants WHERE id=$1`, id).Scan(&got); err != nil || got != want {
			t.Fatalf("price=%d want=%d err=%v", got, want, err)
		}
	}
	price(198000)
	if _, err := snapshotSabyBundle(ctx, tx, id, "mock"); err == nil {
		t.Fatal("unlinked components accepted")
	}
	if _, err := tx.Exec(ctx, "UPDATE product_variants SET saby_id=id::text WHERE id IN ($1,$2)", a, other); err != nil {
		t.Fatal(err)
	}
	parts, err := snapshotSabyBundle(ctx, tx, id, "mock")
	if err != nil || len(parts) != 2 || parts[0].NomenclatureID != a || parts[1].NomenclatureID != other || parts[0].Quantity != 1 || parts[1].Quantity != 1 {
		t.Fatalf("invalid bundle snapshot: %v %v", parts, err)
	}
	if _, err = tx.Exec(ctx, `UPDATE product_variants SET base_price_minor=110000 WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	price(207000)
	if _, err = tx.Exec(ctx, `UPDATE product_variants SET base_price_minor=99 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	price(207000)
	b.Parts[0].Quantity = 2
	if err = saveVariantBundle(ctx, tx, product, id, &b); err != nil {
		t.Fatal(err)
	}
	price(306000)
	b.Parts[0].Quantity = 1
	if err = saveVariantBundle(ctx, tx, product, id, &b); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ component, expected int }{{112400, 209200}, {112360, 209100}, {112500, 209300}} {
		if _, err = tx.Exec(ctx, "UPDATE product_variants SET base_price_minor=$2 WHERE id=$1", a, tc.component); err != nil {
			t.Fatal(err)
		}
		price(tc.expected)
	}
}
