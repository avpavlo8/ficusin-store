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

// The team can still read the intake document after checkout; the occupied
// specimen must disappear from the worklist and from every manual resale path.
func TestDiscountReturnOrderInJournalOnLiveDatabase(t *testing.T) {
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
	repo := NewPostgresRepository(pool)
	tag := fmt.Sprintf("discount-journal-%d", time.Now().UnixNano())
	var document string
	var orderID, variantID, productID int64
	owner := Actor{Role: RoleOwner}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Тест',NOW()) RETURNING id`, tag).Scan(&owner.CustomerID))
	defer pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, owner.CustomerID)
	must(pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES($1,$1,'draft','plants') RETURNING id`, tag).Scan(&productID))
	defer pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
	must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor) VALUES($1,'D12',10000) RETURNING id`, productID).Scan(&variantID))
	must(pool.QueryRow(ctx, `SELECT gen_random_uuid()::TEXT`).Scan(&document))
	data := ReturnIntakeData{Channel: "wb", Rows: []ReturnIntakeRow{
		{Key: "test", VariantID: variantID, Name: tag, Quantity: 1, Condition: "restoring", DiscountPercent: 20},
		{Key: "other", VariantID: variantID, Name: tag, Quantity: 1, Condition: "dead"},
	}}
	draft, err := repo.SaveReturnIntakeDraft(ctx, owner, document, ReturnIntakeSave{Data: data})
	must(err)
	defer pool.Exec(ctx, `DELETE FROM return_intakes WHERE id=$1`, document)
	doc, err := repo.AcceptReturnIntake(ctx, owner, document, draft.Revision, false)
	must(err)
	item := doc.Items[0]
	defer pool.Exec(ctx, `DELETE FROM marketplace_returns WHERE intake_id=$1`, document)
	must(pool.QueryRow(ctx, `INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,delivery_fee,subtotal,total,payment_method,payment_status)
		VALUES($1,'Тест','79000000000','test@example.invalid','pickup',0,80,80,'online','paid') RETURNING id`, tag).Scan(&orderID))
	defer pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, orderID)
	_, err = pool.Exec(ctx, `INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,unit_price,quantity,is_preorder,discount_return_id)
		VALUES($1,$2,$3,'discount:'||$4::BIGINT::TEXT,$5,'D12',80,1,0,$4)`, orderID, productID, variantID, item.ID, tag)
	must(err)
	check := func(want string) {
		t.Helper()
		records, err := repo.MarketplaceReturns(ctx, "restoring", "", tag)
		must(err)
		if len(records) != 0 {
			t.Fatalf("claimed item still active: %+v", records)
		}
		records, err = repo.MarketplaceReturns(ctx, want, "", tag)
		must(err)
		if len(records) != 1 || records[0].SaleStatus != want || records[0].OrderNumber != tag || len(records[0].History) < 2 {
			t.Fatalf("claimed history: %+v", records)
		}
		docs, err := repo.ReturnDocuments(ctx, owner)
		must(err)
		for _, d := range docs {
			if d.ID == document && len(d.Items) == 2 && d.Items[0].SaleStatus == want && d.Items[0].OrderNumber == tag {
				return
			}
		}
		t.Fatal("document omitted the order link")
	}
	check("ordered")
	if _, err = repo.UpdateMarketplaceReturn(ctx, owner, item.ID, ReturnUpdate{Condition: "ready"}); err == nil || !strings.Contains(err.Error(), tag) {
		t.Fatalf("accepted assessment of a claimed specimen: %v", err)
	}
	if err = repo.DeleteReturns(ctx, owner, nil, document, false); err == nil || !strings.Contains(err.Error(), tag) {
		t.Fatalf("archived a claimed specimen: %v", err)
	}
	if _, err = repo.ReturnLabelItems(ctx, owner, []int64{item.ID}); err == nil {
		t.Fatal("printed sale label for a claimed specimen")
	}
	edit := ReturnIntakeEdit{Revision: doc.Revision, Data: data, ItemVersions: map[string]string{}}
	for i, unit := range doc.Items {
		edit.Data.Rows[i].ItemIDs = []int64{unit.ID}
		edit.ItemVersions[fmt.Sprint(unit.ID)] = unit.Version
	}
	edit.Data.Rows[0].DiscountPercent = 30
	if _, err = repo.UpdateReturnIntake(ctx, owner, document, edit); err == nil || !strings.Contains(err.Error(), tag) {
		t.Fatalf("repriced a claimed specimen in a stale document: %v", err)
	}
	edit.Data.Rows[0].DiscountPercent = 20
	edit.Data.Rows[1].Comment = "Проверено"
	updated, err := repo.UpdateReturnIntake(ctx, owner, document, edit)
	must(err)
	if len(updated.Items) != 2 || updated.Items[1].Comment != "Проверено" || updated.Items[0].OrderNumber != tag {
		t.Fatalf("editing another unit lost its neighbour: %+v", updated)
	}
	_, err = pool.Exec(ctx, `UPDATE orders SET status='completed' WHERE id=$1`, orderID)
	must(err)
	check("sold")
	_, err = pool.Exec(ctx, `UPDATE orders SET status='cancelled' WHERE id=$1`, orderID)
	must(err)
	check("sold")
}
