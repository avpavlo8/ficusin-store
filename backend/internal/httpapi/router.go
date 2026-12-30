package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/avpavlo8/ficusin-store/backend/internal/chat"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/perf"
	"github.com/avpavlo8/ficusin-store/backend/internal/social"
)

// BuildVersion is injected by the production Docker build. It lets the smoke
// test prove that Timeweb activated this backend even after backend-only work.
var BuildVersion = "development"

type catalogRepository interface {
	ListAvailable(context.Context) ([]catalog.Product, error)
	ListForCollection(context.Context, string) ([]catalog.Product, error)
	ListCategories(context.Context) ([]catalog.Category, error)
	DetailBySlug(context.Context, string) (catalog.ProductDetail, error)
}

type readinessChecker interface {
	Ping(context.Context) error
}

type Dependencies struct {
	StagingMedia        stagingPublicMedia
	StaticAssetsBaseURL string
	EditorReferences    editorReferenceSource
	Environment         string
	Catalog             catalogRepository
	Auth                authService
	Orders              orderRepository
	OrderCreator        orderCreator
	GiftSales           giftSalesReader
	Gifts               giftService
	Social              social.Store
	Promos              promoService
	CDEK                cdekService
	CDEKOffice          CDEKOfficeCredentials
	Admin               adminRepository
	Saby                sabySyncService
	Push                pushService
	Chat                *chat.Store
	Cart                cartStore
	Packages            packageRepository
	Collections         collectionRepository
	Payments            paymentService
	Settings            settingsService
	Procurement         procurementService
	Reviews             reviewStore
	Refunds             refundService
	ProductPhotos       productPhotoStorage
	CookieSecure        bool
	StaticDir           string
	YandexSuggestKey    string
	DaDataAPIKey        string
	Analytics           analyticsStore
	SiteURL             string
	Readiness           readinessChecker
	Operations          operationsReader
	Flowwow             flowwowService
	Avito               avitoService
}

func NewRouter(logger *slog.Logger, dependencies Dependencies) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/staging/media/{key}", stagingMediaHandler(dependencies.Environment, dependencies.StagingMedia))
	paymentStartLimit := newRateLimiter(30, time.Minute)
	publicCache := newPublicJSONCache()
	publicCatalog := dependencies.Catalog
	invalidateDetails := func() {}
	if dependencies.Catalog != nil {
		cached := newCachedCatalogRepository(dependencies.Catalog)
		publicCatalog = cached
		invalidateDetails = cached.invalidate
	}
	authAPI := authHandlers{
		logger:       logger,
		service:      dependencies.Auth,
		cookieSecure: dependencies.CookieSecure,
	}
	promoLimiter := newRateLimiter(10, 10*time.Minute)
	cdekAPI := cdekHandlers{
		promoLimiter: promoLimiter,
		promos:       dependencies.Promos,
		auth:         dependencies.Auth,
		logger:       logger,
		service:      dependencies.CDEK,
		packages:     dependencies.Packages,
		settings:     dependencies.Settings,
	}
	adminAPI := newAdminHandlers(
		logger,
		dependencies.Auth,
		dependencies.Admin,
		dependencies.Refunds,
	)
	mux.HandleFunc("GET /api/v1/admin/products/{id}/editor-plan", editorPlanHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/catalog-editor/article", editorArticleHandler(adminAPI, dependencies.EditorReferences, dependencies.Flowwow))
	galleryHandler := editorMarketplaceGalleryHandler(adminAPI, dependencies.EditorReferences, dependencies.Flowwow, dependencies.SiteURL, integration.EditorGalleryGroups, (&integration.CatalogPublisher{WBPhotoStorage: dependencies.ProductPhotos}).ImportWBPhotos)
	mux.HandleFunc("GET /api/v1/admin/products/{id}/marketplace-gallery", galleryHandler)
	mux.HandleFunc("GET /api/v1/admin/catalog-editor/marketplace-gallery", galleryHandler)
	mux.HandleFunc("GET /api/v1/admin/products/{id}/marketplace-cards", editorMarketplaceCardsHandler(adminAPI, dependencies.EditorReferences, dependencies.Flowwow))
	mux.HandleFunc("GET /api/v1/admin/products/exchange-status", editorExchangeStatusHandler(adminAPI))
	mux.HandleFunc("PUT /api/v1/admin/products/{id}/editor-plan", editorVersionResponse(editorPlanHandler(adminAPI)))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/editor-plan/sync-existing", editorVersionResponse(editorSyncExistingHandler(adminAPI)))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/editor-publications/{channel}/retry", editorPublicationRetryHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/catalog-editor/references", editorReferencesHandler(adminAPI, dependencies.EditorReferences))

	registerOrderSaleRoutes(mux, adminAPI)
	procurementAPI := newProcurementHandlers(logger, adminAPI, dependencies.Procurement)
	if dependencies.Flowwow != nil {
		mux.HandleFunc("GET /api/v1/admin/flowwow", flowwowHandler(adminAPI, dependencies.Flowwow, "list"))
		mux.HandleFunc("GET /api/v1/admin/flowwow/price-quote", flowwowHandler(adminAPI, dependencies.Flowwow, "price-quote"))
		mux.HandleFunc("GET /api/v1/admin/flowwow/references", flowwowHandler(adminAPI, dependencies.Flowwow, "references"))
		mux.HandleFunc("GET /api/v1/admin/flowwow/products", flowwowHandler(adminAPI, dependencies.Flowwow, "products"))
	}

	if dependencies.Avito != nil {
		mux.HandleFunc("GET /api/v1/admin/avito", avitoListHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("POST /api/v1/admin/avito/import", avitoImportHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("GET /api/v1/admin/avito/products", avitoProductsHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("PUT /api/v1/admin/avito/{itemID}/products", avitoMappingHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("PUT /api/v1/admin/avito/{itemID}/pause", avitoPauseHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("POST /api/v1/admin/avito/reconcile", avitoReconcileHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("PUT /api/v1/admin/avito/publication", avitoPublicationHandler(adminAPI, dependencies.Avito))
		mux.HandleFunc("GET /feeds/avito/{token}", avitoFeedHandler(dependencies.Avito))
	}

	if dependencies.Chat != nil {
		chatAPI := chatHandlers{store: dependencies.Chat, admin: adminAPI, push: dependencies.Push, secure: dependencies.CookieSecure, uploads: newRateLimiter(10, time.Minute)}
		notificationLimiter := newRateLimiter(20, time.Minute)
		for _, prefix := range []string{"/api/v1/chat/notifications", "/api/v1/admin/chat/notifications"} {
			mux.HandleFunc("POST "+prefix, notificationLimiter.guard("Слишком много запросов. Подождите минуту", chatAPI.notifications))
			mux.HandleFunc("DELETE "+prefix, notificationLimiter.guard("Слишком много запросов. Подождите минуту", chatAPI.notifications))
			mux.HandleFunc("POST "+prefix+"/state", chatAPI.notifications)
		}
		chatLimiter := newRateLimiter(30, time.Minute)
		mux.HandleFunc("GET /api/v1/chat", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/chat/unread", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/chat/references", chatAPI.serve)
		mux.HandleFunc("POST /api/v1/chat/messages", chatLimiter.guard("Слишком много сообщений. Подождите минуту", chatAPI.serve))
		mux.HandleFunc("POST /api/v1/chat/read", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/chat/photos/{messageID}", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/chat/attachments/{messageID}", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat/unread", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat/{id}", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat/{id}/references", chatAPI.serve)
		mux.HandleFunc("PATCH /api/v1/admin/chat/{id}", chatAPI.serve)
		mux.HandleFunc("POST /api/v1/admin/chat/{id}/messages", chatAPI.serve)
		mux.HandleFunc("POST /api/v1/admin/chat/{id}/read", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat/{id}/photos/{messageID}", chatAPI.serve)
		mux.HandleFunc("GET /api/v1/admin/chat/{id}/attachments/{messageID}", chatAPI.serve)
	}
	callLimiter := newCallRateLimiter(dependencies.Environment)
	verifyCallLimiter := newRateLimiter(120, time.Minute)
	orderLimiter := newRateLimiter(10, time.Hour)
	suggestLimiter := newRateLimiter(60, time.Minute)
	organizationLimiter := newRateLimiter(30, time.Minute)
	analyticsLimiter := newRateLimiter(240, time.Minute)
	mux.HandleFunc("GET /api/v1/health", func(response http.ResponseWriter, _ *http.Request) {
		writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "version": BuildVersion})
	})
	mux.HandleFunc("GET /api/v1/operations/health", operationsHealthHandler(logger, dependencies.Operations))
	mux.HandleFunc("GET /api/v1/ready", func(response http.ResponseWriter, request *http.Request) {
		if dependencies.Readiness == nil {
			writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "version": BuildVersion})
			return
		}
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		defer cancel()
		if err := dependencies.Readiness.Ping(ctx); err != nil {
			logger.Error("readiness check failed", "error", err)
			writeJSON(response, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "version": BuildVersion})
			return
		}
		writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "version": BuildVersion})
	})
	mux.HandleFunc("POST /api/v1/analytics/events", analyticsLimiter.guard("Слишком много событий", analyticsEventsHandler(logger, dependencies.Auth, dependencies.Analytics)))
	mux.HandleFunc("GET /api/v1/analytics/config", analyticsConfigHandler(dependencies.Settings))
	mux.Handle("GET /api/v1/catalog", catalogHandler(logger, publicCatalog, publicCache))
	mux.Handle("GET /api/v1/categories", categoriesHandler(logger, publicCatalog, publicCache))
	mux.Handle("GET /api/v1/collections", collectionsHandler(logger, dependencies.Collections, publicCache))
	mux.Handle("GET /api/v1/products/{slug}", productDetailHandler(logger, publicCatalog))
	mux.HandleFunc("POST /api/v1/products/{slug}/reviews", createReviewHandler(logger, dependencies.Auth, dependencies.Reviews))
	mux.HandleFunc("GET /api/v1/review-photos/{id}", reviewPhotoHandler(dependencies.Reviews))
	if dependencies.Reviews != nil {
		mux.HandleFunc("GET /api/v1/account/reviews", accountReviewsHandler(dependencies.Auth, dependencies.Reviews))
		mux.HandleFunc("PATCH /api/v1/account/reviews/{id}", updateAccountReviewHandler(dependencies.Auth, dependencies.Reviews))
	}
	mux.HandleFunc("POST /api/v1/auth/request-code", callLimiter.guard(
		"Слишком много запросов звонка. Попробуйте через несколько минут",
		authAPI.requestCode,
	))
	mux.HandleFunc("POST /api/v1/auth/verify-code", verifyCallLimiter.guard("Слишком много проверок. Подождите минуту", authAPI.verifyCode))
	mux.HandleFunc("POST /api/v1/auth/logout", authAPI.logout)
	mux.HandleFunc("GET /api/v1/auth/me", authAPI.me)
	mux.Handle(
		"GET /api/v1/account/orders",
		accountOrdersHandler(logger, dependencies.Auth, dependencies.Orders),
	)
	if dependencies.Cart != nil {
		cartProducts, _ := dependencies.Catalog.(cartProductRepository)
		cartAPI := cartHandler(logger, dependencies.Auth, dependencies.Cart, cartProducts, dependencies.CookieSecure)
		mux.Handle("GET /api/v1/cart", cartAPI)
		mux.Handle("PUT /api/v1/cart", cartAPI)
		mux.Handle("GET /api/v1/account/cart", cartAPI)
		mux.Handle("PUT /api/v1/account/cart", cartAPI)
	}
	mux.HandleFunc("PUT /api/v1/account/profile", authAPI.updateProfile)
	mux.HandleFunc("PUT /api/v1/account/avatar", authAPI.uploadAvatar)
	mux.HandleFunc("DELETE /api/v1/account/avatar", authAPI.deleteAvatar)
	mux.HandleFunc("GET /api/v1/account/avatar", authAPI.avatar)
	mux.Handle(
		"GET /api/v1/account/orders/{orderNumber}",
		accountOrderHandler(logger, dependencies.Auth, dependencies.Orders),
	)
	mux.HandleFunc("GET /api/v1/address/suggest", suggestLimiter.guard(
		"Слишком много запросов. Введите адрес вручную",
		addressSuggestHandler(logger, dependencies.YandexSuggestKey, dependencies.Environment).ServeHTTP,
	))
	mux.HandleFunc("GET /api/v1/organizations/suggest", organizationLimiter.guard(
		"Слишком много запросов. Попробуйте позже",
		organizationSuggestHandler(logger, dependencies.DaDataAPIKey).ServeHTTP,
	))

	mux.Handle("GET /api/v1/push/key", pushKeyHandler(dependencies.Push))
	mux.Handle(
		"POST /api/v1/push/subscribe",
		pushSubscribeHandler(logger, dependencies.Auth, dependencies.Push),
	)
	mux.Handle("POST /api/v1/push/unsubscribe", pushUnsubscribeHandler(logger, dependencies.Push))
	mux.Handle(
		"GET /api/v1/payments/methods",
		paymentMethodsHandler(dependencies.Auth, dependencies.Payments),
	)
	mux.Handle(
		"POST /api/v1/payments/orders/{orderNumber}",
		paymentStartLimit.guard("Слишком много попыток оплаты. Попробуйте позже", startPaymentHandler(logger, dependencies.Auth, dependencies.Payments).ServeHTTP),
	)
	mux.Handle("POST /api/v1/payments/shipment-offers/{token}", paymentStartLimit.guard("Слишком много попыток оплаты. Попробуйте позже", startShipmentOfferPaymentHandler(logger, dependencies.Auth, dependencies.Payments).ServeHTTP))
	mux.Handle(
		"POST /api/v1/payments/yookassa/webhook",
		yooKassaWebhookHandler(logger, dependencies.Payments),
	)
	express := expressAPI(dependencies, adminAPI)
	mux.HandleFunc("GET /api/v1/delivery/yandex", express)
	mux.HandleFunc("POST /api/v1/delivery/yandex", newRateLimiter(24, time.Minute).guard("Повторите расчёт через минуту", express))
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/yandex", express)
	mux.HandleFunc("GET /api/v1/delivery/cdek", cdekAPI.get)
	mux.HandleFunc("POST /api/v1/delivery/cdek", cdekAPI.calculate)
	gifts := giftHandlers{adminAPI, dependencies.Gifts, dependencies.GiftSales}
	mux.HandleFunc("GET /api/v1/gifts/widget", gifts.widget)
	mux.HandleFunc("PUT /api/v1/admin/gifts/widget", gifts.configureWidget)
	mux.HandleFunc("GET /api/v1/admin/gifts/payments", newRateLimiter(12, time.Minute).guard("Повторите через минуту", gifts.payments))
	mux.HandleFunc("GET /api/v1/admin/gifts/sales", newRateLimiter(6, time.Minute).guard("Повторите через минуту", gifts.sales(dependencies.GiftSales)))
	mux.HandleFunc("GET /api/v1/admin/gifts", gifts.list)
	mux.HandleFunc("POST /api/v1/admin/gifts", newRateLimiter(120, time.Minute).guard("Повторите через минуту", gifts.action))
	mux.HandleFunc("POST /api/v1/gifts/check", newRateLimiter(12, 10*time.Minute).guard("Повторите через 10 минут", gifts.check))
	content := socialHandlers{adminAPI, dependencies.Social}
	mux.HandleFunc("GET /api/v1/admin/social", content.plan)
	mux.HandleFunc("POST /api/v1/admin/social", content.plan)
	promos := promoHandlers{adminAPI, dependencies.Promos}
	mux.HandleFunc("GET /api/v1/admin/promo-codes", promos.list)
	mux.HandleFunc("POST /api/v1/admin/promo-codes", promos.issue)
	mux.HandleFunc("POST /api/v1/admin/promo-codes/revoke", promos.revoke)

	mux.HandleFunc("POST /api/v1/promo-codes/check", promoLimiter.guard("Слишком много проверок. Попробуйте через 10 минут", promos.preview))
	mux.HandleFunc("POST /api/v1/orders", orderLimiter.guard(
		"Слишком много заказов подряд. Позвоните нам, если это ошибка",
		createOrderHandler(
			logger,
			dependencies.Auth,
			dependencies.OrderCreator,
			dependencies.Payments,
			dependencies.Analytics,
		).ServeHTTP,
	))
	settingsAPI := settingsHandlers{
		logger: logger, auth: dependencies.Auth, settings: dependencies.Settings,
	}
	mux.HandleFunc("GET /api/v1/admin/settings", settingsAPI.get)
	mux.HandleFunc("PUT /api/v1/admin/settings", settingsAPI.update)
	mux.HandleFunc("GET /api/v1/admin/catalog-editor/settings", editorSettingsHandler(adminAPI, dependencies.Settings))
	mux.HandleFunc("GET /api/v1/admin/dashboard", adminAPI.dashboard)
	mux.HandleFunc("GET /api/v1/admin/instructions/cdek-credentials", adminAPI.cdekOfficeCredentials(dependencies.CDEKOffice))
	mux.HandleFunc("GET /api/v1/admin/operations", adminOperationsHandler(adminAPI, dependencies.Operations))
	mux.HandleFunc("GET /api/v1/admin/analytics/metrika", analyticsMetrikaStatusHandler(logger, adminAPI, dependencies.Analytics))
	mux.HandleFunc("GET /api/v1/admin/analytics", analyticsSummaryHandler(logger, adminAPI, dependencies.Analytics))
	mux.HandleFunc("GET /api/v1/admin/customers", adminAPI.customers)
	mux.HandleFunc("PATCH /api/v1/admin/customers/{id}", adminAPI.updateCustomer)
	mux.HandleFunc("GET /api/v1/admin/orders", adminAPI.orders)
	mux.HandleFunc("GET /api/v1/admin/orders/{id}/cdek", adminAPI.orderCDEK)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/cdek", adminAPI.updateOrderCDEK)
	mux.HandleFunc("GET /api/v1/admin/orders/{id}/packing", adminAPI.orderPacking)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/packing/quote", adminAPI.quoteOrderPacking)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/packing/finalize", adminAPI.finalizeOrderPacking)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/packing/reopen", adminAPI.reopenOrderPacking)
	mux.HandleFunc("PATCH /api/v1/admin/orders/{id}", adminAPI.updateOrder)
	mux.HandleFunc("GET /api/v1/admin/orders/{id}/adjustment", adminAPI.orderAdjustmentState)
	mux.HandleFunc("PATCH /api/v1/admin/orders/{id}/contents", adminAPI.editOrderContents)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/refund", adminAPI.refundOrderAmount)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/refunds/{refundID}/resolve", adminAPI.resolveRefund)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payments/{paymentID}/settlement-receipt", adminAPI.settlePaymentReceipt)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payment-link", adminAPI.createOrderPaymentLink)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payment-link/renew", adminAPI.renewOrderPaymentLink)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payments/{paymentID}/recover", adminAPI.recoverUnknownPayment)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payments/{paymentID}/resolve", adminAPI.resolveUnknownPayment)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/payments/{paymentID}/dismiss", adminAPI.dismissUnknownPayment)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/shipment-offers", adminAPI.createShipmentOffer)
	mux.HandleFunc("POST /api/v1/admin/orders/{id}/shipment-offers/quote", adminAPI.quoteShipmentOffer)
	mux.HandleFunc("POST /api/v1/admin/shipment-offers/{id}/send", adminAPI.sendShipmentOffer)
	mux.HandleFunc("GET /api/v1/discount-plants", adminAPI.discountPlants)
	mux.HandleFunc("GET /api/v1/discount-plants/{id}/photo", adminAPI.discountPlantPhoto)
	mux.HandleFunc("GET /api/v1/admin/returns/{id}", adminAPI.marketplaceReturn)
	mux.HandleFunc("GET /api/v1/admin/returns", adminAPI.marketplaceReturns)
	mux.HandleFunc("GET /api/v1/admin/returns/products", adminAPI.returnProducts)
	mux.HandleFunc("GET /api/v1/admin/returns/documents", adminAPI.returnDocuments)
	mux.HandleFunc("POST /api/v1/admin/returns/receipt-batch", adminAPI.returnReceiptBatch)
	mux.HandleFunc("POST /api/v1/admin/returns/labels", adminAPI.returnLabels)
	mux.HandleFunc("DELETE /api/v1/admin/returns", adminAPI.deleteReturns)
	mux.HandleFunc("GET /api/v1/admin/returns/archive", adminAPI.archivedReturns)
	mux.HandleFunc("POST /api/v1/admin/returns/restore", adminAPI.restoreReturns)
	mux.HandleFunc("DELETE /api/v1/admin/returns/{id}/photos/{photoID}", adminAPI.archiveReturnPhoto)
	mux.HandleFunc("POST /api/v1/admin/returns/{id}/photos/{photoID}/restore", adminAPI.archiveReturnPhoto)
	mux.HandleFunc("GET /api/v1/admin/returns/intake-draft", adminAPI.returnIntakeDraft)
	mux.HandleFunc("GET /api/v1/admin/returns/intakes/{intakeID}", adminAPI.returnIntake)
	mux.HandleFunc("PATCH /api/v1/admin/returns/intakes/{intakeID}", adminAPI.updateReturnIntake)
	mux.HandleFunc("PUT /api/v1/admin/returns/intakes/{intakeID}", adminAPI.saveReturnIntakeDraft)
	mux.HandleFunc("POST /api/v1/admin/returns/intakes/{intakeID}/save", adminAPI.acceptReturnIntake)
	mux.HandleFunc("POST /api/v1/admin/returns/intakes/{intakeID}/receipt", adminAPI.acceptReturnIntake)
	mux.HandleFunc("POST /api/v1/admin/returns", adminAPI.createMarketplaceReturns)
	mux.HandleFunc("PATCH /api/v1/admin/returns/{id}", adminAPI.updateMarketplaceReturn)
	mux.HandleFunc("POST /api/v1/admin/returns/{id}/receipt", adminAPI.createReturnReceipt)
	mux.HandleFunc("POST /api/v1/admin/returns/{id}/photos", adminAPI.addReturnPhoto)
	mux.HandleFunc("GET /api/v1/admin/return-photos/{id}", adminAPI.returnPhoto)
	mux.HandleFunc("GET /api/v1/admin/products", adminAPI.products)
	mux.HandleFunc("DELETE /api/v1/admin/products", adminAPI.deleteDraftProducts)
	mux.HandleFunc("POST /api/v1/admin/products/publish", adminAPI.publishDraftProducts)
	mux.HandleFunc("POST /api/v1/admin/products", adminAPI.createProduct)
	mux.HandleFunc("POST /api/v1/admin/products/import", adminAPI.importProducts)
	mux.HandleFunc("POST /api/v1/admin/products/detach-variant", adminAPI.detachVariant)
	mux.HandleFunc("POST /api/v1/admin/products/merge", adminAPI.mergeProducts)
	mux.HandleFunc("POST /api/v1/admin/products/merge-published", adminAPI.mergePublishedProducts)
	mux.HandleFunc("POST /api/v1/admin/products/merge-published/preview", adminAPI.previewPublishedMerge)
	mux.HandleFunc("PATCH /api/v1/admin/products/{id}", editorVersionResponse(adminAPI.updateProduct))
	mux.HandleFunc("DELETE /api/v1/admin/products/{id}", adminAPI.removeProduct)
	registerAdminCatalogToolRoutes(mux, adminAPI, dependencies.ProductPhotos)
	if dependencies.Reviews != nil {
		mux.HandleFunc("GET /api/v1/admin/reviews", pendingReviewsHandler(adminAPI, dependencies.Reviews))
		mux.HandleFunc("GET /api/v1/admin/review-media/{id}", moderationMediaHandler(adminAPI, dependencies.Reviews))
		mux.HandleFunc("PATCH /api/v1/admin/reviews/{id}", moderateReviewHandler(adminAPI, dependencies.Reviews))
	}
	mux.HandleFunc("GET /api/v1/admin/collections", adminAPI.collections)
	mux.HandleFunc("PATCH /api/v1/admin/collections/{id}", adminAPI.updateCollection)
	mux.HandleFunc("GET /api/v1/admin/categories", adminAPI.categories)
	mux.HandleFunc("GET /api/v1/admin/categories/{id}/attributes", adminAPI.categoryAttributes)
	mux.HandleFunc("GET /api/v1/admin/catalog/media-health", adminAPI.catalogMediaHealth)
	mux.HandleFunc("POST /api/v1/admin/categories", adminAPI.createCategory)
	mux.HandleFunc("PATCH /api/v1/admin/categories/{id}", adminAPI.updateCategory)
	mux.HandleFunc("DELETE /api/v1/admin/categories/{id}", adminAPI.deleteCategory)
	mux.HandleFunc("GET /api/v1/admin/procurement", procurementAPI.dashboard)
	mux.HandleFunc("PUT /api/v1/admin/procurement/settings", procurementAPI.updateSettings)
	mux.HandleFunc("POST /api/v1/admin/procurement/settings/example", procurementAPI.pricingExample)
	mux.HandleFunc("POST /api/v1/admin/procurement/pricing/preview", procurementAPI.previewUnitPrice)
	mux.HandleFunc("POST /api/v1/admin/procurement/suppliers", procurementAPI.createSupplier)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/suppliers/{id}", procurementAPI.updateSupplier)
	mux.HandleFunc("GET /api/v1/admin/procurement/documents/{id}/source.pdf", procurementAPI.documentPDF)
	mux.HandleFunc("DELETE /api/v1/admin/procurement/suppliers/{id}", procurementAPI.deleteSupplier)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders", procurementAPI.createOrder)
	mux.HandleFunc("POST /api/v1/admin/procurement/plans", procurementAPI.createPlan)
	mux.HandleFunc("GET /api/v1/admin/procurement/plans/draft", procurementAPI.loadPlanDraft)
	mux.HandleFunc("PUT /api/v1/admin/procurement/plans/draft", procurementAPI.savePlanDraft)
	mux.HandleFunc("DELETE /api/v1/admin/procurement/plans/draft", procurementAPI.deletePlanDraft)
	mux.HandleFunc("GET /api/v1/admin/procurement/plan-drafts", procurementAPI.listNamedPlanDrafts)
	mux.HandleFunc("POST /api/v1/admin/procurement/plan-drafts", procurementAPI.createNamedPlanDraft)
	mux.HandleFunc("GET /api/v1/admin/procurement/plan-drafts/{id}", procurementAPI.loadNamedPlanDraft)
	mux.HandleFunc("PUT /api/v1/admin/procurement/plan-drafts/{id}", procurementAPI.updateNamedPlanDraft)
	mux.HandleFunc("DELETE /api/v1/admin/procurement/plan-drafts/{id}", procurementAPI.deleteNamedPlanDraft)
	mux.HandleFunc("POST /api/v1/admin/procurement/plans/preview", procurementAPI.previewPlan)
	mux.HandleFunc("GET /api/v1/admin/procurement/orders/{id}", procurementAPI.orderDetail)
	mux.HandleFunc("GET /api/v1/admin/procurement/orders/{id}/flowwow-prices", procurementAPI.flowwowPrices)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders/{id}/flowwow-prices", procurementAPI.flowwowPrices)
	mux.HandleFunc("GET /api/v1/admin/procurement/orders/{id}/saby-prices.xlsx", procurementAPI.sabyPriceXLSX)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders/{id}/saby-prices.xlsx", procurementAPI.sabyPriceXLSX)
	mux.HandleFunc("GET /api/v1/admin/procurement/orders/{id}/receiving.pdf", procurementAPI.receivingPDF)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders/{id}/calculate", procurementAPI.calculateOrder)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/orders/{id}/status", procurementAPI.updateOrderStatus)
	mux.HandleFunc("DELETE /api/v1/admin/procurement/orders/{id}", procurementAPI.deleteOrder)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders/{id}/measurements", procurementAPI.saveReceiptSizes)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/order-lines/{id}", procurementAPI.updateOrderLine)
	mux.HandleFunc("POST /api/v1/admin/procurement/orders/{id}/batches", procurementAPI.prepareBatch)
	mux.HandleFunc("POST /api/v1/admin/procurement/documents", procurementAPI.importDocument)
	mux.HandleFunc("GET /api/v1/admin/procurement/nomenclature", procurementAPI.searchNomenclature)
	mux.HandleFunc("POST /api/v1/admin/procurement/nomenclature/balances", procurementAPI.nomenclatureBalances)
	mux.HandleFunc("GET /api/v1/admin/procurement/sales/unlinked", procurementAPI.unlinkedSales)
	mux.HandleFunc("GET /api/v1/admin/procurement/sales/nomenclature", procurementAPI.linkableNomenclature)
	mux.HandleFunc("POST /api/v1/admin/procurement/sales/link", procurementAPI.linkSales)
	mux.HandleFunc("PUT /api/v1/admin/procurement/sales/ignore", procurementAPI.ignoreSales)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/aliases/{id}", procurementAPI.resolveAlias)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/availability", procurementAPI.updateAvailability)
	mux.HandleFunc("PUT /api/v1/admin/procurement/exclusions", procurementAPI.updateExclusion)
	mux.HandleFunc("POST /api/v1/admin/procurement/requests", procurementAPI.createRequest)
	mux.HandleFunc("PATCH /api/v1/admin/procurement/requests/{id}", procurementAPI.updateRequest)
	mux.HandleFunc("GET /api/v1/admin/procurement/products", procurementAPI.listProducts)
	mux.HandleFunc("PUT /api/v1/admin/procurement/products", procurementAPI.updateProduct)
	mux.HandleFunc("PUT /api/v1/admin/procurement/recommendations/supplier", procurementAPI.assignSupplier)
	mux.HandleFunc("POST /api/v1/admin/procurement/batches/{id}/approve", procurementAPI.approveBatch)
	mux.HandleFunc("POST /api/v1/admin/procurement/batches/{id}/retry", procurementAPI.retryBatch)
	mux.HandleFunc("POST /api/v1/admin/procurement/batches/{id}/recheck-receipt", procurementAPI.recheckReceipt)
	mux.HandleFunc("POST /api/v1/admin/procurement/integrations/{channel}/check", procurementAPI.checkIntegration)
	mux.HandleFunc("POST /api/v1/admin/procurement/integrations/{channel}/catalog", procurementAPI.syncChannelCatalog)
	mux.Handle("POST /api/v1/integrations/saby/catalog", sabyCatalogSyncHandler(logger, dependencies.Saby))
	mux.Handle("POST /api/v1/integrations/saby/sales", sabySalesSyncHandler(logger, dependencies.Saby))

	var handler http.Handler = mux
	if dependencies.StaticDir != "" {
		// Настройки магазина умеют больше, чем требует этот интерфейс, поэтому
		// чтение номера счётчика берётся приведением: без настроек магазин
		// работает как раньше, просто без аналитики.
		analytics, _ := dependencies.Settings.(analyticsSettings)
		feedRepository, _ := dependencies.Catalog.(feedCatalog)
		handler = spaFallback(
			logger, mux, dependencies.StaticDir,
			sitemapHandler(logger, publicCatalog, dependencies.Collections, dependencies.SiteURL), productFeedHandler(logger, feedRepository, dependencies.SiteURL), publicCatalog,
			publicCatalog, dependencies.Collections,
			analytics, dependencies.SiteURL, dependencies.StaticAssetsBaseURL,
		)
	}
	handler = guardAdminPages(adminAPI, handler)
	handler = canonicalHostRedirect(dependencies.SiteURL, handler)
	return requestLogger(logger, invalidatePublicCacheAfterMutation(publicCache, invalidateDetails,
		gzipResponses(securityHeaders(dependencies.CookieSecure, rejectCrossOriginMutations(dependencies.SiteURL, recoverPanics(logger, handler))))))
}

func requestLogger(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		startedAt := time.Now()
		requestID := newRequestID()
		response.Header().Set("X-Request-ID", requestID)
		ctx, metrics := perf.WithRequest(request.Context())
		request = request.WithContext(ctx)
		writer := &requestMetricsWriter{ResponseWriter: response}
		next.ServeHTTP(writer, request)
		duration := time.Since(startedAt)
		queries, sqlDuration := metrics.Snapshot()
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		route := request.Pattern
		if route == "" {
			route = request.URL.Path
		}
		ttfb := duration
		if !writer.firstByte.IsZero() {
			ttfb = writer.firstByte.Sub(startedAt)
		}
		logger.Info("http request",
			"request_id", requestID,
			"method", request.Method,
			"route", route,
			"status", status,
			"duration_ms", float64(duration.Microseconds())/1000,
			"ttfb_ms", float64(ttfb.Microseconds())/1000,
			"sql_ms", float64(sqlDuration.Microseconds())/1000,
			"sql_queries", queries,
			"response_write_ms", float64(writer.writeDuration.Microseconds())/1000,
			"response_bytes", writer.bytes,
		)
	})
}

type requestMetricsWriter struct {
	http.ResponseWriter
	status        int
	bytes         int64
	firstByte     time.Time
	writeDuration time.Duration
}

func (writer *requestMetricsWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

func (writer *requestMetricsWriter) WriteHeader(status int) {
	if writer.status != 0 {
		return
	}
	writer.status = status
	writer.firstByte = time.Now()
	started := time.Now()
	writer.ResponseWriter.WriteHeader(status)
	writer.writeDuration += time.Since(started)
}

func (writer *requestMetricsWriter) Write(body []byte) (int, error) {
	if writer.status == 0 {
		writer.WriteHeader(http.StatusOK)
	}
	started := time.Now()
	written, err := writer.ResponseWriter.Write(body)
	writer.writeDuration += time.Since(started)
	writer.bytes += int64(written)
	return written, err
}

func newRequestID() string {
	var value [12]byte
	if _, err := rand.Read(value[:]); err == nil {
		return hex.EncodeToString(value[:])
	}
	return hex.EncodeToString([]byte(time.Now().UTC().Format("150405.000000")))
}

func recoverPanics(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("request panic", "value", recovered)
				writeJSON(response, http.StatusInternalServerError, errorResponse{Error: "Внутренняя ошибка сервера"})
			}
		}()
		next.ServeHTTP(response, request)
	})
}
