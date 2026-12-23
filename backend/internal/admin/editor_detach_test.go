package admin

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorDetachVariant(t *testing.T) {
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
	var cust, src, v, other, dst, collection, order int64
	exec := func(q string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, q, args...); must(err) }
	must(pool.QueryRow(ctx, "INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'test',NOW()) RETURNING id", tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&cust))
	must(pool.QueryRow(ctx, "INSERT INTO products(name,slug,status,description,saby_id) VALUES('Самшит',$1,'published','Уход',$1) RETURNING id", tag).Scan(&src))
	must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,saby_id,base_price_minor,content_overrides,generated_barcode) VALUES($1,'D13',$2,28000,'{\"name\":\"Самшит D13\",\"description\":\"Описание D13\"}',catalog_editor_barcode()) RETURNING id", src, tag).Scan(&v))
	must(pool.QueryRow(ctx, "INSERT INTO product_variants(product_id,label,base_price_minor) VALUES($1,'D17',32000) RETURNING id", src).Scan(&other))
	defer func() {
		for _, table := range []string{"catalog_editor_publications", "catalog_editor_remote_links", "inventory", "product_external_ids", "order_items"} {
			exec("DELETE FROM "+table+" WHERE variant_id=$1", v)
		}
		exec("DELETE FROM orders WHERE id=$1", order)
		exec("DELETE FROM collections WHERE id=$1", collection)
		exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", cust)
		exec("DELETE FROM products WHERE id=ANY($1)", []int64{src, dst})
		exec("DELETE FROM customers WHERE id=$1", cust)
	}()
	must(pool.QueryRow(ctx, "INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,delivery_fee,subtotal,total) VALUES($1,'test','+70000000000','test@example.invalid','pickup',0,280,280) RETURNING id", tag).Scan(&order))
	exec("INSERT INTO order_items(order_id,product_id,variant_id,product_name,quantity,unit_price,sku) VALUES($1,$2,$3,'Самшит',1,280,(SELECT sku FROM product_variants WHERE id=$3))", order, src, v)
	must(pool.QueryRow(ctx, "INSERT INTO collections(slug,title) VALUES($1,'test') RETURNING id", tag).Scan(&collection))
	exec("INSERT INTO collection_products(product_id,collection_id) VALUES($1,$2)", src, collection)
	exec("INSERT INTO product_media(product_id,variant_id,object_key) VALUES($1,NULL,'shared'),($1,$2,'own'),($1,$3,'other')", src, v, other)
	exec("INSERT INTO inventory(warehouse_id,variant_id,available_qty) SELECT id,$1,6 FROM warehouses ORDER BY id LIMIT 1", v)
	exec("INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,source) VALUES($1,$2,'ozon','offer_id',$3,'test')", src, v, tag)
	exec("INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint),jsonb_build_object('variantId',$3::bigint))))", src, v, other)
	for _, ch := range []string{"ozon", "wb", "saby", "flowwow"} {
		exec("INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,saby_match_state) VALUES($1,$2,'live',$3,$3,'submitted')", v, ch, tag)
		exec("INSERT INTO catalog_editor_publications(variant_id,channel,status,execution_mode,fingerprint,payload) VALUES ($1,$2,'synced','live','old',jsonb_build_object('productId',$3::bigint,'variantId',$1::bigint,'action','update'))", v, ch, src)
	}
	repo := NewPostgresRepository(pool)
	actor := Actor{CustomerID: cust, Role: RoleOwner}
	cmd := DetachVariantRequest{ProductID: src, VariantID: v}
	var sku, barcode string
	must(pool.QueryRow(ctx, "SELECT p.editor_revision,v.sku,v.generated_barcode FROM products p JOIN product_variants v ON v.product_id=p.id WHERE v.id=$1", v).Scan(&cmd.Revision, &sku, &barcode))
	if _, err = repo.DetachVariant(ctx, Actor{}, cmd); err != ErrForbidden {
		t.Fatal(err)
	}
	exec("UPDATE catalog_editor_publications SET status='processing' WHERE variant_id=$1", v)
	if _, err = repo.DetachVariant(ctx, actor, cmd); err == nil {
		t.Fatal("moved busy variant")
	}
	exec("UPDATE catalog_editor_publications SET status='synced' WHERE variant_id=$1", v)
	dst, err = repo.DetachVariant(ctx, actor, cmd)
	must(err)
	if _, err = repo.DetachVariant(ctx, actor, cmd); err == nil {
		t.Fatal("duplicate detach")
	}
	check := func(sql string, args ...any) {
		t.Helper()
		var ok bool
		must(pool.QueryRow(ctx, sql, args...).Scan(&ok))
		if !ok {
			t.Fatal(sql)
		}
	}
	check(`SELECT p.status='published' AND p.name='Самшит D13' AND p.saby_id=v.saby_id AND p.saby_id=$3 AND v.sku=$4 AND v.generated_barcode=$5 AND v.base_price_minor=28000 AND v.content_overrides->>'description'='Описание D13' FROM products p JOIN product_variants v ON v.product_id=p.id WHERE p.id=$1 AND v.id=$2`, dst, v, tag, sku, barcode)
	check("SELECT saby_id IS NULL AND (SELECT count(*) FROM product_variants WHERE product_id=$1)=1 FROM products WHERE id=$1", src)
	check("SELECT count(*)=4 FROM catalog_editor_remote_links WHERE variant_id=$1 AND remote_id=$2 AND saby_match_state='submitted'", v, tag)
	check("SELECT count(*)=4 FROM catalog_editor_publications WHERE variant_id=$1 AND status='synced' AND payload->>'productId'=$2::bigint::text", v, dst)
	check("SELECT count(*)=1 FROM product_external_ids WHERE variant_id=$1 AND product_id=$2", v, dst)
	check("SELECT count(*)=1 FROM order_items WHERE variant_id=$1 AND product_id=$2 AND product_name='Самшит'", v, dst)
	check("SELECT count(*)=1 FROM inventory WHERE variant_id=$1 AND available_qty=6", v)
	check("SELECT count(*)=2 FROM collection_products WHERE collection_id=$1", collection)
	for _, x := range []struct {
		id, variant int64
		photo       string
	}{{src, other, "other"}, {dst, v, "own"}} {
		check("SELECT count(*)=2 AND bool_and(object_key IN ('shared',$2)) FROM product_media WHERE product_id=$1", x.id, x.photo)
		check("SELECT jsonb_array_length(config->'variants')=1 AND config#>>'{variants,0,variantId}'=$2::bigint::text FROM catalog_editor_plans WHERE product_id=$1", x.id, x.variant)
	}
	cmd.ProductID = dst
	must(pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", dst).Scan(&cmd.Revision))
	if _, err = repo.DetachVariant(ctx, actor, cmd); err == nil {
		t.Fatal("detached only variant")
	}
}
