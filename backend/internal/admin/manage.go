package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/mail"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
	"github.com/avpavlo8/ficusin-store/backend/internal/ordersale"
	"github.com/avpavlo8/ficusin-store/backend/internal/orderworkflow"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// PublishDraftProducts publishes every valid selected draft and returns a
// precise reason for each card left unpublished. One invalid card must not
// block hundreds of otherwise ready products.
func (repository *PostgresRepository) PublishDraftProducts(ctx context.Context, actor Actor, ids []int64) (BulkPublishResult, error) {
	result := BulkPublishResult{Published: []int64{}, Blocked: []BulkPublishBlocked{}}
	if !Can(actor.Role, PermissionProductsEdit) {
		return result, ErrForbidden
	}
	if len(ids) == 0 || len(ids) > 1000 {
		return result, fmt.Errorf("%w: выберите от 1 до 1000 черновиков", ErrInvalidInput)
	}
	unique := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return result, fmt.Errorf("%w: не выбраны товары", ErrInvalidInput)
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, id := range unique {
		var name, status string
		var hasCategory, hasVariant bool
		err = tx.QueryRow(ctx, `SELECT p.name,p.status,p.category_id IS NOT NULL,
			EXISTS(SELECT 1 FROM product_variants v WHERE v.product_id=p.id AND v.is_active<>0 AND v.archived_at IS NULL AND v.base_price_minor>0)
			FROM products p WHERE p.id=$1 FOR UPDATE`, id).Scan(&name, &status, &hasCategory, &hasVariant)
		if errors.Is(err, pgx.ErrNoRows) {
			result.Blocked = append(result.Blocked, BulkPublishBlocked{ProductID: id, Reason: "Товар не найден"})
			continue
		}
		if err != nil {
			return result, fmt.Errorf("load product %d: %w", id, err)
		}
		reason := ""
		switch {
		case status != "draft":
			reason = "Карточка уже не является черновиком"
		case strings.TrimSpace(name) == "":
			reason = "Не указано название"
		case !hasCategory:
			reason = "Не выбрана категория"
		case !hasVariant:
			reason = "Нет активного варианта с ценой"
		}
		if reason == "" {
			if validationErr := validateRequiredAttributes(ctx, tx, id); validationErr != nil {
				if errors.Is(validationErr, ErrInvalidInput) {
					reason = strings.TrimPrefix(validationErr.Error(), ErrInvalidInput.Error()+": ")
				} else {
					return result, validationErr
				}
			}
		}
		if reason == "" {
			if validationErr := validatePublishedSizes(ctx, tx, id); validationErr != nil {
				if errors.Is(validationErr, ErrInvalidInput) {
					reason = validationErr.Error()
				} else {
					return result, validationErr
				}
			}
		}
		if reason != "" {
			result.Blocked = append(result.Blocked, BulkPublishBlocked{ProductID: id, Name: name, Reason: reason})
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE products SET status='published',updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id); err != nil {
			return result, fmt.Errorf("publish product %d: %w", id, err)
		}
		result.Published = append(result.Published, id)
	}
	if err = insertAudit(ctx, tx, actor, "product.drafts.publish", "product", "bulk", map[string]any{"productIds": unique}, map[string]any{"published": result.Published, "blocked": result.Blocked}); err != nil {
		return result, err
	}
	if err = tx.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}

const adminCustomerProjection = `
	SELECT c.id, COALESCE(c.email, ''), c.phone, c.full_name, c.last_name,
		c.patronymic, c.delivery_address, c.account_type, c.wholesale_status,
		c.retail_discount_bps, c.lifetime_spend_minor::DOUBLE PRECISION / 100,
		c.is_active, COALESCE(au.role, ''), COUNT(o.id)::INTEGER, c.created_at
	FROM customers c
	LEFT JOIN LATERAL (
		SELECT role FROM admin_users
		WHERE is_active = TRUE AND customer_id = c.id LIMIT 1
	) au ON TRUE
	LEFT JOIN orders o ON o.customer_id = c.id
`
const adminCustomerGrouping = ` GROUP BY c.id, au.role `

func scanAdminCustomer(row pgx.Row) (Customer, error) {
	var item Customer
	if err := row.Scan(
		&item.ID, &item.Email, &item.Phone, &item.FullName, &item.LastName,
		&item.Patronymic, &item.DeliveryAddress, &item.AccountType,
		&item.WholesaleStatus, &item.RetailDiscountBPS, &item.LifetimeSpend,
		&item.Active, &item.AdminRole, &item.OrdersCount, &item.CreatedAt,
	); err != nil {
		return Customer{}, fmt.Errorf("scan admin customer: %w", err)
	}
	return item, nil
}

func (repository *PostgresRepository) customerByID(ctx context.Context, id int64) (Customer, error) {
	return scanAdminCustomer(repository.pool.QueryRow(ctx,
		adminCustomerProjection+` WHERE c.id=$1 `+adminCustomerGrouping, id))
}

func (repository *PostgresRepository) ListCustomersPage(ctx context.Context, query string, wholesalePending bool, limit, offset int) (CustomerPage, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	query = strings.TrimSpace(query)
	var total int
	if err := repository.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM customers c
		WHERE ($1 = '' OR CONCAT_WS(' ', c.full_name, c.last_name, c.patronymic, c.phone, COALESCE(c.email, '')) ILIKE '%' || $1 || '%')
		  AND (NOT $2 OR (c.account_type = 'wholesale' AND c.wholesale_status = 'pending'))
	`, query, wholesalePending).Scan(&total); err != nil {
		return CustomerPage{}, fmt.Errorf("count admin customers: %w", err)
	}
	rows, err := repository.pool.Query(ctx, adminCustomerProjection+`
		WHERE ($1 = '' OR CONCAT_WS(' ', c.full_name, c.last_name, c.patronymic, c.phone, COALESCE(c.email, '')) ILIKE '%' || $1 || '%')
		  AND (NOT $2 OR (c.account_type = 'wholesale' AND c.wholesale_status = 'pending'))
	`+adminCustomerGrouping+`
		ORDER BY c.created_at DESC LIMIT $3 OFFSET $4
	`, query, wholesalePending, limit, offset)
	if err != nil {
		return CustomerPage{}, fmt.Errorf("query admin customers: %w", err)
	}
	defer rows.Close()
	result := make([]Customer, 0)
	for rows.Next() {
		item, err := scanAdminCustomer(rows)
		if err != nil {
			return CustomerPage{}, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return CustomerPage{}, err
	}
	return CustomerPage{Customers: result, Total: total, HasMore: offset+len(result) < total}, nil
}

func (repository *PostgresRepository) UpdateCustomer(
	ctx context.Context,
	actor Actor,
	id int64,
	update CustomerUpdate,
) (Customer, error) {
	if !Can(actor.Role, PermissionCustomersEdit) {
		return Customer{}, ErrForbidden
	}
	if update.AdminRole != nil && actor.Role != RoleOwner {
		return Customer{}, ErrForbidden
	}
	if (update.RetailDiscountBPS != nil || update.Active != nil) && actor.Role != RoleOwner {
		return Customer{}, ErrForbidden
	}
	if id == actor.CustomerID && ((update.Active != nil && !*update.Active) ||
		(update.AdminRole != nil && *update.AdminRole != RoleOwner)) {
		return Customer{}, ErrForbidden
	}

	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return Customer{}, fmt.Errorf("begin customer update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var before map[string]any
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object(
			'fullName', full_name, 'email', email, 'address', delivery_address,
			'accountType', account_type, 'wholesaleStatus', wholesale_status,
			'discountBps', retail_discount_bps, 'active', is_active
		) FROM customers WHERE id = $1 FOR UPDATE
	`, id).Scan(&before); err != nil {
		return Customer{}, fmt.Errorf("lock customer: %w", err)
	}

	_, err = tx.Exec(ctx, `
		UPDATE customers SET
			full_name = COALESCE($2, full_name), last_name = COALESCE($3, last_name),
			patronymic = COALESCE($4, patronymic), email = COALESCE($5, email),
			delivery_address = COALESCE($6, delivery_address),
			account_type = COALESCE($7, account_type),
			wholesale_status = COALESCE($8, wholesale_status),
			retail_discount_bps = COALESCE($9, retail_discount_bps),
			is_active = COALESCE($10, is_active), updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, id, update.FullName, update.LastName, update.Patronymic, update.Email,
		update.DeliveryAddress, update.AccountType, update.WholesaleStatus,
		update.RetailDiscountBPS, update.Active)
	if err != nil {
		return Customer{}, fmt.Errorf("update customer: %w", err)
	}

	if update.AdminRole != nil {
		if *update.AdminRole == "" {
			if _, err := tx.Exec(ctx, "DELETE FROM admin_users WHERE customer_id = $1", id); err != nil {
				return Customer{}, fmt.Errorf("remove admin role: %w", err)
			}
		} else {
			if _, err := tx.Exec(ctx, `
				INSERT INTO admin_users (customer_id, email, role, is_active, updated_at)
				SELECT id, email, $2, TRUE, CURRENT_TIMESTAMP FROM customers WHERE id = $1
				ON CONFLICT (customer_id) WHERE customer_id IS NOT NULL DO UPDATE SET
					role = EXCLUDED.role, email = EXCLUDED.email,
					is_active = TRUE, updated_at = CURRENT_TIMESTAMP
			`, id, *update.AdminRole); err != nil {
				return Customer{}, fmt.Errorf("assign admin role: %w", err)
			}
		}
	}

	var after map[string]any
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object(
			'fullName', c.full_name, 'email', c.email, 'address', c.delivery_address,
			'accountType', c.account_type, 'wholesaleStatus', c.wholesale_status,
			'discountBps', c.retail_discount_bps, 'active', c.is_active,
			'adminRole', COALESCE(au.role, '')
		) FROM customers c LEFT JOIN admin_users au ON au.customer_id = c.id
		WHERE c.id = $1
	`, id).Scan(&after); err != nil {
		return Customer{}, fmt.Errorf("read updated customer: %w", err)
	}
	if err := insertAudit(ctx, tx, actor, "customer.update", "customer", fmt.Sprint(id), before, after); err != nil {
		return Customer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Customer{}, fmt.Errorf("commit customer update: %w", err)
	}
	// Read the updated identity directly: an older customer may be outside
	// every currently visible page, while the write has already committed.
	return repository.customerByID(ctx, id)
}

func (repository *PostgresRepository) ListOrders(ctx context.Context) ([]Order, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT id, order_number, customer_id, customer_name, phone, email, address,
			comment, delivery_method, delivery_payee, delivery_fee_pending = 1,
			delivery_repack_requested = 1, payment_method, payment_status,
			COALESCE(cdek_track_number, ''), has_preorder = 1, status,
			total::DOUBLE PRECISION, created_at
		FROM orders WHERE status='waiting_stock' OR id IN (SELECT id FROM orders ORDER BY created_at DESC LIMIT 1000)
  ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("query admin orders: %w", err)
	}
	defer rows.Close()
	orders := make([]Order, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		var item Order
		if err := rows.Scan(&item.ID, &item.OrderNumber, &item.CustomerID,
			&item.CustomerName, &item.Phone, &item.Email, &item.Address, &item.Comment,
			&item.DeliveryMethod, &item.DeliveryPayee, &item.DeliveryFeePending, &item.RepackRequested,
			&item.PaymentMethod, &item.PaymentStatus, &item.TrackNumber,
			&item.HasPreorder, &item.Status, &item.Total,
			&item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan admin order: %w", err)
		}
		item.Items = []OrderItem{}
		ids = append(ids, item.ID)
		orders = append(orders, item)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return orders, err
	}
	itemRows, err := repository.pool.Query(ctx, `
		-- Историческая строка заказа, чей товар удалили из каталога годы назад,
		-- живёт через legacy_product_ref и не имеет ни product_id, ни sku.
		-- Без COALESCE такой заказ ронял весь список заказов в админке.
		SELECT item.order_id, item.id, COALESCE(item.product_id, 0), COALESCE((SELECT product_code::TEXT FROM products WHERE id=item.product_id AND status='published'),''), COALESCE(item.sku, ''), COALESCE(item.variant_label, ''),
			item.product_name, item.unit_price::DOUBLE PRECISION, item.quantity
		FROM order_items item WHERE item.order_id = ANY($1::bigint[]) ORDER BY item.id
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("query admin order items: %w", err)
	}
	defer itemRows.Close()
	byID := make(map[int64]*Order, len(orders))
	for index := range orders {
		byID[orders[index].ID] = &orders[index]
	}
	for itemRows.Next() {
		var orderID int64
		var item OrderItem
		if err := itemRows.Scan(&orderID, &item.ID, &item.ProductID, &item.ProductCode, &item.SKU, &item.VariantLabel, &item.ProductName,
			&item.UnitPrice, &item.Quantity); err != nil {
			return nil, fmt.Errorf("scan admin order item: %w", err)
		}
		byID[orderID].Items = append(byID[orderID].Items, item)
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}
	itemRows.Close()
	pointers := []*OrderItem{}
	for i := range orders {
		for j := range orders[i].Items {
			pointers = append(pointers, &orders[i].Items[j])
		}
	}
	if err := repository.hydrateOrderItemMedia(ctx, pointers); err != nil {
		return nil, err
	}
	orderPointers := make([]*Order, len(orders))
	for i := range orders {
		orderPointers[i] = &orders[i]
	}
	if err := repository.hydrateOrderWorkflows(ctx, orderPointers); err != nil {
		return nil, err
	}
	return orders, nil
}

func (repository *PostgresRepository) UpdateOrderStatus(
	ctx context.Context,
	actor Actor,
	id int64,
	status, paymentStatus string,
) (Order, error) {
	if !Can(actor.Role, PermissionOrdersEdit) {
		return Order{}, ErrForbidden
	}
	return repository.updateStatus(ctx, actor, id, status, paymentStatus, "")
}

// ApplyExpressMilestone uses the normal sale, audit and notification path.
// A carrier event may only advance its own accepted shipment one step.
func (repository *PostgresRepository) ApplyExpressMilestone(ctx context.Context, id int64, claim, status string) error {
	if claim == "" || (status != "shipped" && status != "completed") {
		return ErrInvalidInput
	}
	_, err := repository.updateStatus(ctx, Actor{Role: "yandex_delivery"}, id, status, "", claim)
	return err
}

func (repository *PostgresRepository) updateStatus(ctx context.Context, actor Actor, id int64, status, paymentStatus, claim string) (Order, error) {
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return Order{}, fmt.Errorf("begin order update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var before map[string]any
	var currentStatus, currentPaymentStatus, paymentMethod, deliveryMethod string
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object('status', status, 'paymentStatus', payment_status),
			status, payment_status, payment_method, delivery_method
		FROM orders WHERE id = $1 FOR UPDATE
	`, id).Scan(&before, &currentStatus, &currentPaymentStatus, &paymentMethod, &deliveryMethod); err != nil {
		return Order{}, err
	}
	if claim != "" {
		var matches bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM yandex_express WHERE order_id=$1 AND accepted AND claim_id=$2)`, id, claim).Scan(&matches); err != nil {
			return Order{}, err
		}
		if !matches || deliveryMethod != "yandex" || currentPaymentStatus != "paid" || !(currentStatus == "ready" && status == "shipped" || currentStatus == "shipped" && status == "completed") {
			return Order{}, ErrInvalidInput
		}
	}
	if currentStatus == "cancelled" || currentStatus == "completed" {
		return Order{}, fmt.Errorf("%w: закрытый заказ доступен только для просмотра", ErrInvalidInput)
	}
	if status == "assembling" || status == "ready" || status == "shipped" || status == "completed" {
		pending, err := ordersale.RevisionPending(ctx, tx, id)
		if err != nil {
			return Order{}, err
		}
		if pending {
			return Order{}, fmt.Errorf("%w: дождитесь обновления состава заказа в СБИС перед сборкой или выдачей", ErrInvalidInput)
		}
	}
	restock := status == "waiting_stock" || currentStatus == "waiting_stock" && status != "cancelled"
	if restock {
		var acquired bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(7241,$1::integer)`, id).Scan(&acquired); err != nil {
			return Order{}, err
		}
		if !acquired {
			return Order{}, fmt.Errorf("%w: дождитесь завершения операции оплаты", ErrInvalidInput)
		}
		if status == currentStatus || status == "" {
			return Order{}, ErrInvalidInput
		}
		if _, err := tx.Exec(ctx, `SELECT i.variant_id FROM inventory i JOIN order_items oi ON oi.variant_id=i.variant_id WHERE oi.order_id=$1 ORDER BY i.variant_id,i.warehouse_id FOR UPDATE OF i`, id); err != nil {
			return Order{}, err
		}
	}
	if status != "" && status != "cancelled" && status != currentStatus {
		states, err := orderworkflow.Read(ctx, tx, []int64{id})
		if err != nil {
			return Order{}, err
		}
		state := states[id]
		if !slices.Contains(state.ManualStatuses, status) {
			if restock {
				return Order{}, fmt.Errorf("%w: проверьте остаток СБИС, платежи и реализацию заказа", ErrInvalidInput)
			}
			return Order{}, fmt.Errorf("%w: этапы доставки СДЭК обновляются автоматически; вручную доступны только разрешённые этапы самовывоза", ErrInvalidInput)
		}
	}
	// The admin endpoint must not be a second way to claim that YooKassa has
	// captured money. Only the pickup handover can be confirmed by a manager;
	// the change is included in the order audit below.
	pickupAtHandover := paymentMethod == "on_delivery" && deliveryMethod == "pickup"
	if paymentStatus != "" && !(paymentStatus == "paid" && pickupAtHandover && status == "completed" && currentStatus == "ready") {
		return Order{}, fmt.Errorf("%w: оплату онлайн подтверждает платёжный сервис; оплату при самовывозе отметьте при выдаче заказа", ErrInvalidInput)
	}
	if status == "ready" {
		if currentPaymentStatus != "paid" && !pickupAtHandover {
			return Order{}, fmt.Errorf("%w: нельзя подготовить неоплаченный заказ", ErrInvalidInput)
		}
		var stockReady bool
		if err := tx.QueryRow(ctx, `
			WITH lines AS (
				SELECT variant_id, SUM(quantity)::int AS quantity
				FROM order_items WHERE order_id=$1 AND discount_return_id IS NULL GROUP BY variant_id
			), available AS (
				SELECT i.variant_id,
					SUM(GREATEST(i.available_qty-i.reserved_qty+order_sale_owned_quantity($1,i.warehouse_id,i.variant_id),0))::int AS quantity
				FROM order_sale_inventory i
				JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
				JOIN product_variants v ON v.id=i.variant_id
				JOIN products p ON p.id=v.product_id AND 'stock'=ANY(p.saby_fields)
				JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
				WHERE i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'
				GROUP BY i.variant_id
			)
			SELECT EXISTS(SELECT 1 FROM order_items WHERE order_id=$1)
				AND NOT EXISTS(SELECT 1 FROM lines l LEFT JOIN available a ON a.variant_id=l.variant_id
					WHERE l.variant_id IS NULL OR COALESCE(a.quantity,0)<l.quantity)
		`, id).Scan(&stockReady); err != nil {
			return Order{}, fmt.Errorf("check fresh Saby stock: %w", err)
		}
		if !stockReady {
			return Order{}, fmt.Errorf("%w: нельзя подготовить заказ без подтверждённого остатка СБИС за последние 2 часа", ErrInvalidInput)
		}
	}
	if pickupAtHandover && (status == "completed" || status == "cancelled") {
		var pending bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM gift_holds WHERE order_id=$1 AND ($2='completed' OR cashier IS NOT NULL)) OR ($2='cancelled' AND EXISTS(SELECT FROM gift_actions WHERE order_id=$1 AND kind='spend'))`, id, status).Scan(&pending)
		if err != nil {
			return Order{}, err
		}
		if pending {
			return Order{}, fmt.Errorf("%w: проверьте чек и завершите расчёт в разделе «Сертификаты». При списании оформите выдачу, затем возврат", ErrInvalidInput)
		}
	}
	if status == "completed" {
		// Stock can already be zero after shipment or pickup. Reaching ready
		// requires the fresh Saby check above; shipped orders pass that point
		// through the shipping workflow.
		if currentStatus != "ready" && currentStatus != "shipped" {
			return Order{}, fmt.Errorf("%w: сначала подтвердите наличие и подготовьте заказ", ErrInvalidInput)
		}
		if currentPaymentStatus != "paid" && !(pickupAtHandover && paymentStatus == "paid") {
			return Order{}, fmt.Errorf("%w: перед завершением подтвердите оплату заказа", ErrInvalidInput)
		}
	}
	if status == "shipped" && (currentStatus != "ready" || currentPaymentStatus != "paid") {
		return Order{}, fmt.Errorf("%w: отправить можно только подготовленный и оплаченный заказ", ErrInvalidInput)
	}
	if status == "cancelled" {
		// Preserve the previous physical milestone for the stock-return guard.
		// Both the desired cancellation and the status change commit together.
		if err := ordersale.RequestCancellation(ctx, tx, id); err != nil {
			return Order{}, fmt.Errorf("queue realization cancellation: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE orders SET restock_resumed_at=CASE WHEN status='waiting_stock' AND $2='confirmed' THEN clock_timestamp() ELSE restock_resumed_at END,
   status = COALESCE(NULLIF($2, ''), status),
			payment_status = COALESCE(NULLIF($3, ''), payment_status),
            has_preorder = CASE WHEN $2='waiting_stock' THEN 1 WHEN status='waiting_stock' AND $2='confirmed' THEN 0 WHEN $2 IN ('assembling','ready') THEN 0 ELSE has_preorder END
		WHERE id = $1
	`, id, status, paymentStatus); err != nil {
		return Order{}, fmt.Errorf("update order status: %w", err)
	}
	if restock && status == "confirmed" {
		if _, err := tx.Exec(ctx, `UPDATE order_items SET is_preorder=0 WHERE order_id=$1`, id); err != nil {
			return Order{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_requests SET status='cancelled',updated_at=NOW() WHERE customer_order_id=$1 AND kind='customer_order' AND status='open'`, id); err != nil {
			return Order{}, err
		}
	}
	if status == "ready" && currentStatus != "ready" && deliveryMethod == "yandex" {
		if err := order.QueueExpress(ctx, tx, id); err != nil {
			return Order{}, err
		}
	}
	if status != "" && status != currentStatus && (status == "shipped" || status == "completed") {
		if _, err := ordersale.Enqueue(ctx, tx, id, 0, "automatic"); err != nil {
			return Order{}, fmt.Errorf("queue order realization: %w", err)
		}
	}
	if status == "cancelled" {
		if err := order.CancelOpenShipmentOffers(ctx, tx, id); err != nil {
			return Order{}, err
		}
		// An unfinished payment for a cancelled order is over. Left open it
		// would keep the reconciliation loop asking YooKassa about it every
		// minute for nothing.
		if _, err := tx.Exec(ctx, `
			UPDATE payments SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP
			WHERE order_id = $1 AND status = 'pending'
		`, id); err != nil {
			return Order{}, fmt.Errorf("cancel payments: %w", err)
		}
	}
	var after map[string]any
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object('status', status, 'paymentStatus', payment_status)
		FROM orders WHERE id = $1
	`, id).Scan(&after); err != nil {
		return Order{}, err
	}
	if err := insertAudit(ctx, tx, actor, "order.status.update", "order", fmt.Sprint(id), before, after); err != nil {
		return Order{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Order{}, fmt.Errorf("commit order update: %w", err)
	}
	if restock {
		return currentAdminOrder(ctx, repository, id)
	}
	// A letter about the same milestone. Queued, not sent: the customer
	// hears about it either way, and a mail server having a bad minute must
	// not undo a status change.
	if status != "" {
		_ = repository.queueStatusLetter(ctx, id, status)
	}
	// Told after the commit, and never at the cost of the update: a
	// notification that fails to send must not undo a status change.
	if status != "" && repository.notifier != nil {
		var customerID *int64
		var orderNumber string
		if err := repository.pool.QueryRow(ctx,
			"SELECT customer_id, order_number FROM orders WHERE id = $1", id,
		).Scan(&customerID, &orderNumber); err == nil && customerID != nil {
			_ = repository.notifier.NotifyOrderStatus(ctx, *customerID, orderNumber, status)
		}
	}
	return currentAdminOrder(ctx, repository, id)
}

func (repository *PostgresRepository) ListProducts(ctx context.Context) ([]Product, error) {
	return repository.ListEditorProducts(ctx, 0)
}

func (repository *PostgresRepository) ListEditorProducts(ctx context.Context, id int64) ([]Product, error) {
	return listEditorProductsFrom(ctx, repository.pool, id, repository.editorPublicationMode)
}
func listEditorProductsFrom(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, id int64, mode string) ([]Product, error) {
	rows, err := db.Query(ctx, `
		SELECT EXISTS(SELECT 1 FROM product_variants b WHERE b.product_id=p.id AND b.archived_at IS NULL AND b.bundle_discount IS NOT NULL), p.editor_revision, p.id, p.slug, p.product_code::TEXT, p.name, p.latin_name,
			p.short_description, p.description, p.care_instructions, p.status,
			p.is_featured <> 0, p.catalog_section, COALESCE(p.plant_kind, ''),
			COALESCE(p.light_level, ''), COALESCE(p.watering, ''),
			COALESCE(p.height_class, ''), COALESCE(p.care_level, ''),
			COALESCE(p.placement, ''), COALESCE(p.pet_safety, ''),
			COALESCE(p.growth_habit, ''),
			COALESCE((SELECT COALESCE(mm.card_url, pm.object_key) FROM product_media pm
				LEFT JOIN media_mirror mm ON mm.source_url=pm.object_key WHERE pm.product_id = p.id AND ((pm.variant_id IS NULL AND pm.is_primary<>0) OR NOT COALESCE(pv.site_gallery_explicit,false) OR pm.variant_id=pv.id)
				ORDER BY (pm.variant_id IS NULL AND pm.is_primary<>0) DESC, pm.is_primary DESC, pm.sort_order, pm.id LIMIT 1), ''),
			COALESCE(pv.base_price_minor, 0)::DOUBLE PRECISION / 100,
			COALESCE((SELECT SUM(GREATEST(available_qty - reserved_qty, 0))
				FROM order_sale_inventory WHERE variant_id = pv.id), 0)::INTEGER,
			COALESCE(pv.sku, ''), COALESCE(pv.label, ''), variant_numeric_attribute(pv.id,'height_cm')::INTEGER,
			variant_numeric_attribute(pv.id,'pot_diameter_cm')::INTEGER, shipping_package_dimension(pv.id, 'package_length_cm')::INTEGER, shipping_package_dimension(pv.id, 'package_width_cm')::INTEGER,
			shipping_package_dimension(pv.id, 'package_height_cm')::INTEGER, variant_numeric_attribute(pv.id,'package_weight_grams')::INTEGER,
			COALESCE(pv.wholesale_min_qty, 1),
			COALESCE((SELECT source.code FROM saby_nomenclature source WHERE source.saby_id = p.saby_id), ''),
			p.category_id, p.plant_passport, p.important_warnings,
			ARRAY(SELECT e.provider FROM product_external_ids e
				LEFT JOIN product_variants v ON v.id=e.variant_id
				WHERE e.product_id=p.id AND e.status='active' AND v.archived_at IS NULL
				UNION SELECT l.channel FROM product_variants v JOIN catalog_editor_remote_links l ON l.variant_id=v.id
				WHERE v.product_id=p.id AND v.archived_at IS NULL AND l.execution_mode=$2
				ORDER BY 1),
			COALESCE((SELECT jsonb_agg(jsonb_build_object(
				'provider', e.provider, 'type', e.id_type, 'externalId', e.external_id)
				ORDER BY e.provider,e.id_type) FROM product_external_ids e
				WHERE e.product_id=p.id AND e.status='active'
					AND NOT (e.provider='wildberries' AND e.id_type IN ('sku','nm_id'))), '[]'::jsonb),
			COALESCE((SELECT jsonb_object_agg(a.code,v.value) FROM product_attribute_values v
				JOIN attribute_definitions a ON a.id=v.attribute_id WHERE v.product_id=p.id), '{}'::jsonb),
			EXISTS(
				WITH RECURSIVE ancestors AS (
					SELECT c.id,c.parent_id,0 depth FROM categories c WHERE c.id=p.category_id
					UNION ALL SELECT c.id,c.parent_id,a.depth+1 FROM categories c JOIN ancestors a ON a.parent_id=c.id
				), effective AS (
					SELECT DISTINCT ON(d.id) d.id,ca.show_in_summary,ca.is_excluded
					FROM ancestors a JOIN category_attributes ca ON ca.category_id=a.id
					JOIN attribute_definitions d ON d.id=ca.attribute_id AND d.value_scope='variant' AND d.is_active
					ORDER BY d.id,a.depth
				)
				SELECT 1 FROM product_variants variant CROSS JOIN effective e
				LEFT JOIN variant_attribute_values value ON value.variant_id=variant.id AND value.attribute_id=e.id
				WHERE variant.product_id=p.id AND variant.is_active=1 AND variant.archived_at IS NULL
					AND e.show_in_summary AND NOT e.is_excluded
					AND (value.value IS NULL OR value.value='null'::jsonb OR value.value='""'::jsonb OR value.value='[]'::jsonb)
			), invalid_enums.product_invalid OR jsonb_array_length(invalid_enums.variant_tasks)>0,
			invalid_enums.variant_tasks,
            (SELECT COUNT(*) FROM product_variants v WHERE v.product_id=p.id AND v.archived_at IS NULL),
            (SELECT CASE WHEN COUNT(*)=COUNT(i.synced_at) AND MIN(i.synced_at)>TIMESTAMPTZ '1970-01-02' THEN MIN(i.synced_at) END FROM product_variants v LEFT JOIN order_sale_inventory i ON i.variant_id=v.id WHERE v.product_id=p.id AND v.is_active<>0),
            p.updated_at,
            COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty,0)) FROM product_variants v JOIN order_sale_inventory i ON i.variant_id=v.id WHERE v.product_id=p.id AND v.is_active<>0 AND v.archived_at IS NULL),0)::int,
            COALESCE((SELECT MIN(base_price_minor)::double precision/100 FROM product_variants WHERE product_id=p.id AND is_active<>0 AND archived_at IS NULL),0),
            COALESCE((SELECT MAX(base_price_minor)::double precision/100 FROM product_variants WHERE product_id=p.id AND is_active<>0 AND archived_at IS NULL),0),
            EXISTS(SELECT 1 FROM product_variants WHERE product_id=p.id AND is_active<>0 AND archived_at IS NULL) AND NOT EXISTS(SELECT 1 FROM product_variants WHERE product_id=p.id AND is_active<>0 AND archived_at IS NULL AND base_price_minor<=0),
            COALESCE((WITH RECURSIVE ancestors AS (
                SELECT c.id,c.parent_id,0 depth FROM categories c WHERE c.id=p.category_id
                UNION ALL SELECT c.id,c.parent_id,a.depth+1 FROM categories c JOIN ancestors a ON a.parent_id=c.id
            ), effective AS (
                SELECT DISTINCT ON(d.id) d.id,d.name,ca.show_in_summary,ca.is_required,ca.is_excluded
                FROM ancestors a JOIN category_attributes ca ON ca.category_id=a.id
                JOIN attribute_definitions d ON d.id=ca.attribute_id AND d.value_scope='variant' AND d.is_active
                ORDER BY d.id,a.depth
            ) SELECT jsonb_agg('Размер '||v.label||' · артикул '||v.sku||': '||e.name ORDER BY v.id,e.name)
            FROM product_variants v CROSS JOIN effective e LEFT JOIN variant_attribute_values av ON av.variant_id=v.id AND av.attribute_id=e.id
            WHERE v.product_id=p.id AND v.is_active<>0 AND v.archived_at IS NULL AND (e.show_in_summary OR e.is_required) AND NOT e.is_excluded
             AND (av.value IS NULL OR av.value='null'::jsonb OR av.value='""'::jsonb OR av.value='[]'::jsonb)), '[]'::jsonb)

		FROM products p
		LEFT JOIN LATERAL (
			SELECT * FROM product_variants WHERE product_id = p.id
			ORDER BY is_active DESC, id LIMIT 1
		) pv ON TRUE
		CROSS JOIN LATERAL (
			WITH RECURSIVE ancestors AS (
				SELECT id,parent_id,0 depth FROM categories WHERE id=p.category_id
				UNION ALL SELECT c.id,c.parent_id,a.depth+1 FROM categories c JOIN ancestors a ON a.parent_id=c.id
			), candidates AS (
				SELECT d.id,d.name,d.data_type,d.value_scope,ca.is_excluded,a.depth
				FROM ancestors a JOIN category_attributes ca ON ca.category_id=a.id
				JOIN attribute_definitions d ON d.id=ca.attribute_id
				WHERE d.is_active AND d.data_type IN ('enum','multi_enum')
				UNION ALL
				SELECT id,name,data_type,value_scope,FALSE,1000000 FROM attribute_definitions
				WHERE is_active AND is_global AND data_type IN ('enum','multi_enum')
			), effective AS (
				SELECT DISTINCT ON(id) * FROM candidates ORDER BY id,depth
			), saved AS (
				SELECT a.attribute_id,a.value,NULL::BIGINT variant_id,'' label,'' sku
				FROM product_attribute_values a WHERE a.product_id=p.id
				UNION ALL
				SELECT a.attribute_id,a.value,v.id,v.label,v.sku
				FROM product_variants v JOIN variant_attribute_values a ON a.variant_id=v.id
				WHERE v.product_id=p.id AND v.is_active<>0 AND v.archived_at IS NULL
			), invalid AS (
				SELECT s.variant_id,s.label,s.sku,e.name FROM saved s JOIN effective e ON e.id=s.attribute_id
				WHERE NOT e.is_excluded AND e.value_scope=CASE WHEN s.variant_id IS NULL THEN 'product' ELSE 'variant' END
					AND s.value NOT IN ('null'::jsonb,'""'::jsonb,'[]'::jsonb)
					AND CASE e.data_type
						WHEN 'enum' THEN NOT EXISTS(SELECT 1 FROM attribute_options o
							WHERE o.attribute_id=e.id AND o.is_active AND o.code=s.value#>>'{}')
						ELSE jsonb_typeof(s.value)<>'array' OR EXISTS(
							SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(s.value)='array' THEN s.value ELSE '[]'::jsonb END) selected
							WHERE NOT EXISTS(SELECT 1 FROM attribute_options o WHERE o.attribute_id=e.id AND o.is_active AND o.code=selected))
					END
			)
			SELECT COALESCE(bool_or(variant_id IS NULL),FALSE) product_invalid,
				COALESCE(jsonb_agg('Размер '||label||' · артикул '||sku||' — выберите актуальное значение: '||name ORDER BY variant_id,name)
				FILTER(WHERE variant_id IS NOT NULL),'[]'::jsonb) variant_tasks
			FROM invalid
		) invalid_enums
		WHERE ($1::bigint=0 OR p.id=$1)
		ORDER BY p.updated_at DESC, p.name
	`, id, mode)
	if err != nil {
		return nil, fmt.Errorf("query admin products: %w", err)
	}
	defer rows.Close()
	products := make([]Product, 0)
	for rows.Next() {
		var item Product
		var externalIDs []byte
		var attributes []byte
		var variantTasks, variantEnumTasks []byte
		if err := rows.Scan(&item.HasBundle, &item.EditorRevision, &item.ID, &item.Slug, &item.ProductCode, &item.Name,
			&item.LatinName, &item.ShortDescription, &item.Description,
			&item.CareInstructions, &item.Status, &item.Featured,
			&item.CatalogSection, &item.PlantKind, &item.LightLevel, &item.Watering,
			&item.HeightClass, &item.CareLevel, &item.Placement, &item.PetSafety,
			&item.GrowthHabit, &item.Image, &item.Price, &item.Stock, &item.SKU, &item.VariantLabel, &item.HeightCM,
			&item.PotDiameterCM, &item.PackageLengthCM, &item.PackageWidthCM,
			&item.PackageHeightCM, &item.PackageWeightGrams, &item.WholesaleMinQty,
			&item.SabyCode,
			&item.CategoryID, &item.Passport, &item.ImportantWarnings,
			&item.ConnectedChannels, &externalIDs, &attributes, &item.VariantStage1Missing, &item.UnknownEnumValues, &variantEnumTasks, &item.VariantCount, &item.StockUpdatedAt, &item.UpdatedAt, &item.TotalStock, &item.MinPrice, &item.MaxPrice, &item.VariantsReady, &variantTasks); err != nil {
			return nil, fmt.Errorf("scan admin product: %w", err)
		}
		if err := json.Unmarshal(externalIDs, &item.ExternalIDs); err != nil {
			return nil, fmt.Errorf("decode product external IDs: %w", err)
		}
		if err := json.Unmarshal(attributes, &item.Attributes); err != nil {
			return nil, fmt.Errorf("decode product attributes: %w", err)
		}
		if err := json.Unmarshal(variantTasks, &item.VariantTasks); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(variantEnumTasks, &item.VariantEnumTasks); err != nil {
			return nil, fmt.Errorf("decode invalid variant values: %w", err)
		}
		products = append(products, item)
	}
	return products, rows.Err()
}

// DeleteDraftProducts removes only never-published, unsold product drafts. The
// checks and deletion share one transaction so a concurrent status/order
// change cannot turn a safe cleanup into destructive catalogue loss.
func (repository *PostgresRepository) DeleteDraftProducts(ctx context.Context, actor Actor, ids []int64) (int64, error) {
	if !Can(actor.Role, PermissionDelete) {
		return 0, ErrForbidden
	}
	if len(ids) == 0 || len(ids) > 1000 {
		return 0, fmt.Errorf("%w: выберите от 1 до 1000 черновиков", ErrInvalidInput)
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT id,status FROM products WHERE id=ANY($1::bigint[]) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return 0, err
	}
	selected := []int64{}
	safe := true
	for rows.Next() {
		var id int64
		var status string
		if err = rows.Scan(&id, &status); err != nil {
			rows.Close()
			return 0, err
		}
		selected = append(selected, id)
		safe = safe && status == "draft"
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if len(selected) != len(ids) {
		safe = false
	}
	for _, id := range selected {
		protected, e := productRemovalProtected(ctx, tx, id)
		if e != nil {
			return 0, e
		}
		safe = safe && !protected
	}
	if !safe {
		return 0, fmt.Errorf("%w: удалять можно только свободные черновики; остальные можно архивировать", ErrInvalidInput)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM products WHERE id = ANY($1::bigint[])`, ids)
	if err != nil {
		return 0, fmt.Errorf("delete draft products: %w", err)
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return 0, fmt.Errorf("delete draft products: expected %d rows, deleted %d", len(ids), tag.RowsAffected())
	}
	if err = insertAudit(ctx, tx, actor, "product.drafts.delete", "product", "bulk", map[string]any{"productIds": ids}, nil); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (repository *PostgresRepository) UpdateProduct(
	ctx context.Context,
	actor Actor,
	id int64,
	update ProductUpdate,
) (Product, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return Product{}, ErrForbidden
	}
	if err := ValidateProductUpdate(actor, update); err != nil {
		return Product{}, err
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return Product{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkEditorRevision(ctx, tx, actor.EditorRevision, id, false); err != nil {
		return Product{}, err
	}
	if err := updateProductTx(ctx, tx, actor, id, update, nil); err != nil {
		return Product{}, err
	}
	if err := commitEditorRevision(ctx, tx, actor.EditorRevision); err != nil {
		return Product{}, err
	}
	return repository.productByID(ctx, id)
}

func updateProductTx(ctx context.Context, tx pgx.Tx, actor Actor, id int64, update ProductUpdate, ids map[int64]int64) error {
	before, err := productAuditData(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := validateManagerAttributes(ctx, tx, actor, update.Attributes); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE products SET name = COALESCE($2, name), latin_name = COALESCE($3, latin_name),
			short_description = COALESCE($4, short_description),
			description = COALESCE($5, description),
			care_instructions = COALESCE($6, care_instructions),
			status = COALESCE($7, status), is_featured = COALESCE($8, is_featured <> 0)::int,
			updated_at = CURRENT_TIMESTAMP WHERE id = $1
	`, id, update.Name, update.LatinName, update.ShortDescription, update.Description,
		update.CareInstructions, update.Status, update.Featured)
	if err != nil {
		return fmt.Errorf("update product: %w", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE products SET
			catalog_section = COALESCE(NULLIF($2, ''), catalog_section),
			plant_kind = CASE WHEN $3::text IS NULL THEN plant_kind ELSE NULLIF($3, '') END,
			light_level = CASE WHEN $4::text IS NULL THEN light_level ELSE NULLIF($4, '') END,
			watering = CASE WHEN $5::text IS NULL THEN watering ELSE NULLIF($5, '') END,
			height_class = CASE WHEN $6::text IS NULL THEN height_class ELSE NULLIF($6, '') END,
			care_level = CASE WHEN $7::text IS NULL THEN care_level ELSE NULLIF($7, '') END,
			placement = CASE WHEN $8::text IS NULL THEN placement ELSE NULLIF($8, '') END,
			pet_safety = CASE WHEN $9::text IS NULL THEN pet_safety ELSE NULLIF($9, '') END,
			growth_habit = CASE WHEN $10::text IS NULL THEN growth_habit ELSE NULLIF($10, '') END,
			category_id = CASE WHEN $12 THEN NULL ELSE COALESCE($11, category_id) END,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, id, update.CatalogSection, update.PlantKind, update.LightLevel, update.Watering,
		update.HeightClass, update.CareLevel, update.Placement, update.PetSafety,
		update.GrowthHabit, update.CategoryID, update.ClearCategory)
	if err != nil {
		return fmt.Errorf("update product attributes: %w", err)
	}
	_, err = tx.Exec(ctx, `UPDATE products SET plant_passport=COALESCE($2, plant_passport), important_warnings=COALESCE($3, important_warnings), updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id, update.Passport, update.ImportantWarnings)
	if err != nil {
		return fmt.Errorf("update plant passport: %w", err)
	}
	if err := saveProductAttributes(ctx, tx, id, update.Attributes); err != nil {
		return err
	}
	if err := applyVariantEdits(ctx, tx, actor, id, update.Variants, ids); err != nil {
		return err
	}
	for _, edit := range update.Variants {
		if edit.Remove {
			if _, err := tx.Exec(ctx, `UPDATE products SET status='draft',updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND status='published' AND NOT EXISTS(SELECT 1 FROM product_variants WHERE product_id=$1 AND is_active<>0 AND archived_at IS NULL)`, id); err != nil {
				return err
			}
			break
		}
	}
	if update.Status != nil && *update.Status == "published" || update.CategoryID != nil || update.ClearCategory || update.Attributes != nil {
		var status string
		if err := tx.QueryRow(ctx, "SELECT status FROM products WHERE id=$1", id).Scan(&status); err != nil {
			return err
		}
		if status == "published" {
			var hasCategory bool
			if err := tx.QueryRow(ctx, "SELECT category_id IS NOT NULL FROM products WHERE id=$1", id).Scan(&hasCategory); err != nil {
				return err
			}
			if !hasCategory {
				return fmt.Errorf("%w: выберите корректную категорию", ErrInvalidInput)
			}
			if err := validateRequiredAttributes(ctx, tx, id); err != nil {
				return err
			}
			if err := validatePublishedSizes(ctx, tx, id); err != nil {
				return err
			}
		}
	}
	after, err := productAuditData(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, actor, "product.update", "product", fmt.Sprint(id), before, after); err != nil {
		return err
	}
	return nil
}

func (repository *PostgresRepository) CatalogMediaHealth(ctx context.Context) (MediaHealth, error) {
	var result MediaHealth
	err := repository.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM product_media)::int,
			(SELECT COUNT(*) FROM product_media WHERE object_key ~ '^https?://')::int,
			(SELECT COUNT(*) FROM product_media pm JOIN media_mirror mm ON mm.source_url=pm.object_key WHERE mm.card_url IS NOT NULL AND mm.large_url IS NOT NULL)::int,
			(SELECT COUNT(*) FROM product_media pm LEFT JOIN media_mirror mm ON mm.source_url=pm.object_key WHERE pm.object_key ~ '^https?://' AND (mm.source_url IS NULL OR mm.card_url IS NULL OR mm.large_url IS NULL) AND COALESCE(mm.attempts,0)<5)::int,
			(SELECT COUNT(*) FROM product_media pm JOIN media_mirror mm ON mm.source_url=pm.object_key WHERE pm.object_key ~ '^https?://' AND (mm.card_url IS NULL OR mm.large_url IS NULL) AND mm.attempts>=5)::int,
			(SELECT COUNT(*) FROM products p WHERE NOT EXISTS(SELECT 1 FROM product_media pm WHERE pm.product_id=p.id))::int,
			(SELECT COUNT(*) FROM media_mirror mm WHERE NOT EXISTS(SELECT 1 FROM product_media pm WHERE pm.object_key=mm.source_url))::int
	`).Scan(&result.References, &result.External, &result.Mirrored, &result.Pending, &result.Exhausted, &result.ProductsWithoutMedia, &result.OrphanMappings)
	if err != nil {
		return MediaHealth{}, fmt.Errorf("catalog media health: %w", err)
	}
	return result, nil
}

func (repository *PostgresRepository) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT c.id, c.parent_id, c.name, c.slug, c.sort_order,
			(SELECT COUNT(*) FROM products p WHERE p.category_id=c.id)::int
		FROM categories c WHERE c.active=1 ORDER BY c.sort_order,c.name
	`)
	if err != nil {
		return nil, fmt.Errorf("query admin categories: %w", err)
	}
	defer rows.Close()
	result := make([]Category, 0)
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.ParentID, &c.Name, &c.Slug, &c.SortOrder, &c.ProductsCount); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// ListCategoryAttributes returns the effective category schema. Definitions
// on the nearest category override the same code inherited from an ancestor.
func (repository *PostgresRepository) ListCategoryAttributes(ctx context.Context, categoryID int64) ([]CategoryAttribute, error) {
	items, err := repository.EffectiveCategoryAttributes(ctx, categoryID)
	if err != nil {
		return nil, err
	}
	result := make([]CategoryAttribute, 0, len(items))
	for _, definition := range items {
		if !definition.Active || definition.Excluded {
			continue
		}
		options := make([]string, 0, len(definition.Options))
		optionLabels := make(map[string]string, len(definition.Options))
		for _, option := range definition.Options {
			if option.Active {
				options = append(options, option.Code)
				optionLabels[option.Code] = option.Label
			}
		}
		result = append(result, CategoryAttribute{
			Code: definition.Code, Name: definition.Name, DataType: definition.DataType,
			Unit: definition.Unit, Options: options, OptionLabels: optionLabels, Audience: definition.Audience, Scope: definition.Scope,
			Required: definition.Required, Filterable: definition.Filterable,
			ShowOnPDP: definition.ShowOnPDP, KeyCharacteristic: definition.KeyCharacteristic, Badge: definition.Badge, SortOrder: definition.SortOrder,
		})
	}
	return result, nil
}

func (repository *PostgresRepository) CreateCategory(ctx context.Context, actor Actor, input CategoryCreate) (Category, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return Category{}, ErrForbidden
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Slug = strings.TrimSpace(input.Slug)
	var id int64
	err := repository.pool.QueryRow(ctx, `
		INSERT INTO categories(parent_id,name,slug,sort_order) VALUES($1,$2,$3,$4) RETURNING id
	`, input.ParentID, input.Name, input.Slug, input.SortOrder).Scan(&id)
	if err != nil {
		return Category{}, fmt.Errorf("create category: %w", err)
	}
	return repository.categoryByID(ctx, id)
}

func (repository *PostgresRepository) UpdateCategory(ctx context.Context, actor Actor, id int64, input CategoryUpdate) (Category, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return Category{}, ErrForbidden
	}
	_, err := repository.pool.Exec(ctx, `
		UPDATE categories SET name=COALESCE(NULLIF(TRIM($2),''),name),
			slug=COALESCE(NULLIF(TRIM($3),''),slug),sort_order=COALESCE($4,sort_order),updated_at=NOW()
		WHERE id=$1
	`, id, input.Name, input.Slug, input.SortOrder)
	if err != nil {
		return Category{}, fmt.Errorf("update category: %w", err)
	}
	return repository.categoryByID(ctx, id)
}

func (repository *PostgresRepository) DeleteCategory(ctx context.Context, actor Actor, id int64) error {
	if actor.Role != RoleOwner {
		return ErrForbidden
	}
	var children, products int
	if err := repository.pool.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM categories WHERE parent_id=$1)::int,
			(SELECT COUNT(*) FROM products WHERE category_id=$1)::int
	`, id).Scan(&children, &products); err != nil {
		return err
	}
	if children > 0 || products > 0 {
		return ErrCategoryNotEmpty
	}
	command, err := repository.pool.Exec(ctx, "DELETE FROM categories WHERE id=$1", id)
	if err != nil {
		return fmt.Errorf("delete category: %w", err)
	}
	if command.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (repository *PostgresRepository) categoryByID(ctx context.Context, id int64) (Category, error) {
	var c Category
	err := repository.pool.QueryRow(ctx, `
		SELECT c.id,c.parent_id,c.name,c.slug,c.sort_order,
			(SELECT COUNT(*) FROM products WHERE category_id=c.id)::int
		FROM categories c WHERE c.id=$1
	`, id).Scan(&c.ID, &c.ParentID, &c.Name, &c.Slug, &c.SortOrder, &c.ProductsCount)
	return c, err
}

func (repository *PostgresRepository) productByID(ctx context.Context, id int64) (Product, error) {
	products, err := repository.ListEditorProducts(ctx, id)
	if err != nil {
		return Product{}, err
	}
	for _, product := range products {
		if product.ID == id {
			return product, nil
		}
	}
	return Product{}, pgx.ErrNoRows
}

func insertAudit(ctx context.Context, executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, actor Actor, action, entityType, entityID string, before, after any) error {
	beforeJSON, _ := json.Marshal(before)
	afterJSON, _ := json.Marshal(after)
	_, err := executor.Exec(ctx, `
		INSERT INTO admin_audit_log(
			actor_customer_id, actor_role, action, entity_type, entity_id, before_data, after_data
		) VALUES (NULLIF($1::bigint,0), $2, $3, $4, $5, $6, $7)
	`, actor.CustomerID, actor.Role, action, entityType, entityID, beforeJSON, afterJSON)
	if err != nil {
		return fmt.Errorf("write admin audit: %w", err)
	}
	return nil
}

func productAuditData(ctx context.Context, query interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int64) (map[string]any, error) {
	var value map[string]any
	err := query.QueryRow(ctx, `
		SELECT jsonb_build_object(
			'name', p.name, 'description', p.description, 'status', p.status,
			'featured', p.is_featured, 'catalogSection', p.catalog_section,
			'plantKind', p.plant_kind, 'lightLevel', p.light_level,
			'watering', p.watering, 'heightClass', p.height_class,
			'careLevel', p.care_level, 'placement', p.placement,
			'petSafety', p.pet_safety, 'growthHabit', p.growth_habit,
			'priceMinor', pv.base_price_minor,
			'variantLabel', pv.label, 'wholesaleMinQty', pv.wholesale_min_qty
		) FROM products p LEFT JOIN LATERAL (
			SELECT * FROM product_variants WHERE product_id = p.id ORDER BY is_active DESC, id LIMIT 1
		) pv ON TRUE WHERE p.id = $1
	`, id).Scan(&value)
	return value, err
}

// SetDeliveryFee finishes an order the shop could not price itself: no box
// dimensions, CDEK unavailable, or a customer asking whether the plants fit
// into one box. Once the manager names the price the order becomes payable
// like any other, and the customer is told.
func (repository *PostgresRepository) SetDeliveryFee(
	ctx context.Context,
	actor Actor,
	id int64,
	fee float64,
) (Order, error) {
	if !Can(actor.Role, PermissionOrdersEdit) {
		return Order{}, ErrForbidden
	}
	if fee < 0 || fee > 100000 {
		return Order{}, fmt.Errorf("стоимость доставки вне разумных пределов")
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return Order{}, fmt.Errorf("begin delivery fee update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var before map[string]any
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object('deliveryFee', delivery_fee, 'pending', delivery_fee_pending)
		FROM orders WHERE id = $1 FOR UPDATE
	`, id).Scan(&before); err != nil {
		return Order{}, err
	}
	var packingActive bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM order_packing_workflows WHERE order_id=$1 AND state NOT IN ('cancelled','stale')) OR EXISTS(SELECT 1 FROM orders WHERE id=$1 AND (delivery_method='yandex' OR status='waiting_stock'))`, id).Scan(&packingActive); err != nil {
		return Order{}, err
	}
	if packingActive {
		return Order{}, fmt.Errorf("упаковка уже подтверждена; доставка зафиксирована")
	}
	// Preserve the payment contract of historical shop-paid deliveries.
	// New orders collect only for plants; the carrier charges transport.
	if _, err := tx.Exec(ctx, `
		UPDATE orders
		SET delivery_fee = $2,
			delivery_fee_pending = 0,
			total = subtotal + CASE WHEN delivery_payee = 'shop' THEN $2 ELSE 0 END
		WHERE id = $1
	`, id, fee); err != nil {
		return Order{}, fmt.Errorf("update delivery fee: %w", err)
	}
	var after map[string]any
	if err := tx.QueryRow(ctx, `
		SELECT jsonb_build_object('deliveryFee', delivery_fee, 'pending', delivery_fee_pending)
		FROM orders WHERE id = $1
	`, id).Scan(&after); err != nil {
		return Order{}, err
	}
	if err := insertAudit(
		ctx, tx, actor, "order.delivery_fee.set", "order", fmt.Sprint(id), before, after,
	); err != nil {
		return Order{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Order{}, fmt.Errorf("commit delivery fee: %w", err)
	}
	if repository.notifier != nil {
		var customerID *int64
		var orderNumber string
		var paymentStatus string
		if err := repository.pool.QueryRow(ctx,
			"SELECT customer_id, order_number, payment_status FROM orders WHERE id = $1", id,
		).Scan(&customerID, &orderNumber, &paymentStatus); err == nil && customerID != nil {
			// Only someone who still owes money needs to hear about it.
			if paymentStatus == "pending" {
				_ = repository.notifier.NotifyOrderStatus(
					ctx, *customerID, orderNumber, "delivery_priced",
				)
			}
		}
	}
	return currentAdminOrder(ctx, repository, id)
}

// queueStatusLetter writes the letter about a status change into the outbox.
// Statuses the customer does not need to hear about produce nothing.
func (repository *PostgresRepository) queueStatusLetter(
	ctx context.Context,
	orderID int64,
	status string,
) error {
	var letter mail.OrderLetter
	var email string
	if err := repository.pool.QueryRow(ctx, `
		SELECT o.order_number, COALESCE(c.full_name,''), COALESCE(o.email, ''), o.delivery_method,
			o.address, COALESCE(o.cdek_track_number, ''),COALESCE((SELECT tracking FROM yandex_express WHERE order_id=o.id),'')
		FROM orders o LEFT JOIN customers c ON c.id=o.customer_id WHERE o.id = $1
	`, orderID).Scan(
		&letter.Number, &letter.CustomerName, &email,
		&letter.Delivery, &letter.Address, &letter.TrackNumber, &letter.ExpressTracking,
	); err != nil {
		return err
	}
	if email == "" {
		return nil
	}
	message, worth := mail.StatusChange(letter, status)
	if !worth {
		return nil
	}
	_, err := repository.pool.Exec(ctx, `
		INSERT INTO outbox (recipient, subject, body) VALUES ($1, $2, $3)
	`, email, message.Subject, message.Body)
	return err
}

// AdminCollection is a hand-made set as the panel edits it.
type AdminCollection struct {
	ID       int64   `json:"id"`
	Slug     string  `json:"slug"`
	Title    string  `json:"title"`
	Note     string  `json:"note"`
	Active   bool    `json:"active"`
	Products []int64 `json:"products"`
}

func (repository *PostgresRepository) ListAdminCollections(
	ctx context.Context,
) ([]AdminCollection, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT c.id, c.slug, c.title, c.note, c.is_active = 1,
			COALESCE((
				SELECT ARRAY_AGG(cp.product_id ORDER BY cp.sort_order, cp.product_id)
				FROM collection_products cp WHERE cp.collection_id = c.id
			), ARRAY[]::BIGINT[])
		FROM collections c
		ORDER BY c.sort_order, c.id
	`)
	if err != nil {
		return nil, fmt.Errorf("query collections: %w", err)
	}
	defer rows.Close()
	result := make([]AdminCollection, 0)
	for rows.Next() {
		var item AdminCollection
		if err := rows.Scan(
			&item.ID, &item.Slug, &item.Title, &item.Note, &item.Active, &item.Products,
		); err != nil {
			return nil, fmt.Errorf("scan collection: %w", err)
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// SetCollectionProducts replaces the contents of a collection outright. The
// panel always sends the whole list, so a product removed there disappears
// here — merging would leave ghosts nobody could delete.
func (repository *PostgresRepository) SetCollectionProducts(
	ctx context.Context,
	actor Actor,
	collectionID int64,
	productIDs []int64,
) error {
	if !Can(actor.Role, PermissionProductsEdit) {
		return ErrForbidden
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		"DELETE FROM collection_products WHERE collection_id = $1", collectionID,
	); err != nil {
		return fmt.Errorf("clear collection: %w", err)
	}
	for index, productID := range productIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO collection_products (collection_id, product_id, sort_order)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`, collectionID, productID, index); err != nil {
			return fmt.Errorf("fill collection: %w", err)
		}
	}
	if err := insertAudit(
		ctx, tx, actor, "collection.products.set", "collection",
		fmt.Sprint(collectionID), nil, map[string]any{"count": len(productIDs)},
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
