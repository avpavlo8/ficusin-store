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

// Uses the same isolated CRM fixture database as the checkout and receipt scenarios.
func TestInvoiceCardOnLiveDatabase(t *testing.T) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CRM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var staff, supplier, order int64
	tag := time.Now().UnixNano()
	number := fmt.Sprint(tag)
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("live")
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Invoice card test',now()) RETURNING id`, number+"@example.invalid", fmt.Sprintf("+79%09d", tag%1e9)).Scan(&staff))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_suppliers(name,kind,default_currency) VALUES($1,'international','EUR') RETURNING id`, number).Scan(&supplier))
	must(pool.QueryRow(ctx, `INSERT INTO procurement_orders(supplier_id,source_kind,currency,status,created_by) VALUES($1,'invoice','EUR','review',$2) RETURNING id`, supplier, staff).Scan(&order))
	products := []int64{}
	remote := number + "1"
	defer func() {
		clean := func(query string, values ...any) {
			t.Helper()
			if _, err := pool.Exec(ctx, query, values...); err != nil {
				t.Error(err)
			}
		}
		clean("DELETE FROM procurement_orders WHERE id=$1", order)
		clean("DELETE FROM procurement_suppliers WHERE id=$1", supplier)
		clean("DELETE FROM catalog_editor_publications WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=ANY($1::bigint[]))", products)
		clean("DELETE FROM products WHERE id=ANY($1::bigint[])", products)
		clean("DELETE FROM saby_nomenclature WHERE saby_id IN ($1,$2)", number, remote)
		clean("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", staff)
		clean("DELETE FROM customers WHERE id=$1", staff)
	}()
	var line int64
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,invoice_raw_name,invoiced_qty,unit_price,reconciliation_status,match_status) VALUES($1,'Ликуала','Licuala',6,5.73,'added','unmatched') RETURNING id`, order).Scan(&line))
	newID := func() string {
		return fmt.Sprintf("00000000-0000-4000-8000-%012x", time.Now().UnixNano()%0x1000000000000)
	}
	input := ProductCreate{CreationID: newID(), Name: "Ликуала " + number, PriceMinor: 57300, VariantAttributes: map[string]any{"pot_diameter_cm": 12, "height_cm": 40}, Invoice: &InvoiceCardSource{LineID: line, Category: EditorCategory{ID: "1041"}, Folder: EditorCategory{ID: "3333"}}}
	actor := Actor{CustomerID: staff, Role: RoleAdministrator}
	_, err = repo.CreateProduct(ctx, Actor{CustomerID: staff, Role: RoleManager}, input)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only buyer could create: %v", err)
	}
	product, err := repo.CreateProduct(ctx, actor, input)
	must(err)
	products = append(products, product.ID)
	replay, err := repo.CreateProduct(ctx, actor, input)
	must(err)
	if replay.ID != product.ID {
		t.Fatal("request replay created another product")
	}
	input.CreationID = newID()
	_, err = repo.CreateProduct(ctx, actor, input)
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("duplicate attempt: %v", err)
	}
	var count int
	must(pool.QueryRow(ctx, `SELECT count(*) FROM products WHERE name=$1`, input.Name).Scan(&count))
	if count != 1 {
		t.Fatalf("duplicate left %d products", count)
	}
	var variant int64
	must(pool.QueryRow(ctx, `SELECT v.id FROM product_variants v JOIN procurement_order_lines l ON l.canonical_variant_id=v.id
		JOIN procurement_supplier_aliases a ON a.id=l.supplier_alias_id AND a.canonical_variant_id=v.id
		JOIN catalog_editor_publications pub ON pub.variant_id=v.id AND pub.channel='saby'
		WHERE l.id=$1 AND a.raw_name='Licuala' AND l.comparison_accepted AND l.saby_id IS NULL
		AND v.base_price_minor=57300 AND pub.payload->>'action'='create' AND jsonb_array_length(pub.payload->'images')=0`, line).Scan(&variant))
	// A partial invoice keeps its own diameter and borrows just the height from the linked site SKU.
	_, err = pool.Exec(ctx, `UPDATE procurement_supplier_aliases SET pot_diameter_cm=10.5,height_cm=NULL WHERE id=(SELECT supplier_alias_id FROM procurement_order_lines WHERE id=$1)`, line)
	must(err)
	var deliveryPot, deliveryHeight float64
	var invoiceHeight *float64
	must(pool.QueryRow(ctx, `SELECT d.pot_diameter_cm::float8,d.height_cm::float8,i.height_cm::float8 FROM procurement_delivery_dimensions d JOIN procurement_invoice_dimensions i USING(line_id) WHERE d.line_id=$1`, line).Scan(&deliveryPot, &deliveryHeight, &invoiceHeight))
	if deliveryPot != 10.5 || deliveryHeight != 40 || invoiceHeight != nil {
		t.Fatalf("incorrect source for freight: pot=%v height=%v invoiceHeight=%v", deliveryPot, deliveryHeight, invoiceHeight)
	}
	// Simulate the confirmed stock identity arriving after submission.
	_, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Invoice card')`, number, "X"+number)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE product_variants SET saby_id=$2 WHERE id=$1`, variant, number)
	must(err)
	var connected bool
	must(pool.QueryRow(ctx, `SELECT l.saby_id=$2 AND a.matched_saby_id=$2 FROM procurement_order_lines l JOIN procurement_supplier_aliases a ON a.id=l.supplier_alias_id WHERE l.id=$1`, line, number).Scan(&connected))
	if !connected {
		t.Fatal("confirmed accounting identity did not reach receipt line and supplier alias")
	}
	// An unrelated free accounting card already known by the invoice is verified, never recreated.
	_, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Existing accounting plant')`, remote, "X"+remote)
	must(err)
	must(pool.QueryRow(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,raw_name,saby_id,invoiced_qty,unit_price,reconciliation_status,match_status) VALUES($1,'Existing plant',$2,2,4.50,'added','confirmed') RETURNING id`, order, remote).Scan(&line))
	input.Invoice = &InvoiceCardSource{LineID: line}
	input.Name = "Existing plant " + number
	input.CreationID = newID()
	p, err := repo.CreateProduct(ctx, actor, input)
	must(err)
	products = append(products, p.ID)
	var action string
	must(pool.QueryRow(ctx, `SELECT pub.payload->>'action' FROM catalog_editor_publications pub JOIN product_variants v ON v.id=pub.variant_id WHERE v.product_id=$1 AND pub.channel='saby'`, p.ID).Scan(&action))
	if action != "link" {
		t.Fatalf("expected read-only Saby verification, got %s", action)
	}
}
