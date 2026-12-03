package procurement

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrInvalidInput        = errors.New("invalid procurement input")
	ErrNotFound            = errors.New("procurement entity not found")
	ErrDuplicate           = errors.New("procurement document already imported")
	ErrOrderNotCancelled   = errors.New("procurement order is not cancelled")
	ErrSupplierInUse       = errors.New("procurement supplier is in use")
	ErrUnsupportedDocument = errors.New("unsupported procurement document")
)

// UserFacingError is a checked integration/preflight problem that an
// operator can fix. Unlike an internal database error, its text is safe and
// useful to return to the admin interface verbatim.
type UserFacingError struct{ Message string }

func (err *UserFacingError) Error() string { return err.Message }

const (
	KindInternational = "international"
	KindDomestic      = "domestic"

	SourceRecommendation = "recommendation"
	SourceManual         = "manual"
	SourceInvoice        = "invoice"
	SourcePaymentInvoice = "payment_invoice"
)

type Actor struct {
	CustomerID int64
	Role       string
}

type Summary struct {
	OpenOrders         int `json:"openOrders"`
	UnresolvedAliases  int `json:"unresolvedAliases"`
	AvailabilityChecks int `json:"availabilityChecks"`
	OpenRequests       int `json:"openRequests"`
}

type Dashboard struct {
	Summary           Summary                 `json:"summary"`
	Integrations      IntegrationStatus       `json:"integrations"`
	Settings          PricingSettings         `json:"settings"`
	Suppliers         []Supplier              `json:"suppliers"`
	Orders            []OrderSummary          `json:"orders"`
	Documents         []DocumentSummary       `json:"documents"`
	Review            []AliasReview           `json:"review"`
	Requests          []Request               `json:"requests"`
	Availability      []AvailabilityItem      `json:"availability"`
	Recommendations   []Recommendation        `json:"recommendations"`
	SalesSync         []SalesSyncStatus       `json:"salesSync"`
	IntegrationHealth []IntegrationHealth     `json:"integrationHealth"`
	IntegrationSync   []IntegrationSyncStatus `json:"integrationSync"`
}

type PricingSettings struct {
	Economics               PricingEconomics `json:"economics"`
	Version                 int              `json:"version"`
	DefaultExchangeRate     float64          `json:"defaultExchangeRate"`
	TrolleyCostCurrency     float64          `json:"trolleyCostCurrency"`
	TrolleyCostRUB          float64          `json:"trolleyCostRub"`
	TrolleyVolumeCM3        float64          `json:"trolleyVolumeCm3"`
	TrolleyFillRatio        float64          `json:"trolleyFillRatio"`
	ReturnLossRate          float64          `json:"returnLossRate"`
	MarketplaceCostRate     float64          `json:"marketplaceCostRate"`
	TaxRate                 float64          `json:"taxRate"`
	ReserveRate             float64          `json:"reserveRate"`
	PackageRUB              float64          `json:"packageRub"`
	PriceChangeThreshold    float64          `json:"priceChangeThreshold"`
	MarketplaceStrikeMarkup float64          `json:"marketplaceStrikeMarkup"`
	RecommendationDays      int              `json:"recommendationDays"`
	TargetCoverDays         int              `json:"targetCoverDays"`
	RetailMarkupMultiplier  float64          `json:"retailMarkupMultiplier"`
	RoundPrices             bool             `json:"roundPrices"`
	// MarketplaceLogisticsPerCM — сколько рублей за сантиметр высоты
	// растения площадка берёт за доставку. В исходной книге это был
	// столбец «Логистика» = высота × 10.
	MarketplaceLogisticsPerCM float64 `json:"marketplaceLogisticsPerCm"`
}

type Supplier struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Kind            string    `json:"kind"`
	CountryCode     string    `json:"countryCode"`
	TaxID           string    `json:"taxId"`
	KPP             string    `json:"kpp"`
	DefaultCurrency string    `json:"defaultCurrency"`
	Active          bool      `json:"active"`
	CreatedAt       time.Time `json:"createdAt"`
}

type SupplierCreate struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	CountryCode     string `json:"countryCode"`
	TaxID           string `json:"taxId"`
	KPP             string `json:"kpp"`
	DefaultCurrency string `json:"defaultCurrency"`
}

type OrderSummary struct {
	Title          string     `json:"title"`
	PendingReview  int        `json:"pendingReview"`
	FailedActions  int        `json:"failedActions"`
	ID             int64      `json:"id"`
	SupplierID     int64      `json:"supplierId"`
	SupplierName   string     `json:"supplierName"`
	OrderNumber    string     `json:"orderNumber"`
	DocumentNumber string     `json:"documentNumber"`
	DocumentDate   *time.Time `json:"documentDate,omitempty"`
	SourceKind     string     `json:"sourceKind"`
	Currency       string     `json:"currency"`
	Status         string     `json:"status"`
	Lines          int        `json:"lines"`
	Units          int        `json:"units"`
	Total          float64    `json:"total"`
	Unmatched      int        `json:"unmatched"`
	CreatedAt      time.Time  `json:"createdAt"`

	ExpectedArrivalDate string `json:"expectedArrivalDate,omitempty"`
}

type OrderCreate struct {
	SupplierID  int64  `json:"supplierId"`
	OrderNumber string `json:"orderNumber"`
	SourceKind  string `json:"sourceKind"`
	Currency    string `json:"currency"`
	Notes       string `json:"notes"`
}

type PlanCreate struct {
	Title       string            `json:"title"`
	SourceKind  string            `json:"sourceKind"`
	Costs       *CalculationInput `json:"costs,omitempty"`
	SupplierID  int64             `json:"supplierId"`
	OrderNumber string            `json:"orderNumber"`
	Items       []PlanItem        `json:"items"`
}

type PlanItem struct {
	SiteVariantID     int64    `json:"siteVariantId,omitempty"`
	Category          string   `json:"category"`
	SabyID            string   `json:"sabyId"`
	RawName           string   `json:"rawName"`
	SupplierArticle   string   `json:"supplierArticle"`
	Quantity          int      `json:"quantity"`
	PackageCount      int      `json:"packageCount"`
	UnitsPerPackage   int      `json:"unitsPerPackage"`
	ExpectedUnitPrice float64  `json:"expectedUnitPrice"`
	PotDiameterCM     *float64 `json:"potDiameterCm,omitempty"`
	HeightCM          *float64 `json:"heightCm,omitempty"`
	LoadUnit          string   `json:"loadUnit"`
}

type OrderCosts struct {
	AdditionalCostsRUB         float64 `json:"additionalCostsRub"`
	SupplierChargesRUB         float64 `json:"supplierChargesRub"`
	ReturnableDepositRUB       float64 `json:"returnableDepositRub"`
	ExchangeRate               float64 `json:"exchangeRate"`
	CurrentDefaultExchangeRate float64 `json:"currentDefaultExchangeRate"`
	TrolleyCostCurrency        float64 `json:"trolleyCostCurrency"`
	TrolleyCostRUB             float64 `json:"trolleyCostRub"`
	DeliveryToMoscowRUB        float64 `json:"deliveryToMoscowRub"`
	DeliveryToRyazanRUB        float64 `json:"deliveryToRyazanRub"`
}

type OrderDetail struct {
	ReceiptSizeChannels []string             `json:"receiptSizeChannels,omitempty"`
	UnifiedPreview      *UnifiedOrderPreview `json:"unifiedPreview,omitempty"`
	Order               OrderSummary         `json:"order"`
	Costs               OrderCosts           `json:"costs"`
	Validation          OrderValidation      `json:"validation"`
	Lines               []OrderLine          `json:"lines"`
	Batches             []ActionBatch        `json:"batches"`
}

type OrderValidation struct {
	PendingAssortments         int      `json:"pendingAssortments"`
	PendingCatalog             int      `json:"pendingCatalog"`
	CanPrepareReceipt          bool     `json:"canPrepareReceipt"`
	CanPrepareMixReceipt       bool     `json:"canPrepareMixReceipt"`
	CanCompleteReceipt         bool     `json:"canCompleteReceipt"`
	MissingReceiptSabyCards    int      `json:"missingReceiptSabyCards"`
	MissingMixReceiptSabyCards int      `json:"missingMixReceiptSabyCards"`
	CanCalculate               bool     `json:"canCalculate"`
	CanPrepareActions          bool     `json:"canPrepareActions"`
	Blockers                   []string `json:"blockers"`
	ArithmeticMismatch         int      `json:"arithmeticMismatch"`
	ComparisonMismatch         int      `json:"comparisonMismatch"`
	MissingDimensions          int      `json:"missingDimensions"`
	MissingLoadUnits           int      `json:"missingLoadUnits"`
	InvalidLines               int      `json:"invalidLines"`
	Unmatched                  int      `json:"unmatched"`
	TrolleyCount               int      `json:"trolleyCount"`
	ExpectedTrolleyRUB         float64  `json:"expectedTrolleyRub"`
	AllocatedTrolleyRUB        float64  `json:"allocatedTrolleyRub"`
	ExpectedRyazanRUB          float64  `json:"expectedRyazanRub"`
	AllocatedRyazanRUB         float64  `json:"allocatedRyazanRub"`
}

type ReceivingAllocation struct {
	CurrentRetailRUB  float64 `json:"currentRetailRub"`
	PriceChangeNeeded bool    `json:"priceChangeNeeded"`
	SabyID            string  `json:"sabyId"`
	Name              string  `json:"name"`
	Code              string  `json:"code"`
	Quantity          int     `json:"quantity"`
}

type OrderLine struct {
	InvoiceDocumentID            *int64                       `json:"invoiceDocumentId,omitempty"`
	DeliveryPotDiameterCM        *float64                     `json:"deliveryPotDiameterCm,omitempty"`
	DeliveryHeightCM             *float64                     `json:"deliveryHeightCm,omitempty"`
	InvoicePotDiameterCM         *float64                     `json:"invoicePotDiameterCm,omitempty"`
	InvoiceHeightCM              *float64                     `json:"invoiceHeightCm,omitempty"`
	ReceiptPotDiameterCM         *float64                     `json:"receiptPotDiameterCm,omitempty"`
	ReceiptHeightCM              *float64                     `json:"receiptHeightCm,omitempty"`
	PublicationValues            map[string]PublicationValues `json:"publicationValues,omitempty"`
	CatalogueName                string                       `json:"catalogueName"`
	CataloguePotDiameterCM       *float64                     `json:"cataloguePotDiameterCm,omitempty"`
	CatalogueHeightCM            *float64                     `json:"catalogueHeightCm,omitempty"`
	CatalogueLabel               string                       `json:"catalogueLabel"`
	ChannelPrices                map[string]int64             `json:"channelPrices"`
	LabelRetailRUB               *float64                     `json:"labelRetailRub,omitempty"`
	LabelReprintNeeded           bool                         `json:"labelReprintNeeded"`
	AdditionalPurchaseUnitRUB    *float64                     `json:"additionalPurchaseUnitRub,omitempty"`
	RetailOverrideRUB            *int64                       `json:"retailOverrideRub,omitempty"`
	ChannelCosts                 map[string]ChannelCosts      `json:"channelCosts"`
	ChannelQuotes                map[string]ChannelQuote      `json:"channelQuotes"`
	DimensionWarning             string                       `json:"dimensionWarning"`
	DimensionsReviewed           bool                         `json:"dimensionsReviewed"`
	ReceivingMode                string                       `json:"receivingMode"`
	ReceivingAllocations         []ReceivingAllocation        `json:"receivingAllocations"`
	CustomerHandedOver           bool                         `json:"customerHandedOver"`
	MatchAlias                   *AliasReview                 `json:"matchAlias,omitempty"`
	InvoiceComponents            json.RawMessage              `json:"invoiceComponents,omitempty"`
	ID                           int64                        `json:"id"`
	CanonicalVariantID           *int64                       `json:"canonicalVariantId,omitempty"`
	SabyID                       string                       `json:"sabyId"`
	SabyCode                     string                       `json:"sabyCode"`
	SabyName                     string                       `json:"sabyName"`
	RawName                      string                       `json:"rawName"`
	SupplierArticle              string                       `json:"supplierArticle"`
	SupplierCategory             string                       `json:"supplierCategory"`
	PackageCount                 *int                         `json:"packageCount,omitempty"`
	UnitsPerPackage              *int                         `json:"unitsPerPackage,omitempty"`
	InvoiceRawName               string                       `json:"invoiceRawName"`
	InvoiceSupplierArticle       string                       `json:"invoiceSupplierArticle"`
	ReconciliationStatus         string                       `json:"reconciliationStatus"`
	InvoiceExcluded              bool                         `json:"invoiceExcluded"`
	InvoiceExclusionReason       string                       `json:"invoiceExclusionReason"`
	Quantity                     int                          `json:"quantity"`
	OrderedQuantity              int                          `json:"orderedQuantity"`
	InvoicedQuantity             *int                         `json:"invoicedQuantity,omitempty"`
	UnitPrice                    float64                      `json:"unitPrice"`
	ExpectedUnitPrice            *float64                     `json:"expectedUnitPrice,omitempty"`
	LoadUnit                     string                       `json:"loadUnit"`
	PotDiameterCM                *float64                     `json:"potDiameterCm,omitempty"`
	HeightCM                     *float64                     `json:"heightCm,omitempty"`
	MatchStatus                  string                       `json:"matchStatus"`
	PurchaseUnitRUB              *float64                     `json:"purchaseUnitRub,omitempty"`
	TrolleyDeliveryUnitRUB       *float64                     `json:"trolleyDeliveryUnitRub,omitempty"`
	RyazanDeliveryUnitRUB        *float64                     `json:"ryazanDeliveryUnitRub,omitempty"`
	UnitCostRUB                  *float64                     `json:"unitCostRub,omitempty"`
	CurrentUnitCostRUB           *float64                     `json:"currentUnitCostRub,omitempty"`
	CurrentUnitCostKind          string                       `json:"currentUnitCostKind"`
	CurrentUnitCostEffectiveAt   *time.Time                   `json:"currentUnitCostEffectiveAt,omitempty"`
	CurrentRetailRUB             float64                      `json:"currentRetailRub"`
	ProposedRetailRUB            *int64                       `json:"proposedRetailRub,omitempty"`
	ProposedMarketplaceRUB       *int64                       `json:"proposedMarketplaceRub,omitempty"`
	ProposedMarketplaceStrikeRUB *int64                       `json:"proposedMarketplaceStrikeRub,omitempty"`
	PriceChangeNeeded            bool                         `json:"priceChangeNeeded"`
	CustomerRequest              bool                         `json:"customerRequest"`
	ComparisonMismatch           bool                         `json:"comparisonMismatch"`
	ComparisonAccepted           bool                         `json:"comparisonAccepted"`
	ComparisonNote               string                       `json:"comparisonNote"`
}

type CalculationInput struct {
	AdditionalCostsRUB  float64 `json:"additionalCostsRub"`
	ExchangeRate        float64 `json:"exchangeRate"`
	TrolleyCostCurrency float64 `json:"trolleyCostCurrency"`
	TrolleyCostRUB      float64 `json:"trolleyCostRub"`
	DeliveryToMoscowRUB float64 `json:"deliveryToMoscowRub"`
	DeliveryToRyazanRUB float64 `json:"deliveryToRyazanRub"`
}

type RequestEvent struct {
	DueDate  string    `json:"dueDate"`
	Assignee string    `json:"assignee"`
	At       time.Time `json:"at"`
	Status   string    `json:"status"`
	Quantity int       `json:"quantity"`
	Name     string    `json:"name"`
	Notes    string    `json:"notes"`
}

type Request struct {
	History           []RequestEvent      `json:"history"`
	DueDate           string              `json:"dueDate"`
	Assignee          string              `json:"assignee"`
	ID                int64               `json:"id"`
	Kind              string              `json:"kind"`
	SabyID            string              `json:"sabyId"`
	RequestedName     string              `json:"requestedName"`
	Quantity          int                 `json:"quantity"`
	Status            string              `json:"status"`
	Notes             string              `json:"notes"`
	CreatedAt         time.Time           `json:"createdAt"`
	CustomerOrderID   *int64              `json:"customerOrderId,omitempty"`
	CustomerName      string              `json:"customerName"`
	Source            string              `json:"source"`
	AllocatedQuantity int                 `json:"allocatedQuantity"`
	RemainingQuantity int                 `json:"remainingQuantity"`
	Allocations       []RequestAllocation `json:"allocations"`
}

type RequestAllocation struct {
	ProcurementOrderID int64  `json:"procurementOrderId"`
	OrderNumber        string `json:"orderNumber"`
	Quantity           int    `json:"quantity"`
	Status             string `json:"status"`
}

type RequestCreate struct {
	DueDate         string `json:"dueDate"`
	Assignee        string `json:"assignee"`
	Kind            string `json:"kind"`
	SabyID          string `json:"sabyId"`
	RequestedName   string `json:"requestedName"`
	Quantity        int    `json:"quantity"`
	Notes           string `json:"notes"`
	CustomerOrderID *int64 `json:"customerOrderId"`
	Source          string `json:"source"`
}

type RequestUpdate struct {
	DueDate       *string `json:"dueDate"`
	Assignee      *string `json:"assignee"`
	SabyID        string  `json:"sabyId"`
	RequestedName string  `json:"requestedName"`
	Quantity      int     `json:"quantity"`
	Status        string  `json:"status"`
	Notes         string  `json:"notes"`
}

type OrderStatusUpdate struct {
	ExpectedArrivalDate *string `json:"expectedArrivalDate,omitempty"`
	Status              string  `json:"status"`
	Note                string  `json:"note"`
	Force               bool    `json:"force"`
}

type DeliveryEstimate struct {
	DocumentID    int64    `json:"documentId"`
	PotDiameterCM *float64 `json:"potDiameterCm,omitempty"`
	HeightCM      *float64 `json:"heightCm,omitempty"`
}

type OrderLineUpdate struct {
	DeliveryEstimate     *DeliveryEstimate       `json:"deliveryEstimate,omitempty"`
	ConfirmSuggestedPair bool                    `json:"confirmSuggestedPair,omitempty"`
	SiteVariantID        *int64                  `json:"siteVariantId,omitempty"`
	ChannelPrices        map[string]int64        `json:"channelPrices"`
	RetailOverrideRUB    *int64                  `json:"retailOverrideRub"`
	ChannelCosts         map[string]ChannelCosts `json:"channelCosts"`
	ReceivingMode        *string                 `json:"receivingMode"`
	ReceivingAllocations *[]ReceivingAllocation  `json:"receivingAllocations"`
	ExpectedUnitPrice    *float64                `json:"expectedUnitPrice"`
	PotDiameterCM        *float64                `json:"potDiameterCm"`
	HeightCM             *float64                `json:"heightCm"`
	LoadUnit             *string                 `json:"loadUnit"`
	AcceptComparison     *bool                   `json:"acceptComparison"`
	ComparisonNote       *string                 `json:"comparisonNote"`
	InvoiceExcluded      *bool                   `json:"invoiceExcluded"`
	ExclusionReason      *string                 `json:"exclusionReason"`
	InvoiceLineID        *int64                  `json:"invoiceLineId"`
	InvoiceLineIDs       []int64                 `json:"invoiceLineIds"`
}

// AvailabilityUpdate — наличие у поставщика. Ключ — пара поставщик+товар,
// а не написание из инвойса: пометить нужно уметь и товар, которого ни в
// одном разобранном PDF ещё не было.
type AvailabilityUpdate struct {
	SupplierID int64  `json:"supplierId"`
	SabyID     string `json:"sabyId"`
	Status     string `json:"status"`
	CheckAfter string `json:"checkAfter"`
	Reason     string `json:"reason"`
	Comment    string `json:"comment"`
}

// AvailabilityItem — строка раздела «Наличие у поставщика».
type AvailabilityItem struct {
	SupplierID       int64      `json:"supplierId"`
	SupplierName     string     `json:"supplierName"`
	SabyID           string     `json:"sabyId"`
	Name             string     `json:"name"`
	SupplierArticle  string     `json:"supplierArticle"`
	Status           string     `json:"availabilityStatus"`
	CheckAfter       string     `json:"checkAfter"`
	UnavailableSince string     `json:"unavailableSince"`
	Balance          int        `json:"balance"`
	LastSeenAt       *time.Time `json:"lastSeenAt,omitempty"`
	Reason           string     `json:"reason"`
	Comment          string     `json:"comment"`
	LastAction       string     `json:"lastAction"`
	LastActionAt     *time.Time `json:"lastActionAt,omitempty"`
	Due              bool       `json:"due"`
}

// ExclusionUpdate — «не закупаем». Решение магазина, а не поставщика,
// поэтому крепится к товару целиком.
type ExclusionUpdate struct {
	SabyID   string   `json:"sabyId,omitempty"`
	SabyIDs  []string `json:"sabyIds,omitempty"`
	Excluded bool     `json:"excluded"`
	Reason   string   `json:"reason"`
}

type Recommendation struct {
	AliasID           int64      `json:"aliasId"`
	SupplierID        int64      `json:"supplierId"`
	SabyID            string     `json:"sabyId"`
	Name              string     `json:"name"`
	SupplierArticle   string     `json:"supplierArticle"`
	DutchName         string     `json:"dutchName"`
	PotDiameterCM     *float64   `json:"potDiameterCm,omitempty"`
	HeightCM          *float64   `json:"heightCm,omitempty"`
	LastUnitPrice     *float64   `json:"lastUnitPrice,omitempty"`
	Availability      string     `json:"availability"`
	Balance           int        `json:"balance"`
	BalanceKnown      bool       `json:"balanceKnown"`
	BalanceAsOf       *time.Time `json:"balanceAsOf,omitempty"`
	Incoming          int        `json:"incoming"`
	SiteSales         int        `json:"siteSales"`
	SabySales         int        `json:"sabySales"`
	WBSales           int        `json:"wbSales"`
	OzonSales         int        `json:"ozonSales"`
	TotalSales        int        `json:"totalSales"`
	GrossSales        int        `json:"grossSales"`
	Returns           int        `json:"returns"`
	CustomerRequests  int        `json:"customerRequests"`
	CustomerWaiting   int        `json:"customerWaiting"`
	CustomerDueDate   string     `json:"customerDueDate,omitempty"`
	ObservedStockDays int        `json:"observedStockDays"`
	InStockDays       int        `json:"inStockDays"`
	HiddenFromRestock bool       `json:"hiddenFromRestock"`
	ExclusionReason   string     `json:"exclusionReason,omitempty"`

	StaffRequests       int        `json:"staffRequests"`
	OpenRequests        int        `json:"openRequests"`
	AllocatedRequests   int        `json:"allocatedRequests"`
	MinimumOrderQty     int        `json:"minimumOrderQty"`
	OrderMultiple       int        `json:"orderMultiple"`
	SuggestedQty        int        `json:"suggestedQty"`
	DemandQty           int        `json:"demandQty"`
	NeedBeforeIncoming  int        `json:"needBeforeIncoming"`
	UncoveredQty        int        `json:"uncoveredQty"`
	QuantityKnown       bool       `json:"quantityKnown"`
	RoundingExplanation string     `json:"roundingExplanation"`
	DailySales          float64    `json:"dailySales"`
	DaysOfCover         *float64   `json:"daysOfCover,omitempty"`
	LastSaleAt          *time.Time `json:"lastSaleAt,omitempty"`
	LastOrderedAt       *time.Time `json:"lastOrderedAt,omitempty"`
	Status              string     `json:"status"`
	Reason              string     `json:"reason"`
}

type SalesRecord struct {
	Date             time.Time
	ExternalID       string
	SabyID           string
	Units            int
	GrossRUB         float64
	SourceEventID    string
	SourceDocumentID string
	SourceLineID     string
	CrossSourceKey   string
	EventType        string
	EventStatus      string
}

type SalesSyncStatus struct {
	Channel       string     `json:"channel"`
	Status        string     `json:"status"`
	LastAttemptAt *time.Time `json:"lastAttemptAt,omitempty"`
	LastSuccessAt *time.Time `json:"lastSuccessAt,omitempty"`
	LastError     string     `json:"lastError"`
	RowsSynced    int        `json:"rowsSynced"`
	RowsLinked    int        `json:"rowsLinked"`
	RowsUnlinked  int        `json:"rowsUnlinked"`
	PeriodFrom    string     `json:"periodFrom"`
	PeriodTo      string     `json:"periodTo"`
	LatestSale    string     `json:"latestSale"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	NextDeepAt    *time.Time `json:"nextDeepAt,omitempty"`
	Mode          string     `json:"mode,omitempty"`
	Freshness     string     `json:"freshness"`
}

type IntegrationSyncStatus struct {
	Channel             string     `json:"channel"`
	Resource            string     `json:"resource"`
	Status              string     `json:"status"`
	Priority            string     `json:"priority"`
	RequestedGeneration int64      `json:"requestedGeneration"`
	ActiveGeneration    int64      `json:"activeGeneration"`
	CompletedGeneration int64      `json:"completedGeneration"`
	LastAttemptAt       *time.Time `json:"lastAttemptAt,omitempty"`
	LastSuccessAt       *time.Time `json:"lastSuccessAt,omitempty"`
	NextAttemptAt       *time.Time `json:"nextAttemptAt,omitempty"`
	NextDeepAt          *time.Time `json:"nextDeepAt,omitempty"`
	CooldownUntil       *time.Time `json:"cooldownUntil,omitempty"`
	PeriodFrom          string     `json:"periodFrom"`
	PeriodTo            string     `json:"periodTo"`
	LatestEventAt       *time.Time `json:"latestEventAt,omitempty"`
	RowsSynced          int        `json:"rowsSynced"`
	LastError           string     `json:"lastError"`
}

type SyncClaim struct {
	Channel       string
	Resource      string
	Mode          string
	Owner         string
	Token         int64
	Generation    int64
	PeriodFrom    time.Time
	PeriodTo      time.Time
	LatestEventAt *time.Time
}

type SabyCatalogFolder struct {
	ID       string   `json:"id"`
	ParentID string   `json:"parentId"`
	Name     string   `json:"name"`
	Path     []string `json:"path"`
}

type ProductDirectoryItem struct {
	SuggestedWBRUB                *float64 `json:"suggestedWbRub,omitempty"`
	SuggestedOzonRUB              *float64 `json:"suggestedOzonRub,omitempty"`
	VariantID                     int64    `json:"variantId"`
	SabyID                        string   `json:"sabyId"`
	SabyCode                      string   `json:"sabyCode"`
	SabyArticle                   string   `json:"sabyArticle"`
	Name                          string   `json:"name"`
	SabySection                   string   `json:"sabySection"`
	FolderID                      string   `json:"folderId"`
	SectionPath                   []string `json:"sectionPath"`
	SiteStatus                    string   `json:"siteStatus"`
	Balance                       int      `json:"balance"`
	CurrentPriceRUB               float64  `json:"currentPriceRub"`
	SupplierID                    int64    `json:"supplierId"`
	SupplierName                  string   `json:"supplierName"`
	SupplierArticle               string   `json:"supplierArticle"`
	AvailabilityStatus            string   `json:"availabilityStatus"`
	CheckAfter                    string   `json:"checkAfter"`
	HollandArticle                string   `json:"hollandArticle"`
	WBNmID                        *int64   `json:"wbNmId,omitempty"`
	WBVendorCode                  string   `json:"wbVendorCode"`
	OzonOfferID                   string   `json:"ozonOfferId"`
	WBArticles                    []string `json:"wbArticles"`
	WBLegacyArticles              []string `json:"wbLegacyArticles"`
	OzonArticles                  []string `json:"ozonArticles"`
	OzonLegacyArticles            []string `json:"ozonLegacyArticles"`
	SabySales                     int      `json:"sabySales"`
	SiteSales                     int      `json:"siteSales"`
	WBSales                       int      `json:"wbSales"`
	OzonSales                     int      `json:"ozonSales"`
	MinimumOrderQty               int      `json:"minimumOrderQty"`
	OrderMultiple                 int      `json:"orderMultiple"`
	Aliases                       []string `json:"aliases"`
	AliasIDs                      []int64  `json:"aliasIds"`
	SupplierCategory              string   `json:"supplierCategory"`
	ExpectedUnitPrice             *float64 `json:"expectedUnitPrice,omitempty"`
	PotDiameterCM                 *float64 `json:"potDiameterCm,omitempty"`
	HeightCM                      *float64 `json:"heightCm,omitempty"`
	UnitsPerPackage               *int     `json:"unitsPerPackage,omitempty"`
	LatestOrderID                 int64    `json:"latestOrderId"`
	LatestOrderNumber             string   `json:"latestOrderNumber"`
	LatestUnitCostRUB             *float64 `json:"latestUnitCostRub,omitempty"`
	SuggestedMarketplaceRUB       *float64 `json:"suggestedMarketplaceRub,omitempty"`
	SuggestedMarketplaceStrikeRUB *float64 `json:"suggestedMarketplaceStrikeRub,omitempty"`
}

type ProductDirectoryUpdate struct {
	VariantID          int64  `json:"variantId"`
	SabyID             string `json:"sabyId"`
	SupplierID         int64  `json:"supplierId"`
	SupplierArticle    string `json:"supplierArticle"`
	AvailabilityStatus string `json:"availabilityStatus"`
	CheckAfter         string `json:"checkAfter"`
	HollandArticle     string `json:"hollandArticle"`
	WBNmID             *int64 `json:"wbNmId"`
	WBVendorCode       string `json:"wbVendorCode"`
	OzonOfferID        string `json:"ozonOfferId"`
	MinimumOrderQty    int    `json:"minimumOrderQty"`
	OrderMultiple      int    `json:"orderMultiple"`
}

type ActionBatch struct {
	PriceOmissions      []PriceOmission `json:"priceOmissions,omitempty"`
	MeasurementsApplied int             `json:"measurementsApplied,omitempty"`
	MeasurementsQueued  int             `json:"measurementsQueued,omitempty"`
	MeasurementsInFeed  int             `json:"measurementsInFeed,omitempty"`
	Unified             bool            `json:"unified,omitempty"`
	ID                  int64           `json:"id"`
	Kind                string          `json:"kind"`
	Status              string          `json:"status"`
	CreatedAt           time.Time       `json:"createdAt"`
	Items               []ActionItem    `json:"items"`
}

type ActionItem struct {
	ID                  int64               `json:"id"`
	LineID              int64               `json:"lineId"`
	ProductName         string              `json:"productName"`
	ProductCode         string              `json:"productCode"`
	Channel             string              `json:"channel"`
	ExternalArticle     string              `json:"externalArticle"`
	DisplayArticle      string              `json:"displayArticle"`
	OldValue            *float64            `json:"oldValue,omitempty"`
	NewValue            float64             `json:"newValue"`
	CompareAtValue      *float64            `json:"compareAtValue,omitempty"`
	Quantity            *int                `json:"quantity,omitempty"`
	Status              string              `json:"status"`
	ErrorMessage        string              `json:"errorMessage"`
	ExternalOperationID string              `json:"externalOperationId,omitempty"`
	ExternalURL         string              `json:"externalUrl,omitempty"`
	ReceiptScope        string              `json:"receiptScope,omitempty"`
	PreviewLines        []ActionPreviewLine `json:"previewLines,omitempty"`
	Payload             json.RawMessage     `json:"-"`
	Attempts            int                 `json:"attempts,omitempty"`
	LastAttemptAt       *time.Time          `json:"lastAttemptAt,omitempty"`
	NextAttemptAt       *time.Time          `json:"nextAttemptAt,omitempty"`
	LockOwner           string              `json:"-"`
	LockToken           int64               `json:"-"`
}

// ActionPreviewLine exposes every line of one aggregate Saby document.
type ActionPreviewLine struct {
	SabyID     string  `json:"sabyId"`
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Quantity   int     `json:"quantity,omitempty"`
	OldBalance int     `json:"oldBalance,omitempty"`
	NewBalance int     `json:"newBalance,omitempty"`
	OldPrice   float64 `json:"oldPrice,omitempty"`
	NewPrice   float64 `json:"newPrice,omitempty"`
}

// ChannelProduct — карточка маркетплейса, какой её отдаёт площадка.
type ChannelProduct struct {
	Package          *PricingPackage
	ExternalID       string
	Article          string
	Name             string
	Barcodes         []string
	CurrentPrice     *float64
	CurrentBasePrice *float64
}

// ChannelLinkResult — итог подтягивания справочника канала.
//
// Одних счётчиков мало: «связано 0» ничего не говорит о том, почему.
// Поэтому рядом лежит то, по чему шло сравнение — сколько ключей нашлось
// с каждой стороны и как они выглядят. Примеры берутся из артикулов и
// штрихкодов, то есть из того, что и так печатается на ценнике.
type ChannelLinkResult struct {
	Channel        string     `json:"channel"`
	Fetched        int        `json:"fetched"`
	Linked         int        `json:"linked"`
	Unmatched      int        `json:"unmatched"`
	ChannelKeys    int        `json:"channelKeys"`
	CatalogKeys    int        `json:"catalogKeys"`
	ChannelSamples []string   `json:"channelSamples"`
	CatalogSamples []string   `json:"catalogSamples"`
	Queued         bool       `json:"queued"`
	QueueStatus    string     `json:"queueStatus,omitempty"`
	NextAttemptAt  *time.Time `json:"nextAttemptAt,omitempty"`
}

type IntegrationStatus struct {
	WB   bool `json:"wb"`
	Ozon bool `json:"ozon"`
	Saby bool `json:"saby"`
}

type IntegrationHealth struct {
	Channel       string     `json:"channel"`
	Configured    bool       `json:"configured"`
	LastCheckedAt *time.Time `json:"lastCheckedAt,omitempty"`
	LastSuccessAt *time.Time `json:"lastSuccessAt,omitempty"`
	LastError     string     `json:"lastError"`
}

type AliasReview struct {
	ID                 int64      `json:"id"`
	SupplierID         int64      `json:"supplierId"`
	SupplierName       string     `json:"supplierName"`
	RawName            string     `json:"rawName"`
	SupplierArticle    string     `json:"supplierArticle"`
	PotDiameterCM      *float64   `json:"potDiameterCm,omitempty"`
	HeightCM           *float64   `json:"heightCm,omitempty"`
	SuggestedSabyID    string     `json:"suggestedSabyId"`
	SuggestedSabyName  string     `json:"suggestedSabyName"`
	MatchStatus        string     `json:"matchStatus"`
	Confidence         float64    `json:"confidence"`
	AvailabilityStatus string     `json:"availabilityStatus"`
	LastSeenAt         *time.Time `json:"lastSeenAt,omitempty"`
}

type NomenclatureCandidate struct {
	VariantID      int64   `json:"variantId"`
	SabyID         string  `json:"sabyId"`
	Code           string  `json:"code"`
	Article        string  `json:"article"`
	Name           string  `json:"name"`
	Balance        int     `json:"balance"`
	Price          float64 `json:"price"`
	SupplierLinked bool    `json:"supplierLinked"`
}

type NomenclatureBalance struct {
	SabyID   string               `json:"sabyId"`
	Balance  int                  `json:"balance"`
	SeenAt   *time.Time           `json:"seenAt,omitempty"`
	Defaults []PlanProductDefault `json:"defaults"`
}

type PlanProductDefault struct {
	PotDiameterCM   *float64 `json:"potDiameterCm"`
	HeightCM        *float64 `json:"heightCm"`
	Category        string   `json:"category"`
	Article         string   `json:"article"`
	UnitPrice       *float64 `json:"unitPrice"`
	UnitsPerPackage int      `json:"unitsPerPackage"`
}

type AliasResolution struct {
	VariantID   int64  `json:"variantId"`
	OrderLineID int64  `json:"orderLineId"`
	MatchStatus string `json:"matchStatus"`
	SabyID      string `json:"sabyId"`
}

type DocumentSummary struct {
	ID               int64      `json:"id"`
	SupplierID       int64      `json:"supplierId"`
	SupplierName     string     `json:"supplierName"`
	OrderID          int64      `json:"orderId"`
	FileName         string     `json:"fileName"`
	ParserKind       string     `json:"parserKind"`
	ParseStatus      string     `json:"parseStatus"`
	ArithmeticStatus string     `json:"arithmeticStatus"`
	DocumentNumber   string     `json:"documentNumber"`
	DocumentDate     *time.Time `json:"documentDate,omitempty"`
	Currency         string     `json:"currency"`
	Lines            int        `json:"lines"`
	Units            int        `json:"units"`
	ProductSubtotal  float64    `json:"productSubtotal"`
	PackageTotal     float64    `json:"packageTotal"`
	DocumentTotal    float64    `json:"documentTotal"`
	CalculatedTotal  float64    `json:"calculatedTotal"`
	ParseError       string     `json:"parseError"`
	RevisionNo       int        `json:"revisionNo"`
	Superseded       bool       `json:"superseded"`
	CreatedAt        time.Time  `json:"createdAt"`
}

type DocumentUpload struct {
	ExpectedArrivalDate string
	SupplierID          int64
	OrderID             int64
	FileName            string
	ContentType         string
	Content             []byte
}

type ImportResult struct {
	Document  DocumentSummary `json:"document"`
	Order     OrderSummary    `json:"order"`
	Duplicate bool            `json:"duplicate"`
}

type ParsedDocument struct {
	ParserKind      string
	DocumentNumber  string
	DocumentDate    *time.Time
	Currency        string
	ProductSubtotal float64
	PackageTotal    float64
	DocumentTotal   float64
	CalculatedTotal float64
	ArithmeticOK    bool
	ExtractedText   string
	Lines           []ParsedLine
}

type ParsedLine struct {
	SourcePage      int
	SourceLine      int
	RawName         string
	SupplierArticle string
	Quantity        int
	UnitPrice       float64
	LineTotal       float64
	LoadUnit        string
	PotDiameterCM   *float64
	HeightCM        *float64
}
