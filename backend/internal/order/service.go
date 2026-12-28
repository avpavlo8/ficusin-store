package order

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/avpavlo8/ficusin-store/backend/internal/consent"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/mail"
	"github.com/avpavlo8/ficusin-store/backend/internal/ordersale"
	"github.com/avpavlo8/ficusin-store/backend/internal/payment"
	"github.com/avpavlo8/ficusin-store/backend/internal/settings"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CDEK interface {
	GetOffices(context.Context, int) ([]integration.CDEKOffice, error)
	CalculatePVZ(context.Context, int, integration.Parcel) ([]integration.CDEKQuote, error)
	CalculateCourierPackages(context.Context, int, string, []integration.Parcel) ([]integration.CDEKQuote, error)
}

type Notifier interface {
	SendOrder(context.Context, integration.TelegramOrder) error
}

type checkoutSettings interface {
	settingsReader
	Value(key string) string
}

type Service struct {
	express      expressCarrier
	pool         *pgxpool.Pool
	cdek         CDEK
	settings     checkoutSettings
	logger       *slog.Logger
	shipmentWake func()
}

type CreateInput struct {
	Gift       *GiftReservation
	PromoCode  string
	Express    ExpressInput
	Customer   CustomerInput
	Delivery   string
	Items      []ItemInput
	CDEK       CDEKInput
	CustomerID *int64
	// Consent and OfferAccepted are independent explicit confirmations.
	Consent       bool
	OfferAccepted bool
	ClientIP      string
	UserAgent     string
	// PaymentMethod is what the customer chose at the checkout. Whether
	// they were allowed to choose it is decided before we get here.
	PaymentMethod string
	// WholesaleApproved gates the invoice option. It comes from the
	// customer's own record, never from the browser.
	WholesaleApproved bool
	// OnlinePaymentReady is false when the shop has no YooKassa keys.
	OnlinePaymentReady bool
}

type CustomerInput struct {
	Name    string
	Phone   string
	Email   string
	Address string
	Comment string
}

type ItemInput struct {
	ExpectedUnitPriceMinor *int64
	ID                     string
	Quantity               int
}

type CDEKInput struct {
	CityCode       int
	CityName       string
	OfficeCode     string
	Mode           string
	CourierAddress string
	// TariffCode is the option the customer picked at the checkout. The
	// price is still taken from CDEK's own answer, never from the browser;
	// this only says which of the offered tariffs to charge for. Zero means
	// "the cheapest one", which is what the checkout preselects.
	TariffCode int
}

type Created struct {
	GuestPaymentToken  string  `json:"guestPaymentToken,omitempty"`
	OrderNumber        string  `json:"orderNumber"`
	PaymentStatus      string  `json:"paymentStatus"`
	HasPreorder        bool    `json:"hasPreorder"`
	DeliveryFeePending bool    `json:"deliveryFeePending,omitempty"`
	Total              float64 `json:"-"`
}

type ValidationError struct {
	Message string
}

func (err *ValidationError) Error() string {
	return err.Message
}

func invalid(message string) error {
	return &ValidationError{Message: message}
}

// boolToInt matches how the rest of the schema stores flags: SMALLINT 0/1.
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

type purchasableItem struct {
	ID               string // immutable SKU snapshot
	ProductID        int64
	VariantID        int64
	DiscountReturnID *int64
	OriginalMinor    int64
	VariantLabel     string
	HeightCM         *int
	PotDiameterCM    *int
	Name             string
	PriceMinor       int64
	Quantity         int
	Parcel           integration.Parcel
	// Preorder means the shelf could not cover this line. The order still
	// goes through; the manager names the date.
	Preorder bool
}

// shippingBox builds the single box the order travels in from the boxes of
// its items. Quantity matters: three identical plants are three boxes side
// by side, not one.
func shippingBox(items []purchasableItem) (integration.Parcel, bool) {
	parcels := make([]integration.Parcel, 0, len(items))
	for _, item := range items {
		for count := 0; count < item.Quantity; count++ {
			parcels = append(parcels, item.Parcel)
		}
	}
	return integration.CombineParcels(parcels)
}

// mergeItems collapses repeated products into a single line. Without this a
// cart holding the same plant twice would be checked against stock twice
// with the smaller number each time, and would print two identical rows on
// the order.
func mergeItems(requested []ItemInput) []ItemInput {
	merged := make([]ItemInput, 0, len(requested))
	position := make(map[string]int, len(requested))
	for _, item := range requested {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if index, seen := position[id]; seen {
			merged[index].Quantity += item.Quantity
			continue
		}
		position[id] = len(merged)
		item.ID = id
		merged = append(merged, item)
	}
	return merged
}

func NewService(
	pool *pgxpool.Pool,
	cdek CDEK,
	shopSettings checkoutSettings,
	logger *slog.Logger,
) *Service {
	return &Service{
		express:  integration.NewExpress(),
		pool:     pool,
		cdek:     cdek,
		settings: shopSettings,
		logger:   logger,
	}
}

// WithShipmentWake nudges the durable shipping queue after a committed checkout.
// External API calls remain in the worker and cannot delay or fail checkout.
func (service *Service) WithShipmentWake(wake func()) *Service {
	service.shipmentWake = wake
	return service
}

func (service *Service) pickupPointAddress(ctx context.Context, destination CDEKInput) (string, string, error) {
	address := "Пункт выдачи СДЭК " + destination.OfficeCode
	city := strings.TrimSpace(destination.CityName)
	if service.cdek == nil {
		return address, city, nil
	}
	offices, err := service.cdek.GetOffices(ctx, destination.CityCode)
	if err != nil {
		service.logger.Error("cdek offices failed at checkout", "error", err)
		return address, city, nil
	}
	for _, office := range offices {
		if office.Code != destination.OfficeCode {
			continue
		}
		if office.Location.AddressFull != "" {
			address = office.Location.AddressFull
		} else if office.Location.Address != "" {
			address = office.Location.Address
		}
		if office.Location.City != "" {
			city = office.Location.City
		}
		return address, city, nil
	}
	return "", "", invalid("Выбранный пункт СДЭК больше недоступен")
}

func (service *Service) Create(ctx context.Context, input CreateInput) (Created, error) {
	if !input.Consent {
		return Created{}, invalid("Подтвердите согласие на обработку персональных данных")
	}
	if !input.OfferAccepted {
		return Created{}, invalid("Примите условия оферты")
	}
	if input.Delivery != "pickup" && input.Delivery != "cdek" && input.Delivery != "yandex" {
		return Created{}, invalid("Выберите доступный способ получения")
	}

	var courierAddress, shipmentPoint string
	if input.Delivery == "cdek" {
		switch input.CDEK.Mode {
		case "courier":
			if service.settings != nil {
				shipmentPoint = strings.TrimSpace(service.settings.Value(settings.CDEKSenderOffice))
			}
			if shipmentPoint == "" || service.cdek == nil {
				return Created{}, invalid("Курьерская доставка СДЭК временно недоступна")
			}
			courierAddress = strings.TrimSpace(input.CDEK.CourierAddress)
			city := strings.TrimSpace(input.CDEK.CityName)
			if length := utf8.RuneCountInString(city); input.CDEK.CityCode <= 0 || length == 0 || length > 250 || strings.ContainsFunc(city, unicode.IsControl) {
				return Created{}, invalid("Выберите город доставки СДЭК")
			}
			if length := utf8.RuneCountInString(courierAddress); length < 5 || length > 250 || strings.ContainsFunc(courierAddress, unicode.IsControl) {
				return Created{}, invalid("Укажите улицу и дом для курьера СДЭК")
			}
			if strings.TrimSpace(input.CDEK.OfficeCode) != "" {
				return Created{}, invalid("Выберите один способ доставки СДЭК")
			}
		case "", "pvz":
			if input.CDEK.CityCode <= 0 || strings.TrimSpace(input.CDEK.OfficeCode) == "" {
				return Created{}, invalid("Выберите город и пункт выдачи СДЭК")
			}
		default:
			return Created{}, invalid("Выберите способ доставки СДЭК")
		}
	}

	// Read the package before carrier requests, without holding a database transaction.
	requestedItems := mergeItems(input.Items)
	items, err := loadCheckoutItems(ctx, service.pool, requestedItems, 0)
	if err != nil {
		return Created{}, err
	}
	quotedBox, quotedMeasured := shippingBox(items)

	var subtotalMinor int64
	var deliveryMinor int64
	var selectedQuote *integration.CDEKQuote
	deliveryAddress := input.Customer.Address
	if input.Delivery == "yandex" {
		q := input.Express.Quote
		if !quotedMeasured || !service.express.Valid(q, quotedBox, time.Now()) || len(input.Express.Unit) > 200 || strings.ContainsFunc(input.Express.Unit, unicode.IsControl) {
			return Created{}, invalid("Повторите расчёт Яндекс Доставки")
		}
		deliveryMinor = q.Fee
		deliveryAddress = strings.TrimSpace(q.Label() + " " + input.Express.Unit)
	}
	var cityCode, tariffCode *int
	var cityName, officeCode *string
	// feePending means the price is left for a person to work out. Nothing
	// about it stops the order: a delivery quote we cannot produce is our
	// problem, and losing the sale over it would be the worse outcome.
	feePending := false
	if input.Delivery == "cdek" {
		cityCode = &input.CDEK.CityCode
		resolvedCityName := strings.TrimSpace(input.CDEK.CityName)

		var quotes []integration.CDEKQuote
		var quoteErr error
		if quotedMeasured && service.cdek != nil {
			if courierAddress != "" {
				quotes, quoteErr = service.cdek.CalculateCourierPackages(ctx, *cityCode, shipmentPoint, []integration.Parcel{quotedBox})
			} else {
				quotes, quoteErr = service.cdek.CalculatePVZ(ctx, *cityCode, quotedBox)
			}
		}
		if quoteErr != nil {
			service.logger.Error("cdek quote failed at checkout", "error", quoteErr)
		}
		feePending = quoteErr != nil || len(quotes) == 0
		if !feePending {
			// The cheapest tariff comes first, and that is what the checkout
			// preselects. A customer who chose a faster one is charged for it.
			quote := quotes[0]
			for _, option := range quotes {
				if option.TariffCode == input.CDEK.TariffCode {
					quote = option
					break
				}
			}
			if courierAddress != "" && input.CDEK.TariffCode != 0 && quote.TariffCode != input.CDEK.TariffCode {
				feePending = true
			} else {
				selectedQuote = &quote
				tariffCode = &quote.TariffCode
			}
		}

		if courierAddress != "" {
			deliveryAddress = resolvedCityName + ", " + courierAddress
		} else {
			officeCode = &input.CDEK.OfficeCode
			address, name, err := service.pickupPointAddress(ctx, input.CDEK)
			if err != nil {
				return Created{}, err
			}
			deliveryAddress, resolvedCityName = address, name
		}
		cityName = &resolvedCityName
	}

	transaction, err := service.pool.BeginTx(ctx, pgx.TxOptions{})

	if err != nil {
		return Created{}, fmt.Errorf("begin order: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	// Re-read prices, customer discount, publication and dimensions after the
	// network calls. The preflight is not authority for the saved order.
	discountBPS, err := retailDiscountBPS(ctx, transaction, input.CustomerID)
	if err != nil {
		return Created{}, err
	}
	personalBPS := discountBPS
	if input.PromoCode != "" {
		discountBPS, err = lockPromo(ctx, transaction, input.PromoCode, personalBPS)
		if err != nil {
			return Created{}, err
		}
	}
	items, err = loadCheckoutItems(ctx, transaction, requestedItems, discountBPS)
	if err != nil {
		return Created{}, err
	}
	if input.PromoCode != "" {
		eligible := false
		for _, item := range items {
			if item.DiscountReturnID == nil && item.PriceMinor > 0 && item.PriceMinor < discountedMinor(item.OriginalMinor, personalBPS) {
				eligible = true
				break
			}
		}
		if !eligible {
			return Created{}, invalid("Промокод не снижает стоимость товаров в корзине. Уберите его для оформления")
		}
	}
	currentBox, currentMeasured := shippingBox(items)
	if input.Delivery == "cdek" && (currentBox != quotedBox || currentMeasured != quotedMeasured) {
		// Changed packing invalidates the quote, not the customer's order.
		feePending = true
		deliveryMinor = 0
		tariffCode = nil
	}
	subtotalMinor = 0
	for _, item := range items {
		lineMinor := item.PriceMinor * int64(item.Quantity)
		if subtotalMinor > money.MaxMinor-lineMinor {
			return Created{}, invalid("Сумма заказа слишком велика")
		}
		subtotalMinor += lineMinor
	}

	if input.Delivery == "cdek" && !feePending && selectedQuote != nil {
		priced := integration.CDEKWithDeclaredValue([]integration.CDEKQuote{*selectedQuote}, subtotalMinor)
		deliveryMinor = int64(priced[0].Price) * 100
	}

	// Competing checkouts serialize the availability snapshot and durable
	// creation-time hold for the same variants. Always acquire in sorted order.
	variantIDs := make([]int64, 0, len(items))
	for _, item := range items {
		variantIDs = append(variantIDs, item.VariantID)
	}
	parts, err := checkoutParts(ctx, transaction, variantIDs)
	if err != nil {
		return Created{}, err
	}
	for _, components := range parts {
		for component := range components {
			variantIDs = append(variantIDs, component)
		}
	}
	sort.Slice(variantIDs, func(i, j int) bool { return variantIDs[i] < variantIDs[j] })
	for index, variantID := range variantIDs {
		if index > 0 && variantID == variantIDs[index-1] {
			continue
		}
		if _, err := transaction.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('order-stock:'||$1::BIGINT::TEXT,0))`, variantID); err != nil {
			return Created{}, fmt.Errorf("lock checkout stock: %w", err)
		}
	}
	hasPreorder := false
	used := make(map[int64]int)
	for index := range items {
		if items[index].DiscountReturnID != nil {
			continue
		}
		preorder, err := needsPreorder(ctx, transaction, items[index])
		if err != nil {
			return Created{}, err
		}
		if !preorder && len(parts) > 0 {
			preorder, err = consumeComponents(ctx, transaction, items[index], parts, used)
			if err != nil {
				return Created{}, err
			}
		}
		items[index].Preorder = preorder
		hasPreorder = hasPreorder || preorder
	}
	// Preorders still wait for confirmation, while keeping the customer's
	// available choice (including cash at the pickup counter).
	paymentMethod, paymentAllowed := payment.ResolveMethod(
		strings.TrimSpace(input.PaymentMethod),
		input.Delivery,
		input.WholesaleApproved,
		input.OnlinePaymentReady,
		hasPreorder,
	)
	if input.Delivery == "yandex" && (hasPreorder || paymentMethod != "online" || !currentMeasured || !service.express.Valid(input.Express.Quote, currentBox, time.Now())) {
		return Created{}, invalid("Проверьте наличие, оплату онлайн и обновите расчёт Яндекс Доставки")
	}
	if !paymentAllowed {
		return Created{}, invalid("Выберите доступный способ оплаты")
	}

	orderNumber, err := newOrderNumber(ctx, transaction, input.CustomerID)
	if err != nil {
		return Created{}, err
	}
	if input.PromoCode != "" {
		if _, err = transaction.Exec(ctx, `UPDATE checkout_promo_codes SET used_at=now(),order_number=$2 WHERE code=$1`, input.PromoCode, orderNumber); err != nil {
			return Created{}, err
		}
	}
	// The shop collects the delivery charge together with the plants. If the
	// quote is pending, payment stays unavailable until a manager sets it.
	subtotal, deliveryFee := money.Rubles(subtotalMinor), money.Rubles(deliveryMinor)
	if deliveryMinor < 0 || subtotalMinor > money.MaxMinor-deliveryMinor {
		return Created{}, invalid("Проверьте сумму доставки")
	}
	total := money.Rubles(subtotalMinor + deliveryMinor)
	var customerID any
	if input.CustomerID != nil {
		customerID = *input.CustomerID
	}
	// Snapshot opt-in only for orders placed while automatic creation is enabled.
	// Enabling the switch later must not register abandoned unpaid orders.
	checkoutShipment := input.Delivery == "cdek" && service.settings != nil && service.settings.Number(settings.CDEKOrdersEnabled) == 1
	guestToken, guestTokenHash := "", ""
	if input.CustomerID == nil {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return Created{}, err
		}
		guestToken = hex.EncodeToString(raw)
		sum := sha256.Sum256([]byte(guestToken))
		guestTokenHash = hex.EncodeToString(sum[:])
	}
	if input.Gift != nil {
		if paymentMethod != payment.MethodOnDelivery || input.Delivery != "pickup" {
			return Created{}, invalid("Сертификат доступен при самовывозе с оплатой при выдаче")
		}
		input.Customer.Comment = strings.TrimSpace("Сертификат при выдаче. Покажите его кассиру. " + input.Customer.Comment)
	}
	var orderID int64
	err = transaction.QueryRow(ctx, `
		INSERT INTO orders (
			order_number, customer_id, customer_name, phone, email, address, comment,
			delivery_method, delivery_fee, delivery_fee_pending,
			cdek_city_code, cdek_city_name,
			cdek_office_code, cdek_tariff_code, subtotal, total,
			payment_method, payment_status, has_preorder, status, delivery_payee, cdek_checkout_requested, guest_payment_token_hash, cdek_courier_address, cdek_shipment_point
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, 'new', 'shop', $20, $21, $22, $23
		)
		RETURNING id
	`,
		orderNumber, customerID, input.Customer.Name, input.Customer.Phone,
		input.Customer.Email, deliveryAddress, input.Customer.Comment, input.Delivery,
		deliveryFee, boolToInt(feePending),
		cityCode, cityName, officeCode, tariffCode, subtotal, total,
		paymentMethod, payment.InitialStatus(paymentMethod), boolToInt(hasPreorder), boolToInt(checkoutShipment), guestTokenHash, courierAddress, shipmentPoint,
	).Scan(&orderID)
	if err != nil {
		return Created{}, fmt.Errorf("insert order: %w", err)
	}
	if input.Gift != nil {
		if _, err = reserveGift(ctx, transaction, *input.Gift, subtotalMinor+deliveryMinor, orderID); err != nil {
			return Created{}, err
		}
	}
	if input.Delivery == "yandex" {
		if _, err := transaction.Exec(ctx, `INSERT INTO yandex_express(order_id,quote,unit,request_key) VALUES($1,$2,$3,$4)`, orderID, input.Express.Quote, input.Express.Unit, "ficusin-"+orderNumber); err != nil {
			return Created{}, fmt.Errorf("save express: %w", err)
		}
	}
	for _, item := range items {
		if _, err := transaction.Exec(ctx, `
			INSERT INTO order_items (
				order_id, product_id, variant_id, sku, product_name, variant_label, variant_snapshot,
				unit_price, quantity, is_preorder, discount_return_id
			) VALUES ($1, $2, $3, $4, $5, $6,
				jsonb_strip_nulls(jsonb_build_object('heightCm',$7::INTEGER,'potDiameterCm',$8::INTEGER,
					'packageLengthCm',$12::INTEGER,'packageWidthCm',$13::INTEGER,
					'packageHeightCm',$14::INTEGER,'packageWeightGrams',$15::INTEGER)),
				$9, $10, $11, $16)
		`, orderID, item.ProductID, item.VariantID, item.ID, item.Name, item.VariantLabel,
			item.HeightCM, item.PotDiameterCM, money.Rubles(item.PriceMinor), item.Quantity,
			boolToInt(item.Preorder), item.Parcel.LengthCM, item.Parcel.WidthCM, item.Parcel.HeightCM, item.Parcel.WeightGrams, item.DiscountReturnID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && (pgErr.ConstraintName == "discount_plant_unavailable" || pgErr.ConstraintName == "order_items_discount_return_claim_idx") {
				return Created{}, invalid("Уценённое растение уже занято или его цена изменилась. Обновите корзину")
			}
			return Created{}, fmt.Errorf("insert order item: %w", err)
		}
	}
	if err := recordPreorderRequests(ctx, transaction, orderID); err != nil {
		return Created{}, err
	}
	if err := consent.RecordOrder(ctx, transaction, consent.Event{
		CustomerID: input.CustomerID,
		OrderID:    &orderID,
		Event:      consent.EventOrder,
		Phone:      input.Customer.Phone,
		IPAddress:  input.ClientIP,
		UserAgent:  input.UserAgent,
	}); err != nil {
		return Created{}, err
	}
	// The creation-time opt-in is frozen with the order. The worker handles
	// Saby after commit; enabling it later never backfills historical orders.
	if _, err := ordersale.EnqueueCreated(ctx, transaction, orderID); err != nil {
		return Created{}, fmt.Errorf("queue creation realization: %w", err)
	}
	// The checkout contact is surname-first. Only the structured profile is
	// an unambiguous source of a given name; guests get a neutral greeting.
	var letterName string
	if input.CustomerID != nil {
		if err := transaction.QueryRow(ctx, `SELECT full_name FROM customers WHERE id=$1`, input.CustomerID).Scan(&letterName); err != nil {
			return Created{}, err
		}
	}
	letter := mail.Confirmation(mail.OrderLetter{
		Number:        orderNumber,
		CustomerName:  letterName,
		Items:         letterLines(items),
		Subtotal:      subtotal,
		DeliveryFee:   deliveryFee,
		FeePending:    feePending,
		HasPreorder:   hasPreorder,
		Total:         total,
		Delivery:      input.Delivery,
		Address:       deliveryAddress,
		PaymentStatus: payment.InitialStatus(paymentMethod),
		PaymentMethod: paymentMethod,
	})
	if _, err := transaction.Exec(ctx, `
		INSERT INTO outbox (recipient, subject, body) VALUES ($1, $2, $3)
	`, input.Customer.Email, letter.Subject, letter.Body); err != nil {
		return Created{}, fmt.Errorf("queue confirmation letter: %w", err)
	}
	if err := queueStaffOrderPush(ctx, transaction, orderID); err != nil {
		return Created{}, fmt.Errorf("queue staff order push: %w", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		return Created{}, fmt.Errorf("commit order: %w", err)
	}

	if checkoutShipment && service.shipmentWake != nil {
		service.shipmentWake()
	}

	// The committed order is the durable Telegram job. The notification worker
	// retries it without delaying the customer response.

	return Created{
		GuestPaymentToken: guestToken, OrderNumber: orderNumber, PaymentStatus: payment.InitialStatus(paymentMethod),
		HasPreorder: hasPreorder, DeliveryFeePending: feePending, Total: total,
	}, nil
}

type checkoutComposition map[int64]map[int64]int

func checkoutParts(ctx context.Context, tx pgx.Tx, variants []int64) (checkoutComposition, error) {
	rows, err := tx.Query(ctx, `SELECT bundle_id,component_id,quantity FROM variant_bundle_parts WHERE bundle_id=ANY($1) ORDER BY bundle_id,component_id FOR SHARE`, variants)
	if err != nil {
		return nil, fmt.Errorf("read checkout components: %w", err)
	}
	defer rows.Close()
	parts := make(checkoutComposition)
	for rows.Next() {
		var bundle, component int64
		var units int
		if err := rows.Scan(&bundle, &component, &units); err != nil {
			return nil, err
		}
		if parts[bundle] == nil {
			parts[bundle] = make(map[int64]int)
		}
		parts[bundle][component] = units
	}
	return parts, rows.Err()
}

// Kit and single lines compete for the same plants. Charge the complete line
// only after all of its components fit, otherwise it remains a preorder.
func consumeComponents(ctx context.Context, tx pgx.Tx, item purchasableItem, parts checkoutComposition, used map[int64]int) (bool, error) {
	components := parts[item.VariantID]
	if components == nil {
		components = map[int64]int{item.VariantID: 1}
	}
	for id, units := range components {
		if used[id] == 0 {
			continue
		}
		short, err := needsPreorder(ctx, tx, purchasableItem{VariantID: id, Quantity: used[id] + units*item.Quantity})
		if err != nil || short {
			return short, err
		}
	}
	for id, units := range components {
		used[id] += units * item.Quantity
	}
	return false, nil
}

func needsPreorder(ctx context.Context, transaction pgx.Tx, item purchasableItem) (bool, error) {
	var available int
	err := transaction.QueryRow(ctx, `
		SELECT COALESCE(SUM(GREATEST(i.available_qty - i.reserved_qty, 0)), 0)::INTEGER
		FROM order_sale_inventory i
		JOIN warehouses w ON w.id = i.warehouse_id AND w.saby_id = 'saby-ryazan-main' AND w.is_active = 1
		JOIN product_variants v ON v.id = i.variant_id
		JOIN products p ON p.id = v.product_id
		JOIN saby_nomenclature n ON n.saby_id = v.saby_id AND n.missing_since IS NULL
		WHERE i.variant_id = $1 AND 'stock' = ANY(p.saby_fields)
			AND i.synced_at >= CURRENT_TIMESTAMP - INTERVAL '2 hours'
	`, item.VariantID).Scan(&available)
	if err != nil {
		return false, fmt.Errorf("read inventory availability: %w", err)
	}
	return available < item.Quantity, nil
}

func retailDiscountBPS(ctx context.Context, transaction pgx.Tx, customerID *int64) (int, error) {
	if customerID == nil {
		return 0, nil
	}
	var bps int
	if err := transaction.QueryRow(ctx, `
		SELECT COALESCE(retail_discount_bps, 0) FROM customers WHERE id = $1
	`, *customerID).Scan(&bps); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("load customer discount: %w", err)
	}
	return bps, nil
}

func discountedMinor(priceMinor int64, bps int) int64 {
	if bps <= 0 {
		return priceMinor
	}
	if bps > 9000 {
		bps = 9000
	}
	return (priceMinor*int64(10000-bps) + 5000) / 10000
}

func newOrderNumber(ctx context.Context, transaction pgx.Tx, customerID *int64) (string, error) {
	prefix := "0000"
	if customerID != nil {
		prefix = fmt.Sprintf("%04d", *customerID)
	}
	if _, err := transaction.Exec(ctx, `
		SELECT pg_advisory_xact_lock(hashtext('ficusin-order-number:' || $1))
	`, prefix); err != nil {
		return "", fmt.Errorf("lock order number: %w", err)
	}

	var placed int
	if err := transaction.QueryRow(ctx, `
		SELECT COALESCE(MAX(split_part(order_number, '-', 2)::BIGINT), 0)
		FROM orders
		WHERE split_part(order_number, '-', 1) = $1
		  AND order_number ~ '^[0-9]+-[0-9]+$'
	`, prefix).Scan(&placed); err != nil {
		return "", fmt.Errorf("read last order number: %w", err)
	}
	return formatOrderNumber(prefix, placed+1), nil
}

func formatOrderNumber(prefix string, sequence int) string {
	return fmt.Sprintf("%s-%d", prefix, sequence)
}

func letterLines(items []purchasableItem) []mail.OrderLine {
	lines := make([]mail.OrderLine, 0, len(items))
	for _, item := range items {
		lines = append(lines, mail.OrderLine{
			Name: item.Name, Price: money.Rubles(item.PriceMinor), Quantity: item.Quantity,
		})
	}
	return lines
}

type checkoutItemReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func loadCheckoutItems(ctx context.Context, reader checkoutItemReader, requestedItems []ItemInput, discountBPS int) ([]purchasableItem, error) {
	items := make([]purchasableItem, 0, len(requestedItems))
	for _, requested := range requestedItems {
		var item purchasableItem
		var priceMinor int64
		offerSQL := `
			SELECT NULL::BIGINT AS return_id, pv.sku AS cart_key, p.name AS order_name, pv.id AS variant_id,
			       pv.base_price_minor AS price_minor
			FROM product_variants pv JOIN products p ON p.id=pv.product_id
			WHERE pv.sku=$1 AND pv.is_active=1 AND pv.archived_at IS NULL AND p.status='published'
			  AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=pv.id)`
		if strings.HasPrefix(requested.ID, "discount:") {
			if requested.Quantity != 1 {
				return nil, invalid("Каждое уценённое растение доступно в одном экземпляре")
			}
			offerSQL = `SELECT return_id,cart_key,order_name,variant_id,discounted_price_minor AS price_minor
				FROM available_discount_plants WHERE cart_key=$1`
		}
		err := reader.QueryRow(ctx, `
			SELECT offer.return_id,offer.cart_key,pv.product_id,offer.order_name,pv.id,pv.label,
				variant_numeric_attribute(pv.id,'height_cm')::INTEGER,variant_numeric_attribute(pv.id,'pot_diameter_cm')::INTEGER,offer.price_minor,
				COALESCE(shipping_package_dimension(pv.id,'package_length_cm'),0)::INTEGER,COALESCE(shipping_package_dimension(pv.id,'package_width_cm'),0)::INTEGER,
				COALESCE(shipping_package_dimension(pv.id,'package_height_cm'),0)::INTEGER,COALESCE(variant_numeric_attribute(pv.id,'package_weight_grams'),0)::INTEGER
			FROM (`+offerSQL+`) offer JOIN product_variants pv ON pv.id=offer.variant_id
		`, requested.ID).Scan(
			&item.DiscountReturnID, &item.ID, &item.ProductID, &item.Name, &item.VariantID, &item.VariantLabel,
			&item.HeightCM, &item.PotDiameterCM, &priceMinor,
			&item.Parcel.LengthCM, &item.Parcel.WidthCM,
			&item.Parcel.HeightCM, &item.Parcel.WeightGrams,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, invalid("Товар больше не доступен. Обновите страницу")
		}
		if err != nil {
			return nil, fmt.Errorf("load order product: %w", err)
		}
		item.Quantity = max(1, min(20, requested.Quantity))
		if priceMinor < 0 || priceMinor > money.MaxMinor/int64(item.Quantity) {
			return nil, invalid("Проверьте цену товара")
		}
		item.PriceMinor = priceMinor
		if item.DiscountReturnID == nil {
			item.PriceMinor = discountedMinor(priceMinor, discountBPS)
			item.OriginalMinor = priceMinor
		} else if requested.ExpectedUnitPriceMinor != nil && *requested.ExpectedUnitPriceMinor != priceMinor {
			return nil, invalid("Цена уценённого растения изменилась. Обновите корзину и проверьте новую цену")
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, invalid("Корзина пуста")
	}

	return items, nil
}
