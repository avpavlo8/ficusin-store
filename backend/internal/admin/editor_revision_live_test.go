package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorRevisionConcurrentSave(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo := NewPostgresRepository(pool)
	tag := fmt.Sprint(time.Now().UnixNano())
	actor := Actor{Role: RoleManager}
	if err = pool.QueryRow(ctx, "INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Editor test',now()) RETURNING id", "draft-"+tag).Scan(&actor.CustomerID); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM customers WHERE id=$1", actor.CustomerID)
	p, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Draft " + tag, CatalogSection: "plants", PriceMinor: 10000})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM products WHERE id=$1", p.ID)
	defer pool.Exec(ctx, "DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID)
	// A cost recalculation leaves the open edit valid.
	if _, err = pool.Exec(ctx, "UPDATE product_variants SET updated_at=now(),current_unit_cost_rub=1 WHERE product_id=$1", p.ID); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO inventory(warehouse_id,variant_id,available_qty) SELECT (SELECT min(id) FROM warehouses),id,7 FROM product_variants WHERE product_id=$1 ON CONFLICT(warehouse_id,variant_id) DO UPDATE SET available_qty=7`,
		`INSERT INTO catalog_editor_publications(variant_id,channel,fingerprint,payload) SELECT id,'ozon','draft-test','{}' FROM product_variants WHERE product_id=$1`,
		`UPDATE catalog_editor_publications SET message='Sync complete' WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=$1)`,
	} {
		if _, err = pool.Exec(ctx, query, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_publications WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=$1)", p.ID)
	start := make(chan struct{})
	type result struct {
		err         error
		revision    int64
		description string
	}
	results := make(chan result, 2)
	for _, value := range []string{"small", "large"} {
		go func(description string) {
			<-start
			a := actor
			a.EditorRevision = &EditorRevision{Expected: p.EditorRevision}
			_, err := repo.UpdateProduct(ctx, a, p.ID, ProductUpdate{Description: &description})
			results <- result{err, a.EditorRevision.Next, description}
		}(value)
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, ErrEditorConflict) {
		t.Fatalf("concurrent saves: %v / %v", first.err, second.err)
	}
	current, err := repo.productByID(ctx, p.ID)
	if err != nil || current.Description != first.description || current.EditorRevision != first.revision || current.EditorRevision == p.EditorRevision {
		t.Fatalf("unexpected saved revision %d or description %q: %v", current.EditorRevision, current.Description, err)
	}
}
