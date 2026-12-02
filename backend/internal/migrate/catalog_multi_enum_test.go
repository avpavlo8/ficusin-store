package migrate

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCatalogMultiEnumValuesLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
CREATE SCHEMA catalog_multi_enum_regression;
SET LOCAL search_path=catalog_multi_enum_regression;
CREATE TABLE products(id bigint PRIMARY KEY,light_level text,watering text,care_level text,pet_safety text,placement text,growth_habit text);
CREATE TABLE attribute_definitions(id bigint PRIMARY KEY,code text,data_type text,is_active boolean);
CREATE TABLE attribute_options(attribute_id bigint,code text,is_active boolean);
CREATE TABLE product_attribute_values(product_id bigint,attribute_id bigint,value jsonb,source text,updated_at timestamptz,PRIMARY KEY(product_id,attribute_id));
CREATE TABLE variant_attribute_values(variant_id bigint,attribute_id bigint,value jsonb);
INSERT INTO attribute_definitions VALUES (1,'light_level','multi_enum',true),(2,'growth_habit','multi_enum',true),(3,'watering','enum',true);
INSERT INTO attribute_options VALUES (1,'diffused',true),(1,'low_light',true),(2,'bushy',true),(2,'retired',false),(3,'rare',true);
INSERT INTO products(id,light_level,growth_habit) VALUES (1,'diffused','bushy');
INSERT INTO product_attribute_values(product_id,attribute_id,value,source) VALUES
 (1,1,'"diffused"','import'),(1,2,'"bushy"','local'),(2,2,'"retired"','local');
INSERT INTO variant_attribute_values VALUES (1,1,'"diffused"'),(2,2,'"unknown"');
`)
	raw, err := os.ReadFile("../../../timeweb/migrations/20261201_normalize_catalog_multi_enum_values.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(raw))
	exec(`CREATE TRIGGER products_sync_attributes AFTER INSERT OR UPDATE OF light_level,watering,care_level,pet_safety,placement,growth_habit
 ON products FOR EACH ROW EXECUTE FUNCTION sync_product_catalog_attributes()`)
	check := func(query, want string) {
		t.Helper()
		var got string
		if err := tx.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatalf("got %s, want %s: %v", got, want, err)
		}
	}
	check(`SELECT jsonb_agg(value ORDER BY attribute_id)::text FROM product_attribute_values WHERE product_id=1`, `[["diffused"], ["bushy"]]`)
	check(`SELECT source FROM product_attribute_values WHERE product_id=1 AND attribute_id=1`, "import")
	check(`SELECT value::text FROM product_attribute_values WHERE product_id=2 AND attribute_id=2`, `"retired"`)
	check(`SELECT jsonb_agg(value ORDER BY variant_id)::text FROM variant_attribute_values`, `[["diffused"], "unknown"]`)

	exec(`UPDATE product_attribute_values SET value='["diffused","low_light"]' WHERE product_id=1 AND attribute_id=1;
 UPDATE products SET light_level='diffused',watering='rare' WHERE id=1;
 INSERT INTO products(id,light_level) VALUES (3,'diffused');`)
	check(`SELECT value::text FROM product_attribute_values WHERE product_id=1 AND attribute_id=1`, `["diffused", "low_light"]`)
	check(`SELECT value::text FROM product_attribute_values WHERE product_id=1 AND attribute_id=3`, `"rare"`)
	check(`SELECT value::text FROM product_attribute_values WHERE product_id=3 AND attribute_id=1`, `["diffused"]`)
	exec(`UPDATE products SET light_level='low_light' WHERE id=3`)
	check(`SELECT value::text FROM product_attribute_values WHERE product_id=3 AND attribute_id=1`, `["low_light"]`)
}
