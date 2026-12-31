package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/avpavlo8/ficusin-store/backend/internal/payment"
	"github.com/jackc/pgx/v5"
)

type adminRepository interface {
	Dashboard(context.Context) (admin.Dashboard, error)
	ListCustomersPage(context.Context, string, bool, int, int) (admin.CustomerPage, error)
	UpdateCustomer(context.Context, admin.Actor, int64, admin.CustomerUpdate) (admin.Customer, error)
	ListOrders(context.Context) ([]admin.Order, error)
	UpdateOrderStatus(context.Context, admin.Actor, int64, string, string) (admin.Order, error)
	SetDeliveryFee(context.Context, admin.Actor, int64, float64) (admin.Order, error)
	ListAdminCollections(context.Context) ([]admin.AdminCollection, error)
	SetCollectionProducts(context.Context, admin.Actor, int64, []int64) error
	ListProducts(context.Context) ([]admin.Product, error)
	UpdateProduct(context.Context, admin.Actor, int64, admin.ProductUpdate) (admin.Product, error)
	CreateProduct(context.Context, admin.Actor, admin.ProductCreate) (admin.Product, error)
	ImportProducts(context.Context, admin.Actor, admin.ImportRequest) (admin.ImportResult, error)
	ListCategories(context.Context) ([]admin.Category, error)
	CreateCategory(context.Context, admin.Actor, admin.CategoryCreate) (admin.Category, error)
	UpdateCategory(context.Context, admin.Actor, int64, admin.CategoryUpdate) (admin.Category, error)
	DeleteCategory(context.Context, admin.Actor, int64) error
}

type adminHandlers struct {
	logger     *slog.Logger
	auth       authService
	repository adminRepository
	// payments is nil when the shop takes no card payments; the refund
	// button then answers that it is unavailable rather than crashing.
	payments refundService
}

// refundService is the slice of the payment service the panel needs.
type refundService interface {
	Refund(ctx context.Context, orderID int64) error
	RefundCancellation(context.Context, int64) (payment.Balance, error)
}

// pendingPaymentCanceller — та часть платёжного сервиса, которая закрывает
// незавершённый платёж у провайдера.
//
// Отдельным интерфейсом, а не строкой в refundService: панель обязана
// работать и с провайдером, который отменять не умеет, и с магазином без
// оплаты картой вовсе.
type pendingPaymentCanceller interface {
	CancelPending(ctx context.Context, orderID int64) error
}

func newAdminHandlers(
	logger *slog.Logger,
	authentication authService,
	repository adminRepository,
	payments refundService,
) adminHandlers {
	return adminHandlers{
		logger: logger, auth: authentication, repository: repository, payments: payments,
	}
}

func (handlers adminHandlers) dashboard(response http.ResponseWriter, request *http.Request) {
	user, actor, ok := handlers.authorize(response, request, admin.PermissionDashboard)
	if !ok {
		return
	}
	dashboard, err := handlers.repository.Dashboard(request.Context())
	if err != nil {
		handlers.failed(response, "admin dashboard", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{
		"user": user, "role": actor.Role, "permissions": permissionsFor(actor.Role),
		"dashboard": dashboard,
	})
}

// CDEKOfficeCredentials is the staff login for the web cabinet.
// The shipping API uses separate credentials.
type CDEKOfficeCredentials struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (handlers adminHandlers) cdekOfficeCredentials(credentials CDEKOfficeCredentials) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Cache-Control", "private, no-store")
		if _, _, ok := handlers.authorize(response, request, admin.PermissionDashboard); !ok {
			return
		}
		if credentials.Login == "" || credentials.Password == "" {
			writeJSON(response, http.StatusServiceUnavailable, errorResponse{Error: "Данные для входа в СДЭК ещё не настроены."})
			return
		}
		writeJSON(response, http.StatusOK, credentials)
	}
}

func (handlers adminHandlers) customers(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionCustomersRead)
	if !ok {
		return
	}
	query := strings.TrimSpace(request.URL.Query().Get("q"))
	pendingWholesale := request.URL.Query().Get("pendingWholesale") == "1"
	limit, _ := strconv.Atoi(request.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(request.URL.Query().Get("offset"))
	if limit == 0 {
		limit = 100
	}
	page, err := handlers.repository.ListCustomersPage(request.Context(), query, pendingWholesale, limit, offset)
	if err != nil {
		handlers.failed(response, "list admin customers", err)
		return
	}
	writeJSON(response, http.StatusOK, page)
}

func (handlers adminHandlers) updateCustomer(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionCustomersEdit)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	var update admin.CustomerUpdate
	if decodeJSON(request, &update) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	if update.AdminRole != nil && (!admin.AssignableRole(*update.AdminRole) || !admin.Can(actor.Role, admin.PermissionRolesEdit)) {
		writeJSON(response, http.StatusForbidden, errorResponse{Error: "Назначать роли может только владелец"})
		return
	}
	if update.RetailDiscountBPS != nil {
		if !admin.Can(actor.Role, admin.PermissionDiscountsEdit) {
			writeJSON(response, http.StatusForbidden, errorResponse{Error: "Менять скидки может только владелец"})
			return
		}
		if *update.RetailDiscountBPS < 0 || *update.RetailDiscountBPS > 10000 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Скидка должна быть от 0 до 100%"})
			return
		}
	}
	if update.AccountType != nil && *update.AccountType != "retail" && *update.AccountType != "wholesale" {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный тип клиента"})
		return
	}
	if update.WholesaleStatus != nil && !slices.Contains([]string{"not_requested", "pending", "approved", "rejected"}, *update.WholesaleStatus) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный статус опта"})
		return
	}
	customer, err := handlers.repository.UpdateCustomer(request.Context(), actor, id, update)
	if errors.Is(err, admin.ErrForbidden) {
		writeJSON(response, http.StatusForbidden, errorResponse{Error: "Недостаточно прав"})
		return
	}
	if err != nil {
		handlers.failed(response, "update admin customer", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"customer": customer})
}

func (handlers adminHandlers) orders(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionOrdersRead)
	if !ok {
		return
	}
	orders, err := handlers.repository.ListOrders(request.Context())
	if err != nil {
		handlers.failed(response, "list admin orders", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"orders": orders})
}

func (handlers adminHandlers) updateOrder(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionOrdersEdit)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	var body struct {
		Status        string `json:"status"`
		PaymentStatus string `json:"paymentStatus"`
		// DeliveryFee finishes an order the shop could not price itself.
		// A pointer so that "not sent" and "zero, delivery is free" stay
		// different things.
		DeliveryFee *float64 `json:"deliveryFee"`
		// Explicit full refund independent of an order status change.
		Refund    bool   `json:"refund"`
		RequestID string `json:"requestId"`
	}
	if decodeJSON(request, &body) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	if body.Refund {
		if !admin.Can(actor.Role, admin.PermissionPaymentsRefund) {
			writeJSON(response, http.StatusForbidden, errorResponse{Error: "Возврат доступен владельцу"})
			return
		}
		if len(strings.TrimSpace(body.RequestID)) < 16 || len(body.RequestID) > 128 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Укажите ключ запроса возврата"})
			return
		}
		if handlers.payments == nil {
			writeJSON(response, http.StatusServiceUnavailable, errorResponse{
				Error: "Возврат недоступен: оплата не настроена",
			})
			return
		}
		if err := handlers.payments.Refund(payment.WithRefundRequest(payment.WithRefundActor(request.Context(), actor.CustomerID), strings.TrimSpace(body.RequestID)), id); err != nil {
			handlers.logger.Error("refund failed", "error", err, "order_id", id)
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		orders, err := handlers.repository.ListOrders(request.Context())
		if err != nil {
			handlers.failed(response, "list orders after refund", err)
			return
		}
		for _, item := range orders {
			if item.ID == id {
				writeJSON(response, http.StatusOK, map[string]any{"order": item})
				return
			}
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if body.DeliveryFee != nil {
		order, err := handlers.repository.SetDeliveryFee(
			request.Context(), actor, id, *body.DeliveryFee,
		)
		if err != nil {
			handlers.failed(response, "set delivery fee", err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"order": order})
		return
	}
	if body.Status != "" && !slices.Contains([]string{"new", "waiting_stock", "confirmed", "assembling", "ready", "shipped", "completed", "cancelled"}, body.Status) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный статус заказа"})
		return
	}
	if body.PaymentStatus != "" && !slices.Contains([]string{"payment_provider_pending", "pending", "paid", "failed", "refunded",
		"on_delivery", "invoice", "cancelled"}, body.PaymentStatus) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный статус оплаты"})
		return
	}
	// Отмена руками менеджера — та же дыра, что и автоотмена, только дверь
	// ходовее. Заказ закрывался у нас, а платёж оставался живым у ЮKassa:
	// покупатель открывал старую ссылку и платил за заказ, которого больше
	// нет. Гасим платёж до того, как закроем заказ.
	//
	// Отказ провайдера останавливает отмену: отменить можно только
	// неоплаченный платёж, значит покупатель либо платит прямо сейчас, либо
	// уже заплатил — и возвращать товар на полку нельзя.
	if body.Status == "cancelled" {
		if canceller, able := handlers.payments.(pendingPaymentCanceller); able {
			if err := canceller.CancelPending(request.Context(), id); err != nil {
				handlers.logger.Error(
					"cancel payment before manual order cancel failed",
					"error", err, "order_id", id,
				)
				writeJSON(response, http.StatusConflict, errorResponse{
					Error: "Платёж по заказу не удалось закрыть — возможно, покупатель как раз платит. Обновите страницу и попробуйте ещё раз",
				})
				return
			}
		}
	}
	order, err := handlers.repository.UpdateOrderStatus(request.Context(), actor, id, body.Status, body.PaymentStatus)
	if err != nil {
		handlers.failed(response, "update admin order", err)
		return
	}
	if body.Status == "cancelled" && handlers.payments != nil {
		balance, refundErr := handlers.payments.RefundCancellation(payment.WithRefundActor(request.Context(), actor.CustomerID), id)
		if refundErr != nil {
			handlers.logger.Error("cancelled order refund requires attention", "order_id", id, "error", refundErr)
			writeJSON(response, http.StatusOK, map[string]any{"order": order, "refundWarning": "Заказ отменён. Проверьте статус возврата в разделе «Оплата, возвраты и чеки»."})
			return
		}
		if balance.PaymentStatus != "" {
			order.PaymentStatus = balance.PaymentStatus
		}
	}
	writeJSON(response, http.StatusOK, map[string]any{"order": order})
}

func (handlers adminHandlers) products(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionProductsRead)
	if !ok {
		return
	}
	var products []admin.Product
	var err error
	raw := request.PathValue("id")
	single := raw != ""
	if !single {
		raw = request.URL.Query().Get("id")
	}
	if raw != "" {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || id < 1 {
			writeJSON(response, 400, errorResponse{Error: "Некорректный товар"})
			return
		}
		if repo, ok := handlers.repository.(interface {
			ListEditorProducts(context.Context, int64) ([]admin.Product, error)
		}); ok {
			products, err = repo.ListEditorProducts(request.Context(), id)
		} else {
			products, err = handlers.repository.ListProducts(request.Context())
			products = slices.DeleteFunc(slices.Clone(products), func(p admin.Product) bool { return p.ID != id })
		}
	} else {
		products, err = handlers.repository.ListProducts(request.Context())
	}
	if err != nil {
		handlers.failed(response, "list admin products", err)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	if single {
		if len(products) == 0 {
			writeJSON(response, http.StatusNotFound, errorResponse{Error: "Товар не найден"})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"product": products[0]})
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"products": products})
}

func (handlers adminHandlers) categoryAttributes(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionProductsRead)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	provider, ok := handlers.repository.(interface {
		ListCategoryAttributes(context.Context, int64) ([]admin.CategoryAttribute, error)
	})
	if !ok {
		handlers.failed(response, "category attributes unavailable", errors.New("category attributes unavailable"))
		return
	}
	items, err := provider.ListCategoryAttributes(request.Context(), id)
	if err != nil {
		handlers.failed(response, "list category attributes", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"attributes": items})
}

func (handlers adminHandlers) catalogMediaHealth(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionProductsRead)
	if !ok {
		return
	}
	provider, ok := handlers.repository.(interface {
		CatalogMediaHealth(context.Context) (admin.MediaHealth, error)
	})
	if !ok {
		handlers.failed(response, "catalog media health unavailable", errors.New("catalog media health unavailable"))
		return
	}
	result, err := provider.CatalogMediaHealth(request.Context())
	if err != nil {
		handlers.failed(response, "catalog media health", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"media": result})
}

func (handlers adminHandlers) updateProduct(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	var fields map[string]json.RawMessage
	if decodeJSON(request, &fields) != nil || fields == nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	if !validateManagerProductFields(response, actor, fields) {
		return
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	request.Body = io.NopCloser(bytes.NewReader(raw))
	var update admin.ProductUpdate
	if decodeJSON(request, &update) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	if !validProductValues(response, update) {
		return
	}
	product, err := handlers.repository.UpdateProduct(request.Context(), actor, id, update)
	if err != nil {
		handlers.failed(response, "update admin product", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"product": product})
}

func validProductValues(response http.ResponseWriter, update admin.ProductUpdate) bool {
	if update.Status != nil && !slices.Contains([]string{"draft", "published", "archived"}, *update.Status) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный статус товара"})
		return false
	}
	if update.CatalogSection != nil && !slices.Contains([]string{"plants", "soil", "fertilizer", "pots", "accessories"}, *update.CatalogSection) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный раздел каталога"})
		return false
	}
	optionalAttributes := []struct {
		value   *string
		allowed []string
	}{
		{update.PlantKind, []string{"aglaonema", "alocasia", "pineapple", "bonsai"}},
		{update.LightLevel, []string{"sunny", "diffused", "low_light"}},
		{update.Watering, []string{"frequent", "moderate", "rare"}},
		{update.HeightClass, []string{"low", "medium", "high"}},
		{update.CareLevel, []string{"easy", "medium", "demanding"}},
		{update.Placement, []string{"bathroom", "bedroom", "office", "nursery"}},
		{update.PetSafety, []string{"safe", "caution"}},
		{update.GrowthHabit, []string{"compact", "upright", "trailing", "climbing"}},
	}
	for _, attribute := range optionalAttributes {
		if attribute.value != nil && *attribute.value != "" && !slices.Contains(attribute.allowed, *attribute.value) {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректное значение характеристики товара"})
			return false
		}
	}
	return true
}

func (handlers adminHandlers) createProduct(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsManage)
	if !ok {
		return
	}
	var input admin.ProductCreate
	if decodeJSON(request, &input) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	if strings.TrimSpace(input.Name) == "" {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Укажите название товара"})
		return
	}
	if input.CatalogSection != "" && !slices.Contains(
		[]string{"plants", "soil", "fertilizer", "pots", "accessories"}, input.CatalogSection) {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный раздел каталога"})
		return
	}
	product, err := handlers.repository.CreateProduct(request.Context(), actor, input)
	if err != nil {
		if input.Invoice != nil && errors.Is(err, admin.ErrInvalidInput) {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: strings.TrimPrefix(err.Error(), admin.ErrInvalidInput.Error()+": ")})
			return
		}
		handlers.failed(response, "create admin product", err)
		return
	}
	writeJSON(response, http.StatusCreated, map[string]any{"product": product})
}

func (handlers adminHandlers) deleteDraftProducts(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionDelete)
	if !ok {
		return
	}
	var body admin.DeleteDraftProductsRequest
	if decodeJSON(request, &body) != nil || len(body.ProductIDs) == 0 || len(body.ProductIDs) > 1000 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите черновики для удаления"})
		return
	}
	deleter, ok := handlers.repository.(interface {
		DeleteDraftProducts(context.Context, admin.Actor, []int64) (int64, error)
	})
	if !ok {
		writeJSON(response, http.StatusNotImplemented, errorResponse{Error: "Удаление черновиков недоступно"})
		return
	}
	deleted, err := deleter.DeleteDraftProducts(request.Context(), actor, body.ProductIDs)
	if err != nil {
		handlers.failed(response, "delete draft products", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"deleted": deleted})
}

func (handlers adminHandlers) publishDraftProducts(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	var body admin.BulkPublishProductsRequest
	if decodeJSON(request, &body) != nil || len(body.ProductIDs) == 0 || len(body.ProductIDs) > 1000 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите черновики для публикации"})
		return
	}
	publisher, ok := handlers.repository.(interface {
		PublishDraftProducts(context.Context, admin.Actor, []int64) (admin.BulkPublishResult, error)
	})
	if !ok {
		writeJSON(response, http.StatusNotImplemented, errorResponse{Error: "Массовая публикация недоступна"})
		return
	}
	result, err := publisher.PublishDraftProducts(request.Context(), actor, body.ProductIDs)
	if err != nil {
		handlers.failed(response, "publish draft products", err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

// importProducts заводит карточки по списку кодов товаров из СБИС. С
// dryRun панель показывает, что получится, ничего не создавая: список из
// сотни кодов стоит сначала увидеть глазами.
func (handlers adminHandlers) importProducts(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionIntegrationsEdit)
	if !ok {
		return
	}
	var body admin.ImportRequest
	if decodeJSON(request, &body) != nil || len(body.Codes) == 0 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Вставьте коды товаров"})
		return
	}
	if len(body.Codes) > 1000 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "За раз не больше 1000 кодов"})
		return
	}
	result, err := handlers.repository.ImportProducts(request.Context(), actor, body)
	if err != nil {
		handlers.failed(response, "import admin products", err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

type draftProductMerger interface {
	MergeDraftProducts(context.Context, admin.Actor, admin.MergeProductsRequest) error
}

type publishedProductMerger interface {
	MergePublishedProducts(context.Context, admin.Actor, admin.PublishedMergeRequest) error
}

type publishedProductMergePreviewer interface {
	PreviewPublishedMerge(context.Context, admin.Actor, admin.PublishedMergeRequest) (admin.PublishedMergePreview, error)
}

func (handlers adminHandlers) previewPublishedMerge(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	var body admin.PublishedMergeRequest
	if decodeJSON(request, &body) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Неверный запрос проверки объединения"})
		return
	}
	if actor.Role != admin.RoleOwner && !body.MergeCards && body.SourceVariantID == 0 {
		writeJSON(response, 403, errorResponse{Error: "Недостаточно прав"})
		return
	}
	previewer, ok := handlers.repository.(publishedProductMergePreviewer)
	if !ok {
		writeJSON(response, http.StatusNotImplemented, errorResponse{Error: "Проверка объединения недоступна"})
		return
	}
	preview, err := previewer.PreviewPublishedMerge(request.Context(), actor, body)
	if err != nil {
		handlers.failed(response, "preview published merge", err)
		return
	}
	writeJSON(response, http.StatusOK, preview)
}

func (handlers adminHandlers) mergePublishedProducts(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	var body admin.PublishedMergeRequest
	if decodeJSON(request, &body) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Неверный запрос объединения"})
		return
	}
	if actor.Role != admin.RoleOwner && !body.MergeCards && body.SourceVariantID == 0 {
		writeJSON(response, 403, errorResponse{Error: "Недостаточно прав"})
		return
	}
	merger, ok := handlers.repository.(publishedProductMerger)
	if !ok {
		writeJSON(response, http.StatusNotImplemented, errorResponse{Error: "Объединение недоступно"})
		return
	}
	if err := merger.MergePublishedProducts(request.Context(), actor, body); err != nil {
		handlers.failed(response, "merge published products", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
}

func (handlers adminHandlers) mergeProducts(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionDelete)
	if !ok {
		return
	}
	var body admin.MergeProductsRequest
	if decodeJSON(request, &body) != nil || body.TargetProductID <= 0 || len(body.SourceProductIDs) == 0 || len(body.SourceProductIDs) > 100 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите основную карточку и черновики"})
		return
	}
	merger, ok := handlers.repository.(draftProductMerger)
	if !ok {
		writeJSON(response, http.StatusNotImplemented, errorResponse{Error: "Объединение недоступно"})
		return
	}
	if err := merger.MergeDraftProducts(request.Context(), actor, body); err != nil {
		handlers.failed(response, "merge draft products", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
}

func (handlers adminHandlers) categories(response http.ResponseWriter, request *http.Request) {
	_, _, ok := handlers.authorize(response, request, admin.PermissionProductsRead)
	if !ok {
		return
	}
	items, err := handlers.repository.ListCategories(request.Context())
	if err != nil {
		handlers.failed(response, "list categories", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"categories": items})
}

func (handlers adminHandlers) createCategory(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	var input admin.CategoryCreate
	if decodeJSON(request, &input) != nil || strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.Slug) == "" {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Укажите название и slug"})
		return
	}
	item, err := handlers.repository.CreateCategory(request.Context(), actor, input)
	if err != nil {
		handlers.failed(response, "create category", err)
		return
	}
	writeJSON(response, http.StatusCreated, map[string]any{"category": item})
}

func (handlers adminHandlers) updateCategory(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	var input admin.CategoryUpdate
	if decodeJSON(request, &input) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные"})
		return
	}
	item, err := handlers.repository.UpdateCategory(request.Context(), actor, id, input)
	if err != nil {
		handlers.failed(response, "update category", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"category": item})
}

func (handlers adminHandlers) deleteCategory(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionDelete)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	err := handlers.repository.DeleteCategory(request.Context(), actor, id)
	if errors.Is(err, admin.ErrCategoryNotEmpty) {
		writeJSON(response, http.StatusConflict, errorResponse{Error: "Сначала перенесите товары и удалите вложенные категории"})
		return
	}
	if err != nil {
		handlers.failed(response, "delete category", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"deleted": true})
}

func (handlers adminHandlers) authorize(
	response http.ResponseWriter,
	request *http.Request,
	permission string,
) (*auth.User, admin.Actor, bool) {
	cookie, err := request.Cookie(auth.CookieName)
	if err != nil {
		writeJSON(response, http.StatusUnauthorized, errorResponse{Error: "Требуется авторизация"})
		return nil, admin.Actor{}, false
	}
	user, err := handlers.auth.UserByToken(request.Context(), cookie.Value)
	if err != nil {
		handlers.failed(response, "admin session lookup", err)
		return nil, admin.Actor{}, false
	}
	if user == nil {
		writeJSON(response, http.StatusUnauthorized, errorResponse{Error: "Требуется авторизация"})
		return nil, admin.Actor{}, false
	}
	// The role comes from admin_users and nothing else. It used to be
	// granted by matching the account's email against a list, but nobody
	// verifies an email address here, and the account owner can change it
	// from the profile page — so that match proved nothing.
	role := user.AdminRole
	if !admin.Can(role, permission) {
		writeJSON(response, http.StatusForbidden, errorResponse{Error: "Недостаточно прав"})
		return nil, admin.Actor{}, false
	}
	actor := admin.Actor{CustomerID: user.ID, Role: role}
	raw := request.Header.Get("X-Editor-Revision")
	if w, ok := response.(*editorRevisionWriter); ok && raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n < 0 {
			writeJSON(response, 400, errorResponse{Error: "Некорректная версия карточки"})
			return nil, admin.Actor{}, false
		}
		actor.EditorRevision = &admin.EditorRevision{Expected: n}
		w.revision = actor.EditorRevision
	}
	return user, actor, true
}

func (handlers adminHandlers) failed(response http.ResponseWriter, operation string, err error) {
	if errors.Is(err, admin.ErrEditorConflict) {
		writeJSON(response, http.StatusConflict, errorResponse{Error: "Карточка уже изменилась"})
		return
	}
	if privateFileUnavailable(response, err) {
		return
	}
	status := http.StatusServiceUnavailable
	if errors.Is(err, pgx.ErrNoRows) {
		status = http.StatusNotFound
	}
	if errors.Is(err, admin.ErrInvalidInput) {
		status = http.StatusBadRequest
	}
	if errors.Is(err, admin.ErrForbidden) {
		status = http.StatusForbidden
	}
	handlers.logger.Error(operation+" failed", "error", err, "request_id", response.Header().Get("X-Request-ID"), "status", status)
	writeJSON(response, status, errorResponse{Error: "Не удалось выполнить операцию"})
}

func pathID(response http.ResponseWriter, request *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(request.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный идентификатор"})
		return 0, false
	}
	return id, true
}

func permissionsFor(role string) []string {
	all := []string{
		admin.PermissionChat, admin.PermissionDashboard, admin.PermissionCustomersRead, admin.PermissionCustomersEdit,
		admin.PermissionRolesEdit, admin.PermissionDiscountsEdit, admin.PermissionOrdersRead,
		admin.PermissionOrdersEdit, admin.PermissionPaymentsRefund, admin.PermissionPaymentsManage, admin.PermissionProductsRead, admin.PermissionProductsEdit,
		admin.PermissionProcurementRead,
		admin.PermissionProcurementEdit, admin.PermissionIntegrationsEdit,
		admin.PermissionAnalyticsRead, admin.PermissionProductsManage, admin.PermissionDelete,
		admin.PermissionReturnsRead, admin.PermissionReturnsEdit, admin.PermissionReturnsReceipt, admin.PermissionReturnsDelete,
	}
	result := make([]string, 0, len(all))
	for _, permission := range all {
		if admin.Can(role, permission) {
			result = append(result, permission)
		}
	}
	return result
}

func (handlers adminHandlers) collections(response http.ResponseWriter, request *http.Request) {
	if _, _, ok := handlers.authorize(response, request, admin.PermissionProductsRead); !ok {
		return
	}
	collections, err := handlers.repository.ListAdminCollections(request.Context())
	if err != nil {
		handlers.failed(response, "list collections", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"collections": collections})
}

func (handlers adminHandlers) updateCollection(response http.ResponseWriter, request *http.Request) {
	_, actor, ok := handlers.authorize(response, request, admin.PermissionProductsEdit)
	if !ok {
		return
	}
	id, ok := pathID(response, request)
	if !ok {
		return
	}
	var body struct {
		Products []int64 `json:"products"`
	}
	if decodeJSON(request, &body) != nil {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректный список товаров"})
		return
	}
	if err := handlers.repository.SetCollectionProducts(
		request.Context(), actor, id, body.Products,
	); err != nil {
		handlers.failed(response, "set collection products", err)
		return
	}
	collections, err := handlers.repository.ListAdminCollections(request.Context())
	if err != nil {
		handlers.failed(response, "list collections", err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"collections": collections})
}

type variantDetacher interface {
	DetachVariant(context.Context, admin.Actor, admin.DetachVariantRequest) (int64, error)
}

func (handlers adminHandlers) detachVariant(w http.ResponseWriter, req *http.Request) {
	_, actor, ok := handlers.authorize(w, req, admin.PermissionProductsManage)
	if !ok {
		return
	}
	var body admin.DetachVariantRequest
	if decodeJSON(req, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Неверные данные варианта"})
		return
	}
	repo, ok := handlers.repository.(variantDetacher)
	if !ok {
		writeJSON(w, 501, errorResponse{Error: "Отделение варианта недоступно"})
		return
	}
	id, err := repo.DetachVariant(req.Context(), actor, body)
	if errors.Is(err, admin.ErrInvalidInput) {
		writeJSON(w, 400, errorResponse{Error: strings.TrimPrefix(err.Error(), admin.ErrInvalidInput.Error()+": ")})
		return
	}
	if err != nil {
		handlers.failed(w, "detach variant", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"productId": id, "variantId": body.VariantID})
}
