package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/ordersale"
	"github.com/avpavlo8/ficusin-store/backend/internal/orderworkflow"
	"github.com/jackc/pgx/v5"
)

// Balance is the money position of one mutable order. Paid and refunded are
// deliberately separate facts: an order may have several successful card
// charges, partial refunds and a later top-up.
type Balance struct {
	Total         float64        `json:"total"`
	Paid          float64        `json:"paid"`
	Refunded      float64        `json:"refunded"`
	NetPaid       float64        `json:"netPaid"`
	Due           float64        `json:"due"`
	Overpaid      float64        `json:"overpaid"`
	Ready         bool           `json:"ready"`
	PaymentStatus string         `json:"paymentStatus"`
	Issues        []Issue        `json:"issues"`
	FiscalTasks   []FiscalTask   `json:"fiscalTasks"`
	RefundOptions []RefundOption `json:"refundOptions"`
	Refunds       []RefundIssue  `json:"refunds"`
}

type orderMoneyState struct {
	id            int64
	number        string
	total         int64
	paid          int64
	refunded      int64
	feePending    bool
	hasPreorder   bool
	deliveryPayee string
	method        string
	status        string
	email         string
	phone         string
}

func cents(value float64) int64           { return money.Kopecks(value) }
func rublesFromCents(value int64) float64 { return money.Rubles(value) }

func balanceFromState(state orderMoneyState) Balance {
	total := state.total
	paid := state.paid
	refunded := state.refunded
	net := paid - refunded
	if net < 0 {
		net = 0
	}
	due := total - net
	overpaid := int64(0)
	if due < 0 {
		overpaid = -due
		due = 0
	}
	ready := !(state.feePending && state.deliveryPayee == "shop") && !state.hasPreorder && state.method == MethodOnline &&
		state.status != "waiting_stock" && state.status != "cancelled" && state.status != "completed"

	status := StatusPending
	switch {
	case state.status == "cancelled" && net == 0 && refunded > 0:
		status = "refunded"
	case state.status == "cancelled":
		status = StatusCancelled
	case state.method == MethodOnDelivery:
		status = StatusOnDelivery
	case state.method == MethodInvoice:
		status = StatusInvoice
	case total > 0 && due == 0 && overpaid == 0:
		status = StatusPaid
	case net > 0:
		status = "partially_paid"
	case refunded > 0 && total == 0:
		status = "refunded"
	default:
		status = StatusPending
	}
	return Balance{
		Total: rublesFromCents(total), Paid: rublesFromCents(paid), Refunded: rublesFromCents(refunded),
		NetPaid: rublesFromCents(net), Due: rublesFromCents(due), Overpaid: rublesFromCents(overpaid),
		Ready: ready, PaymentStatus: status,
	}
}

func (service *Service) moneyStateByOrderID(ctx context.Context, orderID int64) (orderMoneyState, error) {
	var state orderMoneyState
	err := service.pool.QueryRow(ctx, `
		SELECT o.id, o.order_number, ROUND((CASE WHEN o.delivery_payee='carrier' THEN o.subtotal ELSE o.total END)*100)::BIGINT,
			ROUND(COALESCE((SELECT SUM(p.amount) FROM payments p
				WHERE p.order_id=o.id AND p.status='paid'),0)*100)::BIGINT,
			ROUND(COALESCE((SELECT SUM(r.amount) FROM payment_refunds r
				WHERE r.order_id=o.id AND r.status='succeeded'),0)*100)::BIGINT,
			o.delivery_fee_pending=1, o.has_preorder=1, o.delivery_payee, o.payment_method, o.status,
			COALESCE(o.email,''), COALESCE(o.phone,'')
		FROM orders o WHERE o.id=$1
	`, orderID).Scan(
		&state.id, &state.number, &state.total, &state.paid, &state.refunded,
		&state.feePending, &state.hasPreorder, &state.deliveryPayee, &state.method, &state.status,
		&state.email, &state.phone,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return state, errors.New("заказ не найден")
	}
	if err != nil {
		return state, fmt.Errorf("load order payment balance: %w", err)
	}
	return state, nil
}

func (service *Service) moneyStateByOrderNumber(ctx context.Context, orderNumber string) (orderMoneyState, error) {
	var id int64
	if err := service.pool.QueryRow(ctx, `SELECT id FROM orders WHERE order_number=$1`, strings.TrimSpace(orderNumber)).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return orderMoneyState{}, errors.New("заказ не найден")
		}
		return orderMoneyState{}, err
	}
	return service.moneyStateByOrderID(ctx, id)
}

// checkOrderStock verifies the current Saby-derived stock snapshot immediately
// before issuing a payment link, including the order's own early stock hold.
func (service *Service) checkOrderStock(ctx context.Context, orderID int64) error {
	var unavailable int
	err := service.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM (
			SELECT oi.variant_id, SUM(oi.quantity) AS wanted,
				COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty+order_sale_owned_quantity($1,i.warehouse_id,i.variant_id),0))
					FROM order_sale_inventory i
					JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
					JOIN product_variants v ON v.id=i.variant_id
					JOIN products p ON p.id=v.product_id
					JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
					WHERE i.variant_id=oi.variant_id AND 'stock'=ANY(p.saby_fields)
						AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0) AS available
			FROM order_items oi WHERE oi.order_id=$1 AND oi.discount_return_id IS NULL GROUP BY oi.variant_id
		) stock WHERE stock.variant_id IS NULL OR stock.available < stock.wanted
	`, orderID).Scan(&unavailable)
	if err != nil {
		return fmt.Errorf("проверка наличия перед оплатой: %w", err)
	}
	if unavailable > 0 {
		return errors.New("части растений сейчас нет в наличии — менеджер свяжется с вами")
	}
	return nil
}

// checkOfferStock checks only plants in the shipment being paid for. Other
// unavailable positions in a mixed order must not block this payment.
func (service *Service) checkOfferStock(ctx context.Context, offerID int64) error {
	var unavailable int
	if err := service.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM (
			SELECT soi.variant_id, SUM(soi.quantity) AS wanted,
				COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty+order_sale_owned_quantity((SELECT order_id FROM shipment_offers WHERE id=$1),i.warehouse_id,i.variant_id),0))
					FROM order_sale_inventory i
					JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
					JOIN product_variants v ON v.id=i.variant_id
					JOIN products p ON p.id=v.product_id
					JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
					WHERE i.variant_id=soi.variant_id AND 'stock'=ANY(p.saby_fields)
						AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0) AS available
			FROM shipment_offer_items soi WHERE soi.shipment_offer_id=$1
			  AND NOT EXISTS (SELECT 1 FROM order_items oi WHERE oi.id=soi.order_item_id AND oi.discount_return_id IS NOT NULL)
			GROUP BY soi.variant_id
		) stock WHERE stock.variant_id IS NULL OR stock.available < stock.wanted
	`, offerID).Scan(&unavailable); err != nil {
		return fmt.Errorf("проверка наличия перед оплатой отправки: %w", err)
	}
	if unavailable > 0 {
		return errors.New("товар уже закончился: обновите предложение")
	}
	return nil
}

// Reconcile rebuilds the order payment status from immutable money facts.
// It is safe after a payment, refund, delivery change or composition edit.
func (service *Service) Reconcile(ctx context.Context, orderID int64) (Balance, error) {
	state, err := service.moneyStateByOrderID(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance := balanceFromState(state)
	if _, err := service.pool.Exec(ctx, `UPDATE orders SET payment_status=$2 WHERE id=$1`, orderID, balance.PaymentStatus); err != nil {
		return Balance{}, fmt.Errorf("reconcile order payment status: %w", err)
	}
	if err = orderworkflow.Refresh(ctx, service.pool, []int64{orderID}); err != nil {
		return Balance{}, err
	}
	balance.Issues, err = service.paymentIssues(ctx, orderID)
	if err != nil {
		return Balance{}, fmt.Errorf("load payment issues: %w", err)
	}
	balance.FiscalTasks, err = service.fiscalTasks(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance.RefundOptions, err = service.refundOptions(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance.Refunds, err = service.refundIssues(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	return balance, nil
}

func (service *Service) BalanceForOrder(ctx context.Context, orderID int64) (Balance, error) {
	state, err := service.moneyStateByOrderID(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance := balanceFromState(state)
	balance.Issues, err = service.paymentIssues(ctx, orderID)
	if err != nil {
		return Balance{}, fmt.Errorf("load payment issues: %w", err)
	}
	balance.FiscalTasks, err = service.fiscalTasks(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance.RefundOptions, err = service.refundOptions(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	balance.Refunds, err = service.refundIssues(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	return balance, nil
}

// StartOutstanding starts exactly the amount still owed, never the whole
// order again. It refuses to take money until all plants are available.
func (service *Service) StartOutstanding(ctx context.Context, orderNumber string) (string, Balance, error) {
	if !service.Configured() {
		return "", Balance{}, errors.New("оплата картой временно недоступна")
	}
	state, err := service.moneyStateByOrderNumber(ctx, orderNumber)
	if err != nil {
		return "", Balance{}, err
	}
	return service.startOrderPayment(ctx, state.id, false)
}

func (service *Service) startOrderPayment(ctx context.Context, orderID int64, replace bool) (string, Balance, error) {
	if !service.Configured() {
		return "", Balance{}, errors.New("оплата картой временно недоступна")
	}
	// Share the preparation lock with packaging confirmation. It serializes
	// concurrent link requests and prevents changing the amount during issuance.
	guard, err := service.lockOrderPreparation(ctx, orderID)
	if err != nil {
		return "", Balance{}, err
	}
	defer func() { _ = guard.Rollback(ctx) }()
	return service.startOutstandingLocked(ctx, guard, orderID, replace)
}

func (service *Service) startOutstandingLocked(ctx context.Context, guard pgx.Tx, orderID int64, replace bool) (string, Balance, error) {
	state, err := service.moneyStateByOrderID(ctx, orderID)
	if err != nil {
		return "", Balance{}, err
	}
	balance := balanceFromState(state)
	if state.method != MethodOnline {
		return "", balance, errors.New("для заказа выбран другой способ оплаты")
	}
	if state.status == "waiting_stock" {
		return "", balance, errors.New("заказ ожидает поступления")
	}
	if state.status == "cancelled" || state.status == "completed" {
		return "", balance, errors.New("этот заказ уже закрыт")
	}
	if state.hasPreorder {
		return "", balance, errors.New("сначала подтвердите наличие растений в составе заказа")
	}
	pending, err := ordersale.RevisionPending(ctx, guard, orderID)
	if err != nil {
		return "", balance, err
	}
	if pending {
		return "", balance, errors.New("ссылка на оплату будет доступна после подтверждения нового состава заказа в СБИС")
	}
	if state.feePending && state.deliveryPayee == "shop" {
		return "", balance, errors.New("сначала рассчитайте и подтвердите стоимость доставки")
	}
	if err := service.checkOrderStock(ctx, state.id); err != nil {
		return "", balance, err
	}
	if cents(balance.Due) <= 0 {
		return "", balance, errors.New("заказ уже полностью оплачен")
	}

	if replace {
		if err := service.supersedePendingLocked(ctx, guard, orderID); err != nil {
			return "", balance, err
		}
	}

	// A changed order must never keep a live link for an obsolete amount.
	var pendingID int64
	var pendingAmount float64
	var pendingURL string
	err = service.pool.QueryRow(ctx, `
		SELECT id, amount::DOUBLE PRECISION, confirmation_url FROM payments
		WHERE order_id=$1 AND status='pending' ORDER BY id DESC LIMIT 1
	`, state.id).Scan(&pendingID, &pendingAmount, &pendingURL)
	if err == nil {
		if cents(pendingAmount) == cents(balance.Due) {
			if pendingURL != "" {
				return pendingURL, balance, nil
			}
			recoveredURL, recoverErr := service.RecoverUnknown(ctx, pendingID)
			return recoveredURL, balance, recoverErr
		}
		if cancelErr := service.CancelPending(ctx, state.id); cancelErr != nil {
			return "", balance, fmt.Errorf("не удалось закрыть прежнюю ссылку на оплату: %w", cancelErr)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", balance, fmt.Errorf("load pending payment: %w", err)
	}

	fiscalItems := []integration.PaymentItem{{Name: "Оплата по заказу " + state.number, Price: balance.Due, Quantity: 1}}
	if fiscal, ok := service.provider.(interface{ RefundUsesReceipt() bool }); ok && fiscal.RefundUsesReceipt() {
		if cents(balance.NetPaid) != 0 {
			return "", balance, errors.New("для доплаты с чеком ЮKassa требуется точный состав новых оплачиваемых позиций; используйте отдельную отправку с точными позициями")
		}
		fiscalItems, err = service.orderItems(ctx, state.id)
		if err != nil {
			return "", balance, err
		}
		var fee float64
		var payee string
		if err = service.pool.QueryRow(ctx, `SELECT delivery_fee::double precision,delivery_payee FROM orders WHERE id=$1`, state.id).Scan(&fee, &payee); err != nil {
			return "", balance, err
		}
		if payee == "shop" && fee > 0 {
			fiscalItems = append(fiscalItems, integration.PaymentItem{Name: "Доставка", Price: fee, Quantity: 1, Subject: "service"})
		}
	}
	key, err := idempotenceKey()
	if err != nil {
		return "", balance, err
	}
	var paymentID int64
	if err := service.pool.QueryRow(ctx, `
		INSERT INTO payments(order_id,idempotence_key,amount,status)
		VALUES($1,$2,$3,'pending') RETURNING id
	`, state.id, key, balance.Due).Scan(&paymentID); err != nil {
		return "", balance, fmt.Errorf("create outstanding payment: %w", err)
	}
	created, err := service.attemptPaymentCreation(ctx, paymentID, integration.PaymentRequest{
		IdempotenceKey: key,
		Amount:         balance.Due,
		Description:    "Оплата заказа " + state.number + " — Фикусин",
		ReturnURL:      service.returnURL + "/?paid=" + state.number,
		Email:          state.email, Phone: state.phone,
		// The outstanding balance includes delivery when the shop collects it.
		Items: fiscalItems,
	})
	if err != nil {
		return "", balance, err
	}
	return created.ConfirmationURL, balance, nil
}

func (service *Service) StartOutstandingForOrderID(ctx context.Context, orderID int64) (string, Balance, error) {
	return service.startOrderPayment(ctx, orderID, false)
}

func (service *Service) RenewOutstandingForOrderID(ctx context.Context, orderID int64) (string, Balance, error) {
	return service.startOrderPayment(ctx, orderID, true)
}

// StartShipmentOffer charges one immutable shipment, not the mutable balance
// of its parent order. Shop-paid delivery is included in the receipt.
func (service *Service) StartShipmentOffer(ctx context.Context, token string, customerID int64) (string, error) {
	if !service.Configured() {
		return "", errors.New("оплата картой временно недоступна")
	}
	token = strings.TrimSpace(token)
	var offerID, orderID int64
	var number, email, phone, status, orderStatus, addressSnapshot, address string
	var amount float64
	var expires time.Time
	var offerRevision, revision int
	var deliveryPayee string
	err := service.pool.QueryRow(ctx, `SELECT so.id,o.id,o.order_number,COALESCE(o.email,''),o.phone,so.status,o.status,(CASE WHEN so.delivery_payee='carrier' THEN so.subtotal ELSE so.total END)::DOUBLE PRECISION,so.delivery_payee,so.expires_at,so.address_snapshot,o.address,so.order_revision,o.shipment_revision FROM shipment_offers so JOIN orders o ON o.id=so.order_id WHERE so.public_token=$1 AND o.customer_id=$2`, token, customerID).Scan(&offerID, &orderID, &number, &email, &phone, &status, &orderStatus, &amount, &deliveryPayee, &expires, &addressSnapshot, &address, &offerRevision, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("предложение отправки не найдено")
	}
	if err != nil {
		return "", err
	}
	if orderStatus == "waiting_stock" || orderStatus == "cancelled" || orderStatus == "completed" || orderStatus == "shipped" {
		return "", errors.New("заказ закрыт — оплатить отправку нельзя")
	}
	if status == "paid" {
		return "", errors.New("эта отправка уже оплачена")
	}
	if status != "offered" && status != "payment_pending" {
		return "", errors.New("ссылка на эту отправку недействительна")
	}
	if !expires.After(time.Now()) {
		_, _ = service.pool.Exec(ctx, `UPDATE shipment_offers SET status='expired',updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND status='offered'`, offerID)
		return "", errors.New("срок предложения истёк")
	}
	if offerRevision != revision || addressSnapshot != address {
		_, _ = service.pool.Exec(ctx, `UPDATE shipment_offers SET status='stale',updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND status='offered'`, offerID)
		return "", errors.New("заказ изменился — менеджер подготовит новое предложение")
	}
	// Recheck before returning an existing provider link as well as before
	// creating a new one: without reservations stock can change at any time.
	if err := service.checkOfferStock(ctx, offerID); err != nil {
		return "", err
	}
	var paymentID int64
	var key, existingURL string
	var existingAmount float64
	err = service.pool.QueryRow(ctx, `SELECT id,idempotence_key,confirmation_url,amount::DOUBLE PRECISION FROM payments WHERE shipment_offer_id=$1 AND status='pending' ORDER BY id DESC LIMIT 1`, offerID).Scan(&paymentID, &key, &existingURL, &existingAmount)
	if err == nil {
		if cents(existingAmount) != cents(amount) {
			return "", errors.New("сумма предложения изменилась при открытой оплате")
		}
		if existingURL != "" {
			return existingURL, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	items := []integration.PaymentItem{}
	rows, err := service.pool.Query(ctx, `SELECT product_name,unit_price::DOUBLE PRECISION,quantity FROM shipment_offer_items WHERE shipment_offer_id=$1 ORDER BY id`, offerID)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var item integration.PaymentItem
		if err := rows.Scan(&item.Name, &item.Price, &item.Quantity); err != nil {
			rows.Close()
			return "", err
		}
		items = append(items, item)
	}
	rows.Close()
	if deliveryPayee == "shop" {
		var fee float64
		if err := service.pool.QueryRow(ctx, `SELECT delivery_fee::DOUBLE PRECISION FROM shipment_offers WHERE id=$1`, offerID).Scan(&fee); err != nil {
			return "", err
		}
		if fee > 0 {
			items = append(items, integration.PaymentItem{Name: "Доставка", Subject: "service", Price: fee, Quantity: 1})
		}
	}
	if paymentID == 0 {
		key, err = idempotenceKey()
		if err != nil {
			return "", err
		}
		paymentID, err = service.reserveOfferAndCreatePayment(ctx, offerID, orderID, key, amount)
		if err != nil {
			return "", err
		}
	}
	created, err := service.attemptPaymentCreation(ctx, paymentID, integration.PaymentRequest{IdempotenceKey: key, Amount: amount, Description: "Оплата отправки по заказу " + number + " — Фикусин", ReturnURL: service.returnURL + "/account/orders/" + number, Email: email, Phone: phone, Items: items})
	if err != nil {
		return "", err
	}
	return created.ConfirmationURL, nil
}

func (service *Service) reserveOfferAndCreatePayment(ctx context.Context, offerID, orderID int64, key string, amount float64) (int64, error) {
	tx, err := service.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var orderStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&orderStatus); err != nil {
		return 0, err
	}
	if orderStatus == "waiting_stock" || orderStatus == "cancelled" || orderStatus == "completed" || orderStatus == "shipped" {
		return 0, errors.New("заказ закрыт — оплатить отправку нельзя")
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM shipment_offers WHERE id=$1 FOR UPDATE`, offerID).Scan(&status); err != nil {
		return 0, err
	}
	if status != "offered" {
		return 0, errors.New("предложение уже обрабатывается")
	}
	// Require fresh availability including the parent order's own early hold;
	// the offer does not create a second reservation for those same plants.
	var unavailable int
	err = tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM (
			SELECT soi.variant_id, SUM(soi.quantity) AS wanted,
				COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty+order_sale_owned_quantity($2,i.warehouse_id,i.variant_id),0))
					FROM order_sale_inventory i
					JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
					JOIN product_variants v ON v.id=i.variant_id
					JOIN products p ON p.id=v.product_id
					JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
					WHERE i.variant_id=soi.variant_id AND 'stock'=ANY(p.saby_fields)
						AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0) AS available
			FROM shipment_offer_items soi WHERE soi.shipment_offer_id=$1
			  AND NOT EXISTS (SELECT 1 FROM order_items oi WHERE oi.id=soi.order_item_id AND oi.discount_return_id IS NOT NULL)
			GROUP BY soi.variant_id
		) stock WHERE stock.variant_id IS NULL OR stock.available < stock.wanted
	`, offerID, orderID).Scan(&unavailable)
	if err != nil {
		return 0, err
	}
	if unavailable > 0 {
		return 0, errors.New("товар уже закончился: обновите предложение")
	}
	var paymentID int64
	err = tx.QueryRow(ctx, `INSERT INTO payments(order_id,shipment_offer_id,idempotence_key,amount,status)
		VALUES($1,$2,$3,$4,'pending') ON CONFLICT (order_id) WHERE status='pending' DO NOTHING RETURNING id`,
		orderID, offerID, key, amount).Scan(&paymentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errors.New("по заказу уже открыта другая оплата")
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE shipment_offers SET status='payment_pending',checkout_locked_until=CURRENT_TIMESTAMP+INTERVAL '15 minutes',updated_at=CURRENT_TIMESTAMP WHERE id=$1`, offerID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return paymentID, nil
}

// SyncOutstanding is the webhook path for mutable orders. One successful
// top-up no longer means the entire order is paid: after recording the charge
// we recompute the balance from all payments and refunds.
func (service *Service) SyncOutstanding(ctx context.Context, providerPaymentID string) error {
	if !service.Configured() {
		return errors.New("оплата не настроена")
	}
	payment, err := service.provider.FetchPayment(ctx, providerPaymentID)
	if err != nil {
		return err
	}
	if payment.ID != providerPaymentID {
		return errors.New("ответ ЮKassa не соответствует платежу")
	}
	var paymentRowID, orderID int64
	var shipmentOfferID *int64
	var expected float64
	var localStatus string
	if err := service.pool.QueryRow(ctx, `
		SELECT id,order_id,shipment_offer_id,amount::DOUBLE PRECISION,status FROM payments WHERE provider_payment_id=$1
	`, providerPaymentID).Scan(&paymentRowID, &orderID, &shipmentOfferID, &expected, &localStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var adopted bool
			paymentRowID, orderID, shipmentOfferID, expected, adopted, err = service.adoptUnknownFromMetadata(ctx, payment)
			if err != nil {
				return fmt.Errorf("adopt unknown payment: %w", err)
			}
			if !adopted {
				safePaymentID := strings.ReplaceAll(providerPaymentID, "\n", "")
				safePaymentID = strings.ReplaceAll(safePaymentID, "\r", "")
				service.logger.Warn("unknown payment notified", "payment_id", safePaymentID)
				return nil
			}
			localStatus = StatusPending
		} else {
			return fmt.Errorf("load payment: %w", err)
		}
	}
	operation, err := service.lockPaymentOperation(ctx, paymentRowID)
	if err != nil {
		return err
	}
	defer func() { _ = operation.Rollback(ctx) }()
	// Fetch and inspect again after acquiring the lock: a manager may have
	// retired the link while the first provider lookup was in flight.
	if err := operation.QueryRow(ctx, `SELECT order_id,shipment_offer_id,amount::DOUBLE PRECISION,status FROM payments WHERE id=$1`, paymentRowID).Scan(&orderID, &shipmentOfferID, &expected, &localStatus); err != nil {
		return err
	}
	payment, err = service.provider.FetchPayment(ctx, providerPaymentID)
	if err != nil {
		return err
	}
	if payment.ID != providerPaymentID {
		return errors.New("ответ ЮKassa не соответствует платежу")
	}
	if payment.Status == "waiting_for_capture" {
		if err := service.resolveAuthorization(ctx, payment, paymentRowID, orderID, shipmentOfferID, expected, localStatus); err != nil {
			return err
		}
		payment, err = service.provider.FetchPayment(ctx, providerPaymentID)
		if err != nil {
			return err
		}
		if payment.ID != providerPaymentID {
			return errors.New("ответ ЮKassa не соответствует платежу")
		}
		// The provider may still be processing the idempotent capture/cancel.
		// Keep the local row pending so the worker checks it again.
		if payment.Status == "waiting_for_capture" {
			_, _ = service.pool.Exec(ctx, `UPDATE payments SET updated_at=CURRENT_TIMESTAMP WHERE id=$1`, paymentRowID)
			return nil
		}
	}
	if localStatus == StatusSuperseded && payment.Status == StatusPending {
		_, _ = service.pool.Exec(ctx, `UPDATE payments SET updated_at=CURRENT_TIMESTAMP WHERE id=$1`, paymentRowID)
		return nil
	}
	paid := payment.Paid && payment.Status == "succeeded" && cents(payment.Amount) == cents(expected)
	verifiedTest := payment.Test
	if cents(payment.Amount) != cents(expected) {
		verifiedTest = nil
	}
	status := payment.Status
	var paidAt any
	if paid {
		status = StatusPaid
		paidAt = time.Now()
	}
	if _, err := service.pool.Exec(ctx, `
		UPDATE payments SET status=$2,paid_at=$3,updated_at=CURRENT_TIMESTAMP,
		 provider_test=COALESCE($4,provider_test),
		 provider_test_source=CASE WHEN $4::boolean IS NOT NULL THEN 'yookassa' ELSE provider_test_source END
		WHERE id=$1
	`, paymentRowID, status, paidAt, verifiedTest); err != nil {
		return fmt.Errorf("update payment: %w", err)
	}
	if shipmentOfferID != nil {
		if paid {
			_, err = service.pool.Exec(ctx, `UPDATE shipment_offers SET status='paid',checkout_locked_until=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND status IN ('offered','payment_pending')`, *shipmentOfferID)
		} else if status == "canceled" || status == "cancelled" {
			_, err = service.pool.Exec(ctx, `UPDATE shipment_offers SET status=CASE WHEN status='stale' THEN 'stale' WHEN expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'offered' END,checkout_locked_until=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, *shipmentOfferID)
		}
		if err != nil {
			return err
		}
	}
	if err := operation.Commit(ctx); err != nil {
		return err
	}
	_, err = service.Reconcile(ctx, orderID)
	return err
}

type refundablePayment struct {
	id         int64
	providerID string
	available  int64
}

func (service *Service) refundablePayments(ctx context.Context, orderID int64) ([]refundablePayment, error) {
	rows, err := service.pool.Query(ctx, `
		SELECT p.id,p.provider_payment_id,
			ROUND((p.amount-COALESCE((SELECT SUM(r.amount) FROM payment_refunds r
				WHERE r.payment_id=p.id AND r.status='succeeded'),0))*100)::BIGINT
		FROM payments p
		WHERE p.order_id=$1 AND p.status='paid' AND p.provider_payment_id<>''
		ORDER BY p.id DESC
	`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []refundablePayment{}
	for rows.Next() {
		var item refundablePayment
		if err := rows.Scan(&item.id, &item.providerID, &item.available); err != nil {
			return nil, err
		}
		if item.available > 0 {
			result = append(result, item)
		}
	}
	return result, rows.Err()
}

// RefundExcess is used after the manager edits an already paid order. It
// automatically returns only the overpayment; if the new total is larger,
// nothing is charged until a new link is explicitly opened.
func (service *Service) RefundExcess(ctx context.Context, orderID int64, reason string) (Balance, error) {
	balance, err := service.Reconcile(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	if cents(balance.Overpaid) <= 0 {
		return balance, nil
	}
	return service.RefundAmount(ctx, orderID, balance.Overpaid, reason)
}
