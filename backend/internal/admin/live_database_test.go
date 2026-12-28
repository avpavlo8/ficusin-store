package admin

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Это единственное место, где бизнес-логика каталога и заказа исполняется на
// настоящей PostgreSQL со всеми применёнными миграциями.
//
// Остальные проверки этого не делают: контрактные тесты сверяют подстроки в
// исходниках, Playwright работает против замоканного API, а гейт миграций
// применяет SQL без единого запроса приложения. Именно в эту щель ушли в прод
// невалидный SQL витрины и редактирование заказа, оставшееся на схеме до
// миграции 056.
func TestCatalogueAndOrderEditingOnLiveDatabase(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL не задан: живая проверка пропущена")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("подключение к базе: %v", err)
	}
	defer pool.Close()

	unique := time.Now().UnixNano() % 1000000000
	smallSKU := fmt.Sprint(500000000 + unique)
	largeSKU := fmt.Sprint(600000000 + unique)
	productName := fmt.Sprintf("Интеграционная аглаонема %d", unique)

	var productID, smallVariant, largeVariant, warehouseID, orderID, pickupID, staffID, draftCategoryID, draftID int64
	smallSabyID := fmt.Sprintf("ci-order-status-small-%d", unique)
	largeSabyID := fmt.Sprintf("ci-order-status-large-%d", unique)
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, staffID)
		_, _ = pool.Exec(ctx, `DELETE FROM stock_movements WHERE order_id IN ($1,$2)`, orderID, pickupID)
		_, _ = pool.Exec(ctx, `DELETE FROM cashier_stock_layers WHERE reservation_id IN (SELECT id FROM cashier_stock_reservations WHERE order_id IN ($1,$2))`, orderID, pickupID)
		_, _ = pool.Exec(ctx, `DELETE FROM cashier_stock_reservations WHERE order_id IN ($1,$2)`, orderID, pickupID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id IN ($1,$2)`, orderID, pickupID)
		_, _ = pool.Exec(ctx, `DELETE FROM products WHERE id IN ($1,$2)`, productID, draftID)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id=$1`, draftCategoryID)
		_, _ = pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id IN ($1,$2)`, smallSabyID, largeSabyID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, staffID)
	}()
	// Аудит админки ссылается на карточку сотрудника внешним ключом, поэтому
	// актёр обязан существовать.
	if err := pool.QueryRow(ctx,
		`INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Интеграционный владелец',CURRENT_TIMESTAMP) RETURNING id`,
		fmt.Sprintf("ci-%d@example.invalid", unique), fmt.Sprintf("+7900%07d", unique%10000000),
	).Scan(&staffID); err != nil {
		t.Fatalf("завести сотрудника: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO products(name,slug,status) VALUES($1,$2,'published') RETURNING id`,
		productName, fmt.Sprintf("integration-%d", unique),
	).Scan(&productID); err != nil {
		t.Fatalf("завести товар: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE products SET saby_fields=ARRAY['stock']::text[] WHERE id=$1`, productID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name) VALUES($1,$3),($2,$3)`, smallSabyID, largeSabyID, productName); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D12',149000,1) RETURNING id`,
		productID, smallSKU,
	).Scan(&smallVariant); err != nil {
		t.Fatalf("завести малый SKU: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D25',249000,1) RETURNING id`,
		productID, largeSKU,
	).Scan(&largeVariant); err != nil {
		t.Fatalf("завести большой SKU: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE product_variants SET saby_id=CASE WHEN id=$1 THEN $3 ELSE $4 END
		WHERE id IN ($1,$2)`, smallVariant, largeVariant, smallSabyID, largeSabyID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO warehouses(saby_id,name,city,address,is_active)
		VALUES('saby-ryazan-main','Основной склад','Рязань','CI',1) ON CONFLICT(saby_id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM warehouses WHERE saby_id='saby-ryazan-main' AND is_active=1`).Scan(&warehouseID); err != nil {
		t.Fatalf("найти склад СБИС: %v", err)
	}
	for _, variant := range []int64{smallVariant, largeVariant} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO inventory(warehouse_id,variant_id,available_qty) VALUES($1,$2,10)`,
			warehouseID, variant,
		); err != nil {
			t.Fatalf("завести остаток: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,delivery_fee,subtotal,total,status)
		VALUES($1,'Интеграционный тест','+70000000000','ci@example.invalid','pickup',0,1490,1490,'new')
		RETURNING id
	`, fmt.Sprintf("CI-%d", unique)).Scan(&orderID); err != nil {
		t.Fatalf("завести заказ: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,unit_price,quantity)
		VALUES($1,$2,$3,$4,$5,'D12',1490,1)
	`, orderID, productID, smallVariant, smallSKU, productName); err != nil {
		t.Fatalf("завести строку заказа: %v", err)
	}

	t.Run("all order projections preserve common cover and storefront identity", func(t *testing.T) {
		source := fmt.Sprintf("https://images.example.invalid/order-cover-%d.jpg", unique)
		card := source + "?size=card"
		large := source + "?size=large"
		if _, err := pool.Exec(ctx, `INSERT INTO product_media(product_id,object_key,is_primary,sort_order) VALUES($1,$2,1,0)`, productID, source); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,is_primary,sort_order) VALUES($1,$2,'https://images.example.invalid/variant.jpg',0,0)`, productID, smallVariant); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO media_mirror(source_url,card_url,large_url,attempts) VALUES($1,$2,$3,0)`, source, card, large); err != nil {
			t.Fatal(err)
		}
		defer pool.Exec(ctx, `DELETE FROM media_mirror WHERE source_url=$1`, source)
		repo := NewPostgresRepository(pool)
		variants, err := repo.ListProductVariants(ctx, productID)
		if err != nil || len(variants) != 2 || variants[0].SKU != smallSKU || variants[1].SKU != largeSKU {
			t.Fatalf("current SKU projection failed: variants=%+v err=%v", variants, err)
		}
		check := func(items []OrderItem) {
			t.Helper()
			if len(items) != 1 || items[0].Image != card || items[0].ImageFallback != large || items[0].ProductCode == "" {
				t.Fatalf("missing or wrong media: %+v", items)
			}
		}
		orders, err := repo.ListOrders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, o := range orders {
			if o.ID == orderID {
				check(o.Items)
				found = true
			}
		}
		if !found {
			t.Fatal("order missing")
		}
		current, err := currentAdminOrder(ctx, repo, orderID)
		if err != nil {
			t.Fatal(err)
		}
		check(current.Items)
		adjustment, err := repo.OrderAdjustment(ctx, orderID)
		if err != nil {
			t.Fatal(err)
		}
		check(adjustment.Items)
	})

	t.Run("витрина исполняется и отдаёт SKU", func(t *testing.T) {
		products, err := catalog.NewPostgresRepository(pool).ListAvailable(ctx)
		if err != nil {
			t.Fatalf("запрос каталога не выполняется на мигрированной схеме: %v", err)
		}
		var found *catalog.Product
		for index := range products {
			if products[index].Name == productName {
				found = &products[index]
				break
			}
		}
		if found == nil {
			t.Fatalf("засеянный товар не попал в каталог (всего товаров: %d)", len(products))
		}
		if found.SKU == "" {
			t.Error("карточка каталога пришла без SKU")
		}
		if found.Price <= 0 {
			t.Errorf("цена карточки: %v", found.Price)
		}
	})

	t.Run("черновик без фотографии можно опубликовать", func(t *testing.T) {
		var categoryID int64
		if err := pool.QueryRow(ctx, `INSERT INTO categories(name,slug) VALUES($1,$2) RETURNING id`,
			"Категория без обязательного фото", fmt.Sprintf("no-photo-%d", unique)).Scan(&categoryID); err != nil {
			t.Fatalf("завести категорию: %v", err)
		}
		draftCategoryID = categoryID
		if err := pool.QueryRow(ctx, `INSERT INTO products(category_id,name,slug,status) VALUES($1,$2,$3,'draft') RETURNING id`,
			categoryID, "Товар без фотографии", fmt.Sprintf("no-photo-product-%d", unique)).Scan(&draftID); err != nil {
			t.Fatalf("завести черновик: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'Основной',10000,1)`,
			draftID, fmt.Sprint(700000000+unique)); err != nil {
			t.Fatalf("завести вариант: %v", err)
		}
		result, err := NewPostgresRepository(pool).PublishDraftProducts(ctx, Actor{CustomerID: staffID, Role: RoleOwner}, []int64{draftID})
		if err != nil {
			t.Fatalf("опубликовать без фотографии: %v", err)
		}
		if len(result.Published) != 1 || result.Published[0] != draftID || len(result.Blocked) != 0 {
			t.Fatalf("неожиданный результат публикации: %+v", result)
		}
	})

	t.Run("редактирование заказа пишет полный кортеж", func(t *testing.T) {
		// Historical journal rows remain audit; edits create no legacy release.
		if _, err := pool.Exec(ctx, `INSERT INTO stock_movements(order_id,variant_id,kind,quantity) VALUES($1,$2,'reserve',1)`, orderID, smallVariant); err != nil {
			t.Fatal(err)
		}
		items := []OrderEditLine{{SKU: largeSKU, Quantity: 2}}
		if _, err := NewPostgresRepository(pool).EditOrder(
			ctx, Actor{CustomerID: staffID, Role: RoleOwner}, orderID, OrderEdit{Items: &items},
		); err != nil {
			t.Fatalf("редактирование состава заказа: %v", err)
		}

		var oldReservation, newReservation, reserveMovements, releasedQuantity int
		if err := pool.QueryRow(ctx, `SELECT
			(SELECT reserved_qty FROM inventory WHERE variant_id=$2),
			(SELECT SUM(reserved_qty)::INTEGER FROM order_items WHERE order_id=$1),
			(SELECT COUNT(*) FROM stock_movements WHERE order_id=$1 AND kind='reserve'),
			(SELECT COALESCE(SUM(quantity),0)::INTEGER FROM stock_movements WHERE order_id=$1 AND kind='release')`,
			orderID, smallVariant).Scan(&oldReservation, &newReservation, &reserveMovements, &releasedQuantity); err != nil {
			t.Fatal(err)
		}
		if oldReservation != 0 || newReservation != 0 || reserveMovements != 1 || releasedQuantity != 0 {
			t.Fatalf("edit changed reservation policy/history: old=%d new=%d reserve_entries=%d released=%d", oldReservation, newReservation, reserveMovements, releasedQuantity)
		}

		var storedProduct, storedVariant int64
		var storedSKU, storedLabel string
		var quantity int
		var price float64
		if err := pool.QueryRow(ctx, `
			SELECT product_id,variant_id,sku,variant_label,quantity,unit_price::DOUBLE PRECISION
			FROM order_items WHERE order_id=$1
		`, orderID).Scan(&storedProduct, &storedVariant, &storedSKU, &storedLabel, &quantity, &price); err != nil {
			t.Fatalf("прочитать отредактированный заказ: %v", err)
		}
		if storedProduct != productID {
			t.Errorf("product_id: %d, ожидали %d — строка заказа ссылается на чужой товар", storedProduct, productID)
		}
		if storedVariant != largeVariant {
			t.Errorf("variant_id: %d, ожидали %d — в заказ попал не тот размер", storedVariant, largeVariant)
		}
		if storedSKU != largeSKU {
			t.Errorf("sku: %q, ожидали %q", storedSKU, largeSKU)
		}
		if storedLabel != "D25" {
			t.Errorf("variant_label: %q, ожидали D25", storedLabel)
		}
		if quantity != 2 {
			t.Errorf("количество: %d, ожидали 2", quantity)
		}
		if price != 2490 {
			t.Errorf("цена: %v, ожидали 2490 — новая позиция считается по цене витрины", price)
		}
	})

	t.Run("редактор учитывает только свежий остаток основного склада СБИС", func(t *testing.T) {
		// Editing quantities must keep the saved winter packing even when the
		// currently selected catalogue season/measurements are different.
		if _, err := pool.Exec(ctx, `UPDATE order_items SET variant_snapshot=variant_snapshot || '{"packageLengthCm":40,"packageWidthCm":20,"packageHeightCm":20,"packageWeightGrams":1500}'::jsonb WHERE order_id=$1`, orderID); err != nil {
			t.Fatal(err)
		}

		if _, err := pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP-INTERVAL '3 hours' WHERE warehouse_id=$1 AND variant_id=$2`, warehouseID, largeVariant); err != nil {
			t.Fatal(err)
		}
		items := []OrderEditLine{{SKU: largeSKU, Quantity: 2}}
		repository := NewPostgresRepository(pool)
		actor := Actor{CustomerID: staffID, Role: RoleOwner}
		edited, err := repository.EditOrder(ctx, actor, orderID, OrderEdit{Items: &items})
		if err != nil {
			t.Fatal(err)
		}
		if !edited.HasPreorder {
			t.Fatal("устаревший остаток нельзя считать подтверждённым наличием")
		}
		var savedWidth int
		if err := pool.QueryRow(ctx, `SELECT (variant_snapshot->>'packageWidthCm')::INTEGER FROM order_items WHERE order_id=$1`, orderID).Scan(&savedWidth); err != nil {
			t.Fatal(err)
		}
		if savedWidth != 20 {
			t.Fatalf("order edit lost winter snapshot: %d", savedWidth)
		}

		var reserved int
		if err := pool.QueryRow(ctx, `SELECT reserved_qty FROM order_items WHERE order_id=$1`, orderID).Scan(&reserved); err != nil {
			t.Fatal(err)
		}
		if reserved != 0 {
			t.Fatalf("редактор создал резерв %d, ожидали 0", reserved)
		}
		if _, err := pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP WHERE warehouse_id=$1 AND variant_id=$2`, warehouseID, largeVariant); err != nil {
			t.Fatal(err)
		}
		snapshot := func() string {
			t.Helper()
			var result string
			err := pool.QueryRow(ctx, `SELECT jsonb_build_object('revision',shipment_revision,'total',total,'deliveryFee',delivery_fee,'feePending',delivery_fee_pending,'items',(SELECT jsonb_agg(to_jsonb(i)-'is_preorder' ORDER BY i.id) FROM order_items i WHERE order_id=o.id))::text FROM orders o WHERE id=$1`, orderID).Scan(&result)
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		beforeRecheck := snapshot()
		if _, err = repository.EditOrder(ctx, actor, orderID, OrderEdit{RecheckAvailability: true, Items: &items}); err == nil {
			t.Fatal("recheck accepted composition mutation")
		}
		if _, err = repository.EditOrder(ctx, Actor{Role: "customer"}, orderID, OrderEdit{RecheckAvailability: true}); err != ErrForbidden {
			t.Fatalf("recheck permission: %v", err)
		}
		edited, err = repository.EditOrder(ctx, actor, orderID, OrderEdit{RecheckAvailability: true})
		if err != nil {
			t.Fatal(err)
		}
		if edited.HasPreorder {
			t.Fatal("после свежей сверки достаточный остаток должен разрешить обычный заказ")
		}
		if after := snapshot(); after != beforeRecheck {
			t.Fatalf("recheck changed order identity/prices/shipping: before %s after %s", beforeRecheck, after)
		}
		if _, err = pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP-INTERVAL '3 hours' WHERE variant_id=$1`, largeVariant); err != nil {
			t.Fatal(err)
		}
		edited, err = repository.EditOrder(ctx, actor, orderID, OrderEdit{RecheckAvailability: true})
		if err != nil || !edited.HasPreorder {
			t.Fatalf("stale stock accepted: %+v %v", edited, err)
		}
		if _, err = pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP WHERE variant_id=$1`, largeVariant); err != nil {
			t.Fatal(err)
		}

	})

	t.Run("отмена закрывает неоплаченную отправку и её письмо", func(t *testing.T) {
		var cancelID, offerID, paidOfferID int64
		if err := pool.QueryRow(ctx, `INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,subtotal,delivery_fee,total,status)
			VALUES($1,'Отмена отправки','+70000000000','offer-cancel@example.invalid','pickup',100,0,100,'new') RETURNING id`, fmt.Sprintf("CI-OFFER-CANCEL-%d", unique)).Scan(&cancelID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = pool.Exec(ctx, `DELETE FROM outbox WHERE recipient='offer-cancel@example.invalid'`)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, cancelID)
		}()
		if err := pool.QueryRow(ctx, `INSERT INTO shipment_offers(order_id,public_token,order_revision,status,delivery_method,subtotal,total,created_by)
			VALUES($1,$2,1,'offered','pickup',100,100,$3) RETURNING id`, cancelID, fmt.Sprintf("ci-cancel-offer-%d", unique), staffID).Scan(&offerID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO shipment_offers(order_id,public_token,order_revision,status,delivery_method,subtotal,total,created_by)
			VALUES($1,$2,1,'paid','pickup',100,100,$3) RETURNING id`, cancelID, fmt.Sprintf("ci-paid-offer-%d", unique), staffID).Scan(&paidOfferID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO outbox(recipient,subject,body,shipment_offer_id)
			VALUES('offer-cancel@example.invalid','Предложение','Оплатите отправку',$1)`, offerID); err != nil {
			t.Fatal(err)
		}
		if _, err := NewPostgresRepository(pool).UpdateOrderStatus(ctx, Actor{CustomerID: staffID, Role: RoleOwner}, cancelID, "cancelled", ""); err != nil {
			t.Fatal(err)
		}
		var offerStatus, paidStatus string
		var letterCancelled bool
		if err := pool.QueryRow(ctx, `SELECT status FROM shipment_offers WHERE id=$1`, offerID).Scan(&offerStatus); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT status FROM shipment_offers WHERE id=$1`, paidOfferID).Scan(&paidStatus); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT cancelled_at IS NOT NULL FROM outbox WHERE shipment_offer_id=$1`, offerID).Scan(&letterCancelled); err != nil {
			t.Fatal(err)
		}
		if offerStatus != "cancelled" || paidStatus != "paid" || !letterCancelled {
			t.Fatalf("после отмены: предложение=%s оплаченное=%s письмо отменено=%v", offerStatus, paidStatus, letterCancelled)
		}
	})

	t.Run("завершение заказа без резерва не меняет остаток СБИС", func(t *testing.T) {
		var reservedBefore int
		if err := pool.QueryRow(ctx, `SELECT reserved_qty FROM inventory WHERE warehouse_id=$1 AND variant_id=$2`, warehouseID, largeVariant).Scan(&reservedBefore); err != nil {
			t.Fatal(err)
		}
		if reservedBefore != 0 {
			t.Fatalf("резерв до завершения = %d, ожидали 0", reservedBefore)
		}
		repository := NewPostgresRepository(pool)
		actor := Actor{CustomerID: staffID, Role: RoleOwner}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "ready", "paid"); err == nil {
			t.Fatal("админка не должна подтверждать онлайн-оплату")
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "ready", ""); err == nil {
			t.Fatal("неоплаченный заказ не должен стать готовым")
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "completed", ""); err == nil {
			t.Fatal("нельзя завершить заказ до проверки готовности и оплаты")
		}
		if _, err := pool.Exec(ctx, `UPDATE orders SET payment_status='paid' WHERE id=$1`, orderID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP-INTERVAL '3 hours' WHERE variant_id=$1`, largeVariant); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "ready", ""); err == nil {
			t.Fatal("устаревший остаток СБИС не должен разрешать выдачу")
		}
		if _, err := pool.Exec(ctx, `UPDATE inventory SET synced_at=CURRENT_TIMESTAMP WHERE variant_id=$1`, largeVariant); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "ready", ""); err != nil {
			t.Fatalf("подготовить оплаченный заказ с актуальным остатком: %v", err)
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, orderID, "completed", ""); err != nil {
			t.Fatalf("завершить заказ: %v", err)
		}
		var available, reserved, releases int
		var released bool
		if err := pool.QueryRow(ctx, `
			SELECT stock.available_qty, stock.reserved_qty, purchase.stock_released_at IS NOT NULL,
			  (SELECT COUNT(*) FROM stock_movements movement WHERE movement.order_id=purchase.id AND movement.variant_id=$3 AND movement.kind='release')
			FROM orders purchase JOIN inventory stock ON stock.warehouse_id=$2 AND stock.variant_id=$3
			WHERE purchase.id=$1
		`, orderID, warehouseID, largeVariant).Scan(&available, &reserved, &released, &releases); err != nil {
			t.Fatal(err)
		}
		if available != 10 || reserved != 0 || released || releases != 0 {
			t.Fatalf("после завершения: СБИС=%d резерв=%d закрыт=%v записей=%d", available, reserved, released, releases)
		}
	})

	t.Run("Яндекс ставит вызов в очередь при готовности и сверяет передачу", func(t *testing.T) {
		var id int64
		key := fmt.Sprintf("CI-AUTO-%d", unique)
		if err := pool.QueryRow(ctx, `INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,
  delivery_fee,subtotal,total,payment_method,payment_status,status)
  VALUES($1,'Экспресс','+70000000000','express@example.invalid','yandex',350,2490,2840,
  'online','paid','new') RETURNING id`, key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, id) }()
		if _, err := pool.Exec(ctx, `INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,
    unit_price,quantity) VALUES($1,$2,$3,$4,$5,'D25',2490,1)`, id, productID, largeVariant, largeSKU, productName); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO yandex_express(order_id,quote,request_key) VALUES($1,'{}',$2)`, id, key); err != nil {
			t.Fatal(err)
		}
		repo := NewPostgresRepository(pool)
		if _, err := repo.UpdateOrderStatus(ctx, Actor{CustomerID: staffID, Role: RoleOwner}, id, "ready", ""); err != nil {
			t.Fatal(err)
		}
		var scheduled bool
		if err := pool.QueryRow(ctx, `SELECT next_check IS NOT NULL AND dispatch_note='queued' FROM yandex_express WHERE order_id=$1`, id).Scan(&scheduled); err != nil || !scheduled {
			t.Fatal("missing scheduled job", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE yandex_express SET accepted=true,claim_id=$2 WHERE order_id=$1`, id, key); err != nil {
			t.Fatal(err)
		}
		if repo.ApplyExpressMilestone(ctx, id, "wrong", "shipped") == nil || repo.ApplyExpressMilestone(ctx, id, key, "completed") == nil {
			t.Fatal("invalid transition")
		}
		for _, stage := range []string{"shipped", "completed"} {
			if err := repo.ApplyExpressMilestone(ctx, id, key, stage); err != nil {
				t.Fatalf("%s: %v", stage, err)
			}
		}
	})

	t.Run("самовывоз подтверждает оплату только при выдаче", func(t *testing.T) {
		if err := pool.QueryRow(ctx, `INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,
			delivery_fee,subtotal,total,payment_method,payment_status,status)
			VALUES($1,'Самовывоз','+70000000000','pickup@example.invalid','pickup',0,2490,2490,
			'on_delivery','on_delivery','new') RETURNING id`, fmt.Sprintf("CI-PICKUP-%d", unique)).Scan(&pickupID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,
			unit_price,quantity) VALUES($1,$2,$3,$4,$5,'D25',2490,1)`, pickupID, productID, largeVariant, largeSKU, productName); err != nil {
			t.Fatal(err)
		}
		repository := NewPostgresRepository(pool)
		actor := Actor{CustomerID: staffID, Role: RoleOwner}
		if _, err := repository.UpdateOrderStatus(ctx, actor, pickupID, "ready", ""); err != nil {
			t.Fatalf("готовить самовывоз до оплаты разрешено: %v", err)
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, pickupID, "completed", ""); err == nil {
			t.Fatal("неоплаченный самовывоз нельзя завершить")
		}
		if _, err := repository.UpdateOrderStatus(ctx, actor, pickupID, "completed", "paid"); err != nil {
			t.Fatalf("подтвердить оплату при выдаче: %v", err)
		}
		var status, paymentStatus string
		if err := pool.QueryRow(ctx, `SELECT status,payment_status FROM orders WHERE id=$1`, pickupID).Scan(&status, &paymentStatus); err != nil {
			t.Fatal(err)
		}
		if status != "completed" || paymentStatus != "paid" {
			t.Fatalf("после выдачи: status=%q payment=%q", status, paymentStatus)
		}
		var physical, held, documents int
		if err := pool.QueryRow(ctx, `SELECT i.available_qty,COALESCE((SELECT SUM(l.quantity-l.released_quantity) FROM cashier_stock_reservations r JOIN cashier_stock_layers l ON l.reservation_id=r.id WHERE r.order_id=$1),0),(SELECT COUNT(*) FROM order_sale_intents WHERE order_id=$1) FROM inventory i WHERE i.warehouse_id=$2 AND i.variant_id=$3`, pickupID, warehouseID, largeVariant).Scan(&physical, &held, &documents); err != nil || physical != 10 || held != 1 || documents != 0 {
			t.Fatal("pickup handover changed stock, released before import, or created a second sale", physical, held, documents, err)
		}
	})

	t.Run("миграция закрывает старый резерв завершённого заказа один раз", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		// Reconstruct the historical pre-cutover schema privately. Current
		// production constraints intentionally reject every positive reservation.
		schema := fmt.Sprintf("historical_reservation_%d", time.Now().UnixNano())
		if _, err = tx.Exec(ctx, "CREATE SCHEMA "+schema+";SET LOCAL search_path="+schema); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"orders", "order_items", "inventory", "product_variants", "stock_movements"} {
			if _, err = tx.Exec(ctx, "CREATE TABLE "+table+" (LIKE public."+table+" INCLUDING DEFAULTS INCLUDING CONSTRAINTS)"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = tx.Exec(ctx, `ALTER TABLE inventory DROP CONSTRAINT IF EXISTS inventory_legacy_reservation_zero;ALTER TABLE order_items DROP CONSTRAINT IF EXISTS order_items_legacy_reservation_zero;`); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO product_variants SELECT * FROM public.product_variants WHERE id=$1`, largeVariant); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO inventory SELECT * FROM public.inventory WHERE warehouse_id=$1 AND variant_id=$2`, warehouseID, largeVariant); err != nil {
			t.Fatal(err)
		}

		var oldOrderID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO orders(order_number,customer_name,phone,email,delivery_method,delivery_fee,subtotal,total,status)
			VALUES($1,'Старый завершённый','+70000000000','legacy@example.invalid','pickup',0,2490,2490,'completed') RETURNING id
		`, fmt.Sprintf("CI-LEGACY-%d", unique)).Scan(&oldOrderID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO order_items(order_id,product_id,variant_id,sku,product_name,variant_label,unit_price,quantity,reserved_qty)
			VALUES($1,$2,$3,$4,$5,'D25',2490,1,1)
		`, oldOrderID, productID, largeVariant, largeSKU, productName); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory SET reserved_qty=1 WHERE warehouse_id=$1 AND variant_id=$2`, warehouseID, largeVariant); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO stock_movements(order_id,variant_id,kind,quantity,status) VALUES($1,$2,'reserve',1,'pending')`, oldOrderID, largeVariant); err != nil {
			t.Fatal(err)
		}
		migration, err := os.ReadFile("../../../timeweb/migrations/20261008_release_completed_order_reservations.sql")
		if err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt < 2; attempt++ {
			if _, err := tx.Exec(ctx, string(migration)); err != nil {
				t.Fatalf("применить миграцию %d: %v", attempt+1, err)
			}
		}
		var reserved, releases int
		var released bool
		if err := tx.QueryRow(ctx, `
			SELECT stock.reserved_qty, purchase.stock_released_at IS NOT NULL,
			  (SELECT COUNT(*) FROM stock_movements movement WHERE movement.order_id=purchase.id
			     AND movement.kind='release' AND movement.reason='completed_order_reconciliation_20261008')
			FROM orders purchase JOIN inventory stock ON stock.warehouse_id=$2 AND stock.variant_id=$3
			WHERE purchase.id=$1
		`, oldOrderID, warehouseID, largeVariant).Scan(&reserved, &released, &releases); err != nil {
			t.Fatal(err)
		}
		if reserved != 0 || !released || releases != 1 {
			t.Fatalf("после миграции: резерв=%d закрыт=%v записей=%d", reserved, released, releases)
		}
	})
}
