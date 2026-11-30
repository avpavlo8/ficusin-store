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

func TestLinkVariantToSabyOnLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	unique := time.Now().UnixNano()
	sabyID := fmt.Sprintf("manual-link-%d", unique)
	secondSabyID := fmt.Sprintf("manual-link-second-%d", unique)
	replacementSabyID := fmt.Sprintf("manual-link-replacement-%d", unique)
	editorSabyID := fmt.Sprintf("manual-link-editor-%d", unique)
	code := fmt.Sprintf("X%d", unique)
	var productID, variantID, secondVariantID, ownerID int64
	defer func() {
		if variantID != 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE action='variant.saby.link' AND entity_id=$1`, fmt.Sprint(variantID))
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE action='variant.saby.relink' AND entity_id=$1`, fmt.Sprint(variantID))
		}
		if secondVariantID != 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE action IN ('variant.saby.link','variant.saby.relink') AND entity_id=$1`, fmt.Sprint(secondVariantID))
		}
		if productID != 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE action='catalog.editor.plan.save' AND entity_id=$1`, fmt.Sprint(productID))
			_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, sabyID)
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, secondSabyID)
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id IN($1,$2)`, replacementSabyID, editorSabyID)
		if ownerID != 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, ownerID)
		}
	}()
	if err = pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Saby link owner',CURRENT_TIMESTAMP) RETURNING id`, fmt.Sprintf("saby-link-%d@example.invalid", unique), fmt.Sprintf("+79%09d", unique%1000000000)).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Тестовый фикус')`, sabyID, code); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Тестовый фикус большой')`, secondSabyID, code+"-2"); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,saby_fields) VALUES('Тестовый фикус',$1,'draft',ARRAY['description']::TEXT[]) RETURNING id`, fmt.Sprintf("manual-link-%d", unique)).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'12 см',100000,1) RETURNING id`, productID, fmt.Sprintf("9%017d", unique%100000000000000000)).Scan(&variantID); err != nil {
		t.Fatal(err)
	}
	// A historical local count must not turn payable when an identity is attached.
	_, err = pool.Exec(ctx, `INSERT INTO inventory(warehouse_id,variant_id,available_qty,reserved_qty,synced_at)
		SELECT id,$1,7,0,CURRENT_TIMESTAMP FROM warehouses WHERE saby_id='saby-ryazan-main' LIMIT 1`, variantID)
	if err != nil {
		t.Fatal(err)
	}
	repository := NewPostgresRepository(pool)
	items, err := repository.SearchSabyLinkCandidates(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range items {
		if item.ID == sabyID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Saby candidate %q absent", sabyID)
	}
	if err = repository.LinkVariantToSaby(ctx, Actor{}, variantID, sabyID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("link without staff role: %v", err)
	}
	if err = repository.LinkVariantToSaby(ctx, Actor{Role: RoleAdministrator, CustomerID: ownerID}, variantID, sabyID); err != nil {
		t.Fatal(err)
	}
	var variantSabyID, productSabyID string
	var qty int
	var fresh bool
	if err = pool.QueryRow(ctx, `SELECT v.saby_id,p.saby_id,COALESCE((SELECT available_qty FROM inventory WHERE variant_id=v.id LIMIT 1),0),
		EXISTS(SELECT 1 FROM inventory WHERE variant_id=v.id AND synced_at>now()-interval '2 hours')
		FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.id=$1`, variantID).Scan(&variantSabyID, &productSabyID, &qty, &fresh); err != nil {
		t.Fatal(err)
	}
	if variantSabyID != sabyID || productSabyID != sabyID || qty != 0 || fresh {
		t.Fatalf("link=%s/%s qty=%d fresh=%v", variantSabyID, productSabyID, qty, fresh)
	}
	var fields []string
	var auditSKU, auditSabyID string
	if err = pool.QueryRow(ctx, `SELECT saby_fields FROM products WHERE id=$1`, productID).Scan(&fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 || fields[0] != "description" || fields[1] != "stock" {
		t.Fatalf("saby_fields=%v", fields)
	}
	if err = pool.QueryRow(ctx, `SELECT after_data->>'sku',after_data->>'sabyId' FROM admin_audit_log WHERE action='variant.saby.link' AND entity_id=$1 ORDER BY id DESC LIMIT 1`, fmt.Sprint(variantID)).Scan(&auditSKU, &auditSabyID); err != nil {
		t.Fatal(err)
	}
	if auditSKU == "" || auditSabyID != sabyID {
		t.Fatalf("audit sku=%q saby=%q", auditSKU, auditSabyID)
	}
	items, err = repository.SearchSabyLinkCandidates(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	linkedFound := false
	for _, item := range items {
		if item.ID == sabyID {
			linkedFound = item.LinkedVariantID != nil && *item.LinkedVariantID == variantID && item.LinkedProductID != nil && *item.LinkedProductID == productID
			break
		}
	}
	if !linkedFound {
		t.Fatalf("linked candidate=%+v", items)
	}
	if err = repository.LinkVariantToSaby(ctx, Actor{Role: RoleOwner}, variantID, sabyID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("relink must fail: %v", err)
	}
	if err = pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'18 см',150000,1) RETURNING id`, productID, fmt.Sprintf("8%017d", unique%100000000000000000)).Scan(&secondVariantID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE products SET saby_fields=ARRAY['description']::TEXT[] WHERE id=$1`, productID); err != nil {
		t.Fatal(err)
	}
	if err = repository.LinkVariantToSaby(ctx, Actor{Role: RoleManager, CustomerID: ownerID}, secondVariantID, secondSabyID); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT saby_id,saby_fields FROM products WHERE id=$1`, productID).Scan(&productSabyID, &fields); err != nil {
		t.Fatal(err)
	}
	if productSabyID != sabyID || len(fields) != 2 || fields[0] != "description" || fields[1] != "stock" {
		t.Fatalf("second link product saby=%q fields=%v", productSabyID, fields)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Тестовый фикус замена')`, replacementSabyID, code+"-replacement"); err != nil {
		t.Fatal(err)
	}
	owner := Actor{Role: RoleManager, CustomerID: ownerID}
	if err = repository.RebindVariantToSaby(ctx, owner, variantID, sabyID, replacementSabyID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("current Saby record must block rebind: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE saby_nomenclature SET missing_since=CURRENT_TIMESTAMP WHERE saby_id=$1`, sabyID); err != nil {
		t.Fatal(err)
	}
	if err = repository.RebindVariantToSaby(ctx, Actor{}, variantID, sabyID, replacementSabyID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("rebind without staff role: %v", err)
	}
	if err = repository.RebindVariantToSaby(ctx, Actor{Role: RoleAdministrator, CustomerID: ownerID}, variantID, sabyID, replacementSabyID); err != nil {
		t.Fatal(err)
	}
	var oldStatus, newStatus, activeCode string
	if err = pool.QueryRow(ctx, `SELECT v.saby_id,p.saby_id,
		(SELECT status FROM product_external_ids WHERE provider='saby' AND id_type='id' AND external_id=$2),
		(SELECT status FROM product_external_ids WHERE provider='saby' AND id_type='id' AND external_id=$3),
		(SELECT external_id FROM product_external_ids WHERE variant_id=$1 AND provider='saby' AND id_type='code' AND status='active')
		FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.id=$1`, variantID, sabyID, replacementSabyID).Scan(&variantSabyID, &productSabyID, &oldStatus, &newStatus, &activeCode); err != nil {
		t.Fatal(err)
	}
	if variantSabyID != replacementSabyID || productSabyID != replacementSabyID || oldStatus != "legacy" || newStatus != "active" || activeCode != code+"-replacement" {
		t.Fatalf("rebind=%q/%q old=%q new=%q code=%q", variantSabyID, productSabyID, oldStatus, newStatus, activeCode)
	}
	if err = repository.RebindVariantToSaby(ctx, owner, variantID, sabyID, replacementSabyID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("stale expected identity must block rebind: %v", err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,code,name) VALUES($1,$2,'Новая связь из редактора')`, editorSabyID, code+"-editor"); err != nil {
		t.Fatal(err)
	}
	editor := repository.WithEditorPublicationMode("mock")
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: secondVariantID, Saby: EditorSaby{Mode: "link", ExistingCode: code + "-editor"}}}}
	if _, err = editor.SaveEditorPlan(ctx, owner, productID, plan, true); err != nil {
		t.Fatal(err)
	}
	var queuedIdentity string
	if err = pool.QueryRow(ctx, `SELECT v.saby_id, p.payload->>'existingId'
		FROM product_variants v JOIN catalog_editor_publications p ON p.variant_id=v.id AND p.channel='saby'
		WHERE v.id=$1`, secondVariantID).Scan(&variantSabyID, &queuedIdentity); err != nil {
		t.Fatal(err)
	}
	if variantSabyID != editorSabyID || queuedIdentity != editorSabyID {
		t.Fatalf("editor rebind=%q, queued=%q", variantSabyID, queuedIdentity)
	}

}
