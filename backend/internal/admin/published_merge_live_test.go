package admin

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// This test runs against the migrated, isolated crm-live PostgreSQL service.
// It intentionally exercises the real FK/constraint triggers that unit tests
// cannot emulate. All fixture rows are removed even when an assertion fails.
func TestPublishedMergeOnLiveDatabase(t *testing.T) {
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
	unique := time.Now().UnixNano()
	targetSlug := fmt.Sprintf("merge-target-%d", unique)
	sourceSlug := fmt.Sprintf("merge-source-%d", unique)
	targetSaby := fmt.Sprintf("merge-target-saby-%d", unique)
	sourceSaby := fmt.Sprintf("merge-source-saby-%d", unique)
	targetSKU := fmt.Sprintf("%d1", unique)
	sourceSKU := fmt.Sprintf("%d2", unique)
	ownerEmail := fmt.Sprintf("merge-owner-%d@example.invalid", unique)
	orderNumber := fmt.Sprintf("MERGE-%d", unique)
	avitoID := fmt.Sprintf("merge-avito-%d", unique)
	var targetID, sourceID, targetCode, sourceCode, targetVariantID, sourceVariantID, ownerID, orderID, reviewID, orderItemID, categoryID int64
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM legacy_archive.product_creation_drafts WHERE id=$1`, fmt.Sprintf("merge-creation-%d", unique))
		_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE action='product.published.merge' AND entity_id=$1`, fmt.Sprint(targetID))
		_, _ = pool.Exec(ctx, `DELETE FROM product_reviews WHERE id=$1`, reviewID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, orderID)
		_, _ = pool.Exec(ctx, `DELETE FROM avito_listings WHERE item_id=$1`, avitoID)
		_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id IN ($1,$2)`, targetID, sourceID)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id=$1`, categoryID)
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id IN ($1,$2)`, targetSaby, sourceSaby)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, ownerID)
	}()
	if err := pool.QueryRow(ctx, `INSERT INTO categories(parent_id,name,slug,sort_order) SELECT id,'Merge test',$1,999 FROM categories WHERE slug='plants' RETURNING id`, fmt.Sprintf("merge-category-%d", unique)).Scan(&categoryID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at)
		VALUES($1,$2,'Merge test owner',CURRENT_TIMESTAMP) RETURNING id`, ownerEmail, fmt.Sprintf("+79%09d", unique%1000000000)).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES
		($1,$2,'Аглаонема тест D12'),($3,$4,'Аглаонема тест D17')`,
		targetSaby, fmt.Sprintf("X%d1", unique), sourceSaby, fmt.Sprintf("X%d2", unique)); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO products(saby_id,slug,name,latin_name,status,catalog_section,category_id,care_level)
		VALUES($1,$2,'Тестовая аглаонема Raven D12','Aglaonema commutatum Raven','published','plants',$3,'easy')
		RETURNING id,product_code`, targetSaby, targetSlug, categoryID).Scan(&targetID, &targetCode); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO products(saby_id,slug,name,latin_name,status,catalog_section,category_id,plant_kind,light_level,care_level,short_description)
		VALUES($1,$2,'Тестовая аглаонема Raven D17','Aglaonema commutatum Raven','published','plants',$3,'aglaonema','diffused','demanding','Проверенное описание')
		RETURNING id,product_code`, sourceSaby, sourceSlug, categoryID).Scan(&sourceID, &sourceCode); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO legacy_archive.product_creation_drafts(id,customer_id,product_id,data) VALUES($1,$2,$3,'{"name":"Original source creation"}')`, fmt.Sprintf("merge-creation-%d", unique), ownerID, sourceID); err != nil {
		t.Fatal(err)
	}

	for index, id := range []int64{targetID, sourceID} {
		if _, err := pool.Exec(ctx, `INSERT INTO catalog_product_creation_requests(actor_customer_id,creation_id,product_id) VALUES($1,$2,$3)`, ownerID, fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1), id); err != nil {
			t.Fatal(err)
		}
	}

	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,saby_id,sku,label,base_price_minor,is_active)
		VALUES($1,$2,$3,'D12',120000,1) RETURNING id`, targetID, targetSaby, targetSKU).Scan(&targetVariantID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,saby_id,sku,label,base_price_minor,is_active)
		VALUES($1,$2,$3,'D17',170000,1) RETURNING id`, sourceID, sourceSaby, sourceSKU).Scan(&sourceVariantID); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ product, variant int64 }{{targetID, targetVariantID}, {sourceID, sourceVariantID}} {
		if _, err := pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint,'saby',jsonb_build_object('mode','create')))))`, item.product, item.variant); err != nil {
			t.Fatal(err)
		}
	}
	// Older cards also retain size values at product scope. Distinct SKU sizes
	// must not masquerade as a conflict in shared botanical attributes.
	for _, size := range []struct {
		productID, variantID int64
		diameter             int
	}{
		{targetID, targetVariantID, 12}, {sourceID, sourceVariantID, 17},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO variant_attribute_values(variant_id,attribute_id,value)
			SELECT $1,id,to_jsonb($2::int) FROM attribute_definitions WHERE code='pot_diameter_cm'`,
			size.variantID, size.diameter); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO product_attribute_values(product_id,attribute_id,value)
			SELECT $1,id,to_jsonb($2::int) FROM attribute_definitions WHERE code='pot_diameter_cm'
			ON CONFLICT(product_id,attribute_id) DO UPDATE SET value=EXCLUDED.value`,
			size.productID, size.diameter); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []struct {
		productID  int64
		externalID string
	}{
		{targetID, targetSlug + "-offer"}, {sourceID, sourceSlug + "-offer"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO product_external_ids(product_id,provider,id_type,external_id,status,is_primary)
			VALUES($1,'ozon','offer_id',$2,'active',TRUE)`, item.productID, item.externalID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO product_media(product_id,object_key,alt_text) VALUES($1,$2,'Merge test')`, sourceID, "https://example.invalid/"+sourceSlug+".jpg"); err != nil {
		t.Fatal(err)
	}
	// A shared key exercises conflict handling; the source-only key must move.
	for _, entry := range []struct {
		productID int64
		key       string
	}{
		{targetID, "shared-leaflet"}, {sourceID, "shared-leaflet"}, {sourceID, "source-leaflet"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO catalog_supplementary_media(product_id,object_key,reason) VALUES($1,$2,'Merge test')`, entry.productID, entry.key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO collection_products(collection_id,product_id)
		SELECT id,$1 FROM collections WHERE slug='easy'`, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO avito_listings(item_id,title) VALUES($1,'Merge test')`, avitoID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO avito_listing_products(item_id,product_id) VALUES($1,$2)`, avitoID, sourceID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO orders(order_number,customer_id,customer_name,phone,email,delivery_method,delivery_fee,subtotal,total,status)
		VALUES($1,$2,'Merge test','+70000000000',$3,'pickup',0,1700,1700,'new') RETURNING id`, orderNumber, ownerID, ownerEmail).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,unit_price,quantity)
		VALUES($1,$2,$3,$4,'Тестовая аглаонема Raven D17','D17',1700,1) RETURNING id`, orderID, sourceID, sourceVariantID, sourceSKU).Scan(&orderItemID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO product_reviews(product_id,customer_id,order_id,rating,body,status)
		VALUES($1,$2,$3,5,'Хорошее тестовое растение','published') RETURNING id`, sourceID, ownerID, orderID).Scan(&reviewID); err != nil {
		t.Fatal(err)
	}
	repository := NewPostgresRepository(pool)
	request := PublishedMergeRequest{TargetProductID: targetID, SourceProductIDs: []int64{sourceID},
		ExpectedSKUs: []string{targetSKU, sourceSKU}, ReviewedIdentity: "Тестовая аглаонема Raven"}
	actor := Actor{Role: RoleOwner, CustomerID: ownerID}
	blockedPreview, err := repository.PreviewPublishedMerge(ctx, actor, request)
	if err != nil || blockedPreview.Ready || len(blockedPreview.Blockers) == 0 {
		t.Fatalf("conflicting PIM must block read-only preview: %+v, %v", blockedPreview, err)
	}
	if !strings.Contains(blockedPreview.Blockers[0], "care_level") ||
		!strings.Contains(blockedPreview.Blockers[0], fmt.Sprintf(`"productId": %d`, sourceID)) {
		t.Fatalf("preview must identify the conflicting attribute and product: %+v", blockedPreview.Blockers)
	}
	if err := repository.MergePublishedProducts(ctx, actor, request); err == nil {
		t.Fatal("conflicting PIM care_level was accepted")
	}
	var stillSource int64
	if err := pool.QueryRow(ctx, `SELECT product_id FROM product_variants WHERE id=$1`, sourceVariantID).Scan(&stillSource); err != nil || stillSource != sourceID {
		t.Fatalf("failed merge changed variant owner: %d, %v", stillSource, err)
	}
	if err := pool.QueryRow(ctx, `SELECT product_id FROM product_external_ids WHERE external_id=$1`, sourceSlug+"-offer").Scan(&stillSource); err != nil || stillSource != sourceID {
		t.Fatalf("failed merge changed external ID: %d, %v", stillSource, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE products SET care_level='easy' WHERE id=$1`, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO launch_hidden_extra_plant_products(product_id,excluded_sku,previous_status)
		VALUES($1,$2,'published')`, sourceID, sourceSKU); err != nil {
		t.Fatal(err)
	}
	if preview, err := repository.PreviewPublishedMerge(ctx, actor, request); err != nil || preview.Ready || len(preview.Blockers) == 0 {
		t.Fatalf("hidden-card audit must block merge: %+v, %v", preview, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM launch_hidden_extra_plant_products WHERE product_id=$1`, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO launch_hidden_extra_plant_variants(variant_id,product_id,excluded_sku)
		VALUES($1,$2,$3)`, sourceVariantID, sourceID, sourceSKU); err != nil {
		t.Fatal(err)
	}
	if preview, err := repository.PreviewPublishedMerge(ctx, actor, request); err != nil || preview.Ready || len(preview.Blockers) == 0 {
		t.Fatalf("hidden-variant audit must block merge: %+v, %v", preview, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM launch_hidden_extra_plant_variants WHERE variant_id=$1`, sourceVariantID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role,queued_at)
		VALUES($1,gen_random_uuid(),$2,'owner',NOW())`, sourceID, ownerID); err != nil {
		t.Fatal(err)
	}
	if preview, err := repository.PreviewPublishedMerge(ctx, actor, request); err != nil || preview.Ready ||
		len(preview.Blockers) != 1 || !strings.Contains(preview.Blockers[0], "завершения обмена") {
		t.Fatalf("active marketplace exchange must block merge: %+v, %v", preview, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET prepared=TRUE WHERE product_id=$1`, sourceID); err != nil {
		t.Fatal(err)
	}
	readyPreview, err := repository.PreviewPublishedMerge(ctx, actor, request)
	if err != nil || !readyPreview.Ready || len(readyPreview.Blockers) != 0 {
		t.Fatalf("distinct pot sizes with matching botanical data should pass read-only preview: %+v, %v", readyPreview, err)
	}
	if err := pool.QueryRow(ctx, `SELECT product_id FROM product_variants WHERE id=$1`, sourceVariantID).Scan(&stillSource); err != nil || stillSource != sourceID {
		t.Fatalf("preview changed variant owner: %d, %v", stillSource, err)
	}
	if err := repository.MergePublishedProducts(ctx, actor, request); err != nil {
		t.Fatalf("merge with live constraints: %v", err)
	}
	var variantCount, sourceCount, aliasCount, collectionCount, avitoCount, photoCount, externalCount, auditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM product_variants WHERE product_id=$1`, targetID).Scan(&variantCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM products WHERE id=$1`, sourceID).Scan(&sourceCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM product_url_aliases WHERE product_id=$1 AND alias IN ($2,$3)`, targetID, fmt.Sprint(sourceCode), sourceSlug).Scan(&aliasCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM collection_products WHERE product_id=$1`, targetID).Scan(&collectionCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM avito_listing_products WHERE item_id=$1 AND product_id=$2`, avitoID, targetID).Scan(&avitoCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM product_media WHERE product_id=$1 AND variant_id=$2`, targetID, sourceVariantID).Scan(&photoCount); err != nil {
		t.Fatal(err)
	}
	var supplementaryCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM catalog_supplementary_media WHERE product_id=$1`, targetID).Scan(&supplementaryCount); err != nil {
		t.Fatal(err)
	}
	if supplementaryCount != 2 {
		t.Fatalf("lost supplementary media classification: %d", supplementaryCount)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM product_external_ids WHERE product_id=$1 AND variant_id=$2 AND external_id=$3 AND status='active'`, targetID, sourceVariantID, sourceSlug+"-offer").Scan(&externalCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='product.published.merge' AND entity_id=$1`, fmt.Sprint(targetID)).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if variantCount != 2 || sourceCount != 0 || aliasCount != 2 || collectionCount != 1 || avitoCount != 1 || photoCount != 1 || externalCount != 1 || auditCount != 1 {
		t.Fatalf("lost merged data: variants=%d source=%d aliases=%d collection=%d avito=%d photo=%d external=%d audit=%d", variantCount, sourceCount, aliasCount, collectionCount, avitoCount, photoCount, externalCount, auditCount)
	}
	for _, size := range []struct {
		variantID int64
		diameter  int
	}{
		{targetVariantID, 12}, {sourceVariantID, 17},
	} {
		var owner int64
		var diameter int
		if err := pool.QueryRow(ctx, `SELECT variant.product_id, variant_numeric_attribute(variant.id,'pot_diameter_cm')::int
			FROM product_variants variant WHERE variant.id=$1`, size.variantID).Scan(&owner, &diameter); err != nil {
			t.Fatal(err)
		}
		if owner != targetID || diameter != size.diameter {
			t.Fatalf("variant size changed during merge: variant=%d owner=%d diameter=%d", size.variantID, owner, diameter)
		}
	}
	var name, plantKind, light, description string
	if err := pool.QueryRow(ctx, `SELECT name,plant_kind,light_level,short_description FROM products WHERE id=$1`, targetID).Scan(&name, &plantKind, &light, &description); err != nil {
		t.Fatal(err)
	}
	if name != "Тестовая аглаонема Raven" || plantKind != "aglaonema" || light != "diffused" || description != "Проверенное описание" {
		t.Fatalf("lost editorial content: name=%q kind=%q light=%q description=%q", name, plantKind, light, description)
	}
	var creationProduct int64
	var creationName string
	if err := pool.QueryRow(ctx, `SELECT product_id,data->>'name' FROM legacy_archive.product_creation_drafts WHERE id=$1`, fmt.Sprintf("merge-creation-%d", unique)).Scan(&creationProduct, &creationName); err != nil {
		t.Fatal(err)
	}
	if creationProduct != sourceID || creationName != "Original source creation" {
		t.Fatalf("archived creation history changed during merge: %d %q", creationProduct, creationName)
	}

	var planCount int
	if err := pool.QueryRow(ctx, `SELECT jsonb_array_length(config->'variants') FROM catalog_editor_plans WHERE product_id=$1`, targetID).Scan(&planCount); err != nil || planCount != 2 {
		t.Fatalf("editor plans not merged: %d %v", planCount, err)
	}
	var receiptCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM catalog_product_creation_requests WHERE actor_customer_id=$1 AND product_id=$2`, ownerID, targetID).Scan(&receiptCount); err != nil || receiptCount != 2 {
		t.Fatalf("creation receipts not merged: %d %v", receiptCount, err)
	}
	replayed, replayErr := repository.CreateProduct(ctx, actor, ProductCreate{CreationID: "00000000-0000-4000-8000-000000000002", Name: "Retry source creation"})
	if replayErr != nil || replayed.ID != targetID {
		t.Fatalf("published source retry lost canonical target: %+v %v", replayed, replayErr)
	}

	var orderProductID, reviewProductID, orderVariantID int64
	var orderSKU string
	if err := pool.QueryRow(ctx, `SELECT product_id,variant_id,sku FROM order_items WHERE id=$1`, orderItemID).Scan(&orderProductID, &orderVariantID, &orderSKU); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT product_id FROM product_reviews WHERE id=$1`, reviewID).Scan(&reviewProductID); err != nil {
		t.Fatal(err)
	}
	if orderProductID != targetID || orderVariantID != sourceVariantID || orderSKU != sourceSKU || reviewProductID != targetID {
		t.Fatalf("history changed: order=%d/%d/%s review=%d", orderProductID, orderVariantID, orderSKU, reviewProductID)
	}
	var preservedCode int64
	if err := pool.QueryRow(ctx, `SELECT product_code FROM products WHERE id=$1`, targetID).Scan(&preservedCode); err != nil {
		t.Fatal(err)
	}
	if preservedCode != targetCode {
		t.Fatalf("target public code changed: %d -> %d", targetCode, preservedCode)
	}
}

func TestManagerTransfersExistingSize(t *testing.T) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires migrated CRM database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tag := fmt.Sprint(time.Now().UnixNano())
	id := func(query string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	cat := id("SELECT id FROM categories WHERE slug='plants'")
	makeProduct := func(k string) int64 {
		return id("INSERT INTO products(name,latin_name,slug,status,catalog_section,category_id) VALUES('Самшит вечнозелёный','Buxus sempervirens',$1,'published','plants',$2) RETURNING id", "attach-"+tag+k, cat)
	}
	a, b := makeProduct("a"), makeProduct("b")
	defer func() {
		exec("DELETE FROM admin_audit_log WHERE action='product.published.merge' AND entity_id=$1", fmt.Sprint(a))
		exec("DELETE FROM products WHERE id=ANY($1)", []int64{a, b})
		exec("DELETE FROM saby_nomenclature WHERE saby_id LIKE $1", "attach-"+tag+"%")
	}()
	makeSize := func(product int64, label, k string) int64 {
		var saby any
		if k != "4" {
			saby = "attach-" + tag + k
			exec("INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Самшит')", saby, "X"+tag+k)
		}
		return id("INSERT INTO product_variants(product_id,saby_id,sku,label,base_price_minor,is_active) VALUES($1,$2,$3,$4,10000,1) RETURNING id", product, saby, tag+k, label)
	}
	makeSize(a, "D10", "1")
	kept := makeSize(b, "D15", "2")
	move := makeSize(b, "D20", "3")
	empty := makeSize(a, "Вариант 2", "4")
	exec("INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,status,is_primary) VALUES($1,$2,'ozon','offer_id',$3,'active',TRUE)", b, move, "attach-"+tag)
	exec("INSERT INTO product_media(product_id,variant_id,object_key) VALUES($1,$2,$3)", b, move, "attach-"+tag)
	exec(`INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint),jsonb_build_object('variantId',$3::bigint))))`, b, kept, move)
	staffID := id("INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Attach manager',NOW()) RETURNING id", "attach-"+tag+"@example.invalid", "+79"+tag[len(tag)-9:])
	defer func() {
		exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", staffID)
		exec("DELETE FROM customers WHERE id=$1", staffID)
	}()
	actor := Actor{Role: RoleManager, CustomerID: staffID}
	r := NewPostgresRepository(pool)
	req := PublishedMergeRequest{TargetProductID: a, SourceProductIDs: []int64{b}, ReviewedIdentity: "Самшит вечнозелёный", ExpectedSKUs: []string{tag + "1", tag + "2", tag + "3", tag + "4"}, SourceVariantID: move, ReplaceVariantID: empty}
	exec("INSERT INTO product_media(product_id,variant_id,object_key) VALUES($1,$2,$3)", a, empty, "placeholder-"+tag)
	if err = r.MergePublishedProducts(ctx, actor, req); err == nil {
		t.Fatal("removed placeholder with media")
	}
	exec("DELETE FROM product_media WHERE variant_id=$1", empty)
	preview, err := r.PreviewPublishedMerge(ctx, actor, req)
	if err != nil || !preview.Ready {
		t.Fatalf("preview %+v: %v", preview, err)
	}
	if err = r.MergePublishedProducts(ctx, actor, req); err != nil {
		t.Fatal(err)
	}
	if id("SELECT product_id FROM product_variants WHERE id=$1", kept) != b || id("SELECT product_id FROM product_variants WHERE id=$1", move) != a || id("SELECT count(*) FROM product_variants WHERE id=$1", empty) != 0 {
		t.Fatal("variant ownership")
	}
	for _, q := range []string{"SELECT product_id FROM product_media WHERE variant_id=$1", "SELECT product_id FROM product_external_ids WHERE variant_id=$1", "SELECT product_id FROM catalog_editor_plans WHERE config->'variants' @> jsonb_build_array(jsonb_build_object('variantId',$1::bigint))"} {
		if id(q, move) != a {
			t.Fatal(q)
		}
	}
	if id("SELECT count(*) FROM catalog_editor_sync_jobs WHERE product_id=ANY($1) AND site_saved_at IS NOT NULL AND queued_at IS NULL", []int64{a, b}) != 2 {
		t.Fatal("local revisions")
	}
	if err = r.MergePublishedProducts(ctx, actor, req); err == nil {
		t.Fatal("stale request accepted")
	}
	// Now attach the last visible size from the source with a historical sibling.
	archived := makeSize(b, "D11", "5")
	exec("UPDATE product_variants SET archived_at=NOW(),is_active=0,saby_id=NULL WHERE id=$1", archived)
	exec("UPDATE products SET latin_name='Buxus harlandii',name='Самшит Харланда',description='Исходное описание' WHERE id=$1", b)
	exec("UPDATE products SET description='Основное описание' WHERE id=$1", a)
	req.SourceVariantID, req.ReplaceVariantID = kept, 0
	req.ExpectedSKUs = []string{tag + "1", tag + "2", tag + "3"}
	revision := func(product int64) string {
		var rev string
		if e := pool.QueryRow(ctx, "SELECT save_id::text FROM ("+latestEditorSiteSave+") saved", product).Scan(&rev); e != nil {
			t.Fatal(e)
		}
		return rev
	}
	req.TargetRevision, req.SourceRevision = revision(a), revision(b)
	req.TargetRevision = "stale-catalog-list"
	preview, err = r.PreviewPublishedMerge(ctx, actor, req)
	if preview.TargetRevision == req.TargetRevision || preview.TargetRevision == "" {
		t.Fatal("preview failed to refresh stale revision")
	}
	req.TargetRevision = preview.TargetRevision
	if err != nil || preview.IdentityWarning == "" || !preview.Ready {
		t.Fatalf("missing warning: %+v %v", preview, err)
	}
	if err = r.MergePublishedProducts(ctx, actor, req); err == nil {
		t.Fatal("merged without confirmation")
	}
	req.IdentityConfirmation = preview.IdentityWarning
	preview, err = r.PreviewPublishedMerge(ctx, actor, req)
	if err != nil || !preview.Ready {
		t.Fatalf("last active size preview %+v: %v", preview, err)
	}
	if err = r.MergePublishedProducts(ctx, actor, req); err != nil {
		t.Fatal(err)
	}
	if id("SELECT count(*) FROM products WHERE id=$1", b) != 0 || id("SELECT product_id FROM product_variants WHERE id=$1 AND archived_at IS NOT NULL", archived) != a || id("SELECT product_id FROM product_variants WHERE id=$1 AND archived_at IS NULL", kept) != a || id("SELECT product_id FROM product_url_aliases WHERE alias=$1", "attach-"+tag+"b") != a {
		t.Fatal("last size, archive or redirect lost")
	}

}
