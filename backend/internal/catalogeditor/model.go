package catalogeditor

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Category struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TypeID int64  `json:"typeId,omitempty"`
}
type GalleryBaseline struct {
	ProductID    string   `json:"productId"`
	OfferID      string   `json:"offerId"`
	Photos       []string `json:"photos"`
	PhotoSources []string `json:"photoSources,omitempty"`
}

type Channel struct {
	Brand               *string          `json:"brand,omitempty"`
	TNVED               *string          `json:"tnved,omitempty"`
	ExcludeDocuments    *bool            `json:"excludeDocuments,omitempty"`
	Gallery             *[]string        `json:"gallery,omitempty"`
	GalleryBase         *GalleryBaseline `json:"galleryBase,omitempty"`
	ConfirmedNewArticle string           `json:"confirmedNewArticle,omitempty"`
	UpdateLinkedContent bool             `json:"updateLinkedContent,omitempty"`
	PublicationPaused   bool             `json:"publicationPaused,omitempty"`
	Name                *string          `json:"name,omitempty"`
	Description         *string          `json:"description,omitempty"`
	Article             *string          `json:"article,omitempty"`
	StaleLinkID         string           `json:"staleLinkId,omitempty"`
	ReplaceLink         bool             `json:"replaceLink,omitempty"`
	Enabled             bool             `json:"enabled"`
	Mode                string           `json:"mode"`
	ExistingID          string           `json:"existingId"`
	Category            Category         `json:"category"`
	Attributes          map[string]any   `json:"attributes,omitempty"`
}

type Marketplace struct {
	ContentFromMarketplace bool    `json:"contentFromMarketplace,omitempty"`
	Name                   string  `json:"name"`
	Article                string  `json:"article"`
	Description            string  `json:"description"`
	Brand                  string  `json:"brand"`
	BrandID                int64   `json:"brandId,omitempty"`
	Model                  string  `json:"model"`
	TNVED                  string  `json:"tnved"`
	TNVEDID                int64   `json:"tnvedId,omitempty"`
	Units                  int     `json:"units"`
	Ozon                   Channel `json:"ozon"`
	WB                     Channel `json:"wb"`
}

// SellerArticle keeps old drafts readable while each channel owns its identity.
func (m Marketplace) SellerArticle(channel string) string {
	c := m.WB
	if channel == "ozon" {
		c = m.Ozon
	}
	if c.Article != nil {
		return strings.TrimSpace(*c.Article)
	}
	return strings.TrimSpace(m.Article)
}
func (r Request) CatalogContent() (string, string) {
	n, d := r.Marketplace.Name, r.Marketplace.Description
	if strings.TrimSpace(n) == "" && !r.Marketplace.ContentFromMarketplace {
		n = r.Name
	}
	if strings.TrimSpace(d) == "" && !r.Marketplace.ContentFromMarketplace {
		d = r.Description
	}
	if r.Channel.Name != nil {
		n = *r.Channel.Name
	}
	if r.Channel.Description != nil {
		d = *r.Channel.Description
	}
	return strings.TrimSpace(n), strings.TrimSpace(d)
}

func (r Request) SellerArticle(channel string) string {
	if r.Channel.Article != nil {
		return strings.TrimSpace(*r.Channel.Article)
	}
	return r.Marketplace.SellerArticle(channel)
}

type Attribute struct {
	ID            int64  `json:"id"`
	CharcID       int64  `json:"charcID"`
	Name          string `json:"name"`
	Required      bool   `json:"required"`
	IsRequired    bool   `json:"is_required"`
	DictionaryID  int64  `json:"dictionary_id"`
	Type          string `json:"type"`
	CharcType     int    `json:"charcType"`
	MaxCount      int    `json:"maxCount"`
	MaxValueCount int    `json:"max_value_count"`
	ComplexID     int64  `json:"attribute_complex_id"`
}

func (a Attribute) Key() int64 {
	if a.ID != 0 {
		return a.ID
	}
	return a.CharcID
}
func (a Attribute) Mandatory() bool { return a.Required || a.IsRequired }
func (a Attribute) Numeric(channel string) bool {
	return channel == "wb" && a.CharcType == 4 || a.Type == "Integer" || a.Type == "Decimal"
}
func (a Attribute) Limit() int {
	if a.MaxValueCount > 0 {
		return a.MaxValueCount
	}
	return a.MaxCount
}
func (a Attribute) Role(channel string) string {
	n := strings.ToLower(strings.TrimSpace(a.Name))
	if channel == "ozon" && a.ID == 8229 {
		return "type"
	}
	switch {
	case strings.Contains(n, "бренд"):
		return "brand"
	case strings.Contains(n, "тн") && strings.Contains(n, "вэд"):
		return "tnved"
	case n == "название" || n == "наименование" || n == "название товара" || n == "наименование товара":
		return "name"
	case n == "аннотация" || n == "описание":
		return "description"
	case n == "артикул" || n == "артикул продавца":
		return "article"
	case n == "ндс" || n == "ставка ндс":
		return "vat"
	case channel == "ozon" && strings.Contains(n, "название модели"):
		return "model"
	case channel == "ozon" && (strings.Contains(n, "единиц в одном товаре") || strings.Contains(n, "количество в упаковке")):
		return "units"
	}
	return ""
}

type Value struct {
	Value        string `json:"value"`
	DictionaryID int64  `json:"dictionaryValueId,omitempty"`
}

func Values(raw any) []Value {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return []Value{{Value: strings.TrimSpace(s)}}
	}
	switch n := raw.(type) {
	case float64:
		return []Value{{Value: strconv.FormatFloat(n, 'f', -1, 64)}}
	case int:
		return []Value{{Value: strconv.Itoa(n)}}
	case bool:
		return []Value{{Value: strconv.FormatBool(n)}}
	}
	b, _ := json.Marshal(raw)
	var values []Value
	if json.Unmarshal(b, &values) == nil {
		clean := []Value{}
		for _, value := range values {
			value.Value = strings.TrimSpace(value.Value)
			if value.Value != "" {
				clean = append(clean, value)
			}
		}
		return clean
	}
	return nil
}
func AttributeValues(a Attribute, raw any, channel string) ([]Value, error) {
	values := Values(raw)
	if a.Mandatory() && len(values) == 0 {
		return nil, fmt.Errorf("заполните «%s»", a.Name)
	}
	if max := a.Limit(); max > 0 && len(values) > max {
		return nil, fmt.Errorf("«%s»: максимум значений — %d", a.Name, max)
	}
	if channel == "wb" && a.Role(channel) == "tnved" {
		for i := range values {
			code, err := TNVEDCode(values[i].Value)
			if err != nil {
				return nil, fmt.Errorf("«%s»: %w", a.Name, err)
			}
			// Ozon's dictionary label and dictionary ID are not WB values.
			values[i] = Value{Value: code}
		}
	}
	for _, v := range values {
		if strings.TrimSpace(v.Value) == "" {
			return nil, fmt.Errorf("«%s»: пустое значение", a.Name)
		}
		if channel == "ozon" && a.DictionaryID > 0 && v.DictionaryID <= 0 {
			return nil, fmt.Errorf("«%s»: выберите значение из справочника", a.Name)
		}
		if a.Numeric(channel) {
			n, e := strconv.ParseFloat(strings.ReplaceAll(v.Value, ",", "."), 64)
			if e != nil || math.IsInf(n, 0) || math.IsNaN(n) {
				return nil, fmt.Errorf("«%s»: нужно число", a.Name)
			}
			if a.Type == "Integer" && math.Trunc(n) != n {
				return nil, fmt.Errorf("«%s»: нужно целое число", a.Name)
			}
		}
		if a.Type == "Boolean" && v.Value != "true" && v.Value != "false" {
			return nil, fmt.Errorf("«%s»: выберите Да или Нет", a.Name)
		}
	}
	return values, nil
}

var tnvedLabel = regexp.MustCompile(`^([0-9]{10})(?:\s*[-–—:]\s*\S.*)?$`)

// Keep leading zeros and accept a dictionary label only when its complete
// ten-digit code is explicit. Never guess or silently shorten a longer code.
func TNVEDCode(label string) (string, error) {
	if strings.ContainsAny(label, "\r\n") {
		return "", fmt.Errorf("нужен код ТН ВЭД из 10 цифр")
	}
	match := tnvedLabel.FindStringSubmatch(strings.TrimSpace(label))
	if match == nil {
		return "", fmt.Errorf("нужен код ТН ВЭД из 10 цифр")
	}
	return match[1], nil
}

// Channel overrides distinguish an explicitly unbranded item (empty string)
// from an older plan that uses the shared Ozon dictionary label (nil).
func (c Channel) WBBrand(m Marketplace) string {
	brand := m.Brand
	if c.Brand != nil {
		brand = *c.Brand
	}
	brand = strings.TrimSpace(brand)
	if strings.EqualFold(brand, "Нет бренда") || strings.EqualFold(brand, "Без бренда") {
		return ""
	}
	return brand
}
func (c Channel) WBTNVED(m Marketplace) string {
	if c.TNVED != nil {
		return strings.TrimSpace(*c.TNVED)
	}
	return m.TNVED
}
func CommonValue(a Attribute, m Marketplace, channel Channel, ch string, name, description string) any {
	switch a.Role(ch) {
	case "type":
		return []Value{{Value: strconv.FormatInt(m.Ozon.Category.TypeID, 10), DictionaryID: m.Ozon.Category.TypeID}}
	case "brand":
		if ch == "wb" {
			return channel.WBBrand(m)
		}
		return []Value{{Value: m.Brand, DictionaryID: m.BrandID}}
	case "tnved":
		if ch == "wb" {
			return channel.WBTNVED(m)
		}
		return []Value{{Value: m.TNVED, DictionaryID: m.TNVEDID}}
	case "name":
		return name
	case "description":
		return description
	case "article":
		return m.SellerArticle(ch)
	case "model":
		return m.Model
	case "units":
		if m.Units > 0 {
			return strconv.Itoa(m.Units)
		}
		return nil
	case "vat":
		if ch == "wb" {
			return "Без НДС"
		}
		return nil // VAT is a top-level field, not a category characteristic.
	}
	return nil
}

type Packaging struct {
	Season string  `json:"season"`
	Length float64 `json:"lengthCm"`
	Width  float64 `json:"widthCm"`
	Height float64 `json:"heightCm"`
	Weight float64 `json:"weightGrams"`
}
type SellerPrice struct {
	WBBaseMinor        int64
	WBDiscount         *int64
	OzonOldMinor       *int64
	WBClubMinor        int64
	OzonProductID      int64
	OzonMinimumMinor   int64
	OzonMinimumEnabled *bool
	WBClubDiscount     *int64
	PromotionMinor     int64 // Seller-funded promotional price, when supplied separately.
	Unset              bool  // A matching WB card explicitly reported zero for all sizes.
	Minor              int64
	Shop               string
	Category           int64
}

// SellerProtection compares only seller-controlled fields; buyer-specific prices never enter this decision.
func (s SellerPrice) NeedsProtection(channel string, target int64) bool {
	if channel == "wb" {
		return s.WBClubDiscount != nil && *s.WBClubDiscount > 0 && s.WBClubMinor > 0 && s.WBClubMinor < target
	}
	if channel != "ozon" {
		return false
	}
	return s.PromotionMinor > 0 && s.PromotionMinor < target || s.OzonMinimumEnabled != nil && (!*s.OzonMinimumEnabled || s.OzonMinimumMinor < target)
}

type PriceRequest struct {
	SellerProtection bool   `json:"sellerProtection,omitempty"`
	Automatic        bool   `json:"automatic,omitempty"`
	WBPreviousLinkID string `json:"wbPreviousLinkId,omitempty"`
	PreviousMinor    *int64 `json:"previousMinor,omitempty"`
	AfterContent     bool   `json:"afterContent,omitempty"`
	FlowwowShop      string `json:"flowwowShop,omitempty"`
	FlowwowCategory  int64  `json:"flowwowCategory,omitempty"`
	TargetID         string `json:"targetId"`
	PriceMinor       int64  `json:"priceMinor"`
	CompareAtMinor   *int64 `json:"compareAtMinor,omitempty"`
}

type OzonAttributeGroup struct {
	Attributes []map[string]any `json:"attributes"`
}

// WBInitialPrice is the authorized price tuple for a newly recreated card.
type WBInitialPrice struct {
	BaseRubles int64 `json:"baseRubles"`
	Discount   int64 `json:"discount"`
}

func (price WBInitialPrice) SellerMinor() int64 { return price.BaseRubles * (100 - price.Discount) }

// SabyBundlePart identifies a specific existing nomenclature, independent of
// the site SKU or the human-readable Saby item number.
type SabyBundlePart struct {
	NomenclatureID int64 `json:"nomenclatureId"`
	Quantity       int   `json:"quantity"`
}
type Request struct {
	FreshFlowwowStock       int                  `json:"-"` // Loaded under the stock lock, never restored from an old job.
	SabyBundle              []SabyBundlePart     `json:"sabyBundle,omitempty"`
	ApplySiteName           bool                 `json:"applySiteName,omitempty"`
	ApplySiteDescription    bool                 `json:"applySiteDescription,omitempty"`
	PreserveChannelGallery  bool                 `json:"preserveChannelGallery,omitempty"`
	WBInitialPrice          *WBInitialPrice      `json:"wbInitialPrice,omitempty"`
	OzonUnlistedAttributes  []map[string]any     `json:"ozonUnlistedAttributes,omitempty"`
	OzonOriginalGroups      []OzonAttributeGroup `json:"ozonOriginalGroups,omitempty"`
	PackagingOnly           bool                 `json:"packagingOnly,omitempty"`
	ProcurementMeasurements bool                 `json:"procurementMeasurements,omitempty"`
	Price                   *PriceRequest        `json:"price,omitempty"`
	Saby                    Saby                 `json:"saby,omitempty"`
	SabyID                  string               `json:"sabyId,omitempty"`
	SabyUUID                string               `json:"sabyUUID,omitempty"`
	PriceMinor              int64                `json:"priceMinor,omitempty"`
	Action                  string               `json:"action,omitempty"`
	ExistingID              string               `json:"existingId,omitempty"`
	SiteAttributes          map[string]any       `json:"attributes,omitempty"`
	VariantID               int64                `json:"variantId"`
	ProductID               int64                `json:"productId"`
	Name                    string               `json:"name"`
	Description             string               `json:"description"`
	SKU                     string               `json:"sku"`
	Barcode                 string               `json:"barcode"`
	Images                  []string             `json:"images"`
	Packaging               Packaging            `json:"packaging"`
	Marketplace             Marketplace          `json:"marketplace"`
	Channel                 Channel              `json:"channel"`
	OzonPrice               string               `json:"ozonPrice"`
	WBPrice                 string               `json:"wbPrice"`
	Schema                  []Attribute          `json:"schema"`
}
type Saby struct {
	Category     Category `json:"category"`
	Folder       Category `json:"folder"`
	Mode         string   `json:"mode"`
	ExistingCode string   `json:"existingCode"`
}

// RemoteGallery is returned by a live read and never written to a receipt.
type RemoteGallery struct {
	PrimaryPhoto string
	Photos       []string
	Incomplete   bool
	Video        string
}

type RemoteIDs struct {
	OzonModerationClear bool           `json:"-"`
	WBExcludeDocuments  *bool          `json:"-"`
	Gallery             *RemoteGallery `json:"-"`
	IsCreated           *bool          `json:"isCreated,omitempty"`
	UUID                string         `json:"uuid,omitempty"`
	ImageCount          int            `json:"imageCount,omitempty"`
	RemoteStatus        string         `json:"remoteStatus,omitempty"`
	ProductID           string         `json:"productId,omitempty"`
	OfferID             string         `json:"offerId,omitempty"`
	SKU                 string         `json:"sku,omitempty"`
	Barcode             string         `json:"barcode,omitempty"`
}

const GalleryConflictStage = "gallery-conflict"

const WBVideoProtected = "Wildberries вернул только ссылку на проигрыватель видео. Измените фотографии в кабинете, чтобы сохранить видео"
const CurrentGalleryCheck = "check-current-gallery"
const WBLinkedGalleryReadback = "wb-linked-gallery-readback"

const FlowwowRestorePhotoOrder = "flowwow-restore-photo-order"
const FlowwowSendPhotoOrder = "flowwow-send-photo-order"

type FlowwowSubmittedText struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

const SabyKitRecheck = "kit-recheck"
const SabyKitPriceReadback = "kit-price-readback"

const WBTitleWrite = "wb-site-title"
const WBTitleRead = "wb-site-title-read"

type Progress struct {
	WBSiteHeight      int    `json:"wbSiteHeight,omitempty"`
	WBHeightConfirmed int    `json:"wbHeightConfirmed,omitempty"`
	WBSiteTitle       string `json:"wbSiteTitle,omitempty"`
	WBTitleConfirmed  string `json:"wbTitleConfirmed,omitempty"`

	WBPlanStamp            string          `json:"wbPlanStamp,omitempty"`
	CurrentWBPlan          *Request        `json:"-"`
	CurrentOzonPlan        *OzonComparison `json:"-"`
	CurrentSabyDescription string          `json:"-"`                      // Read-only comparison against the same linked variant.
	CheckWBPrice           *WBInitialPrice `json:"checkWBPrice,omitempty"` // Read-only expectation, never an upload command.
	CheckWBUpdate          *Request        `json:"checkWBUpdate,omitempty"`
	CurrentOzonDescription string          `json:"-"` // Read under the job lock, never sent to Ozon.
	CheckSitePhotos        []string        `json:"checkSitePhotos,omitempty"`
	RequireWBVideo         bool            `json:"requireWBVideo,omitempty"`
	WaitingStock           bool            `json:"waitingStock,omitempty"`
	// Current database value used only for a readback after the kit was saved.
	KitReadbackPrice int64 `json:"-"`

	FlowwowSubmittedText  *FlowwowSubmittedText `json:"flowwowSubmittedText,omitempty"`
	FlowwowConfirmedOrder []string              `json:"flowwowConfirmedOrder,omitempty"`
	FlowwowObservedOrder  []string              `json:"flowwowObservedOrder,omitempty"`

	WBPhotoCopies           map[string]string  `json:"wbPhotoCopies,omitempty"`
	WBSubmittedPhotos       []string           `json:"wbSubmittedPhotos,omitempty"`
	WBSubmittedDocumentFlag *bool              `json:"wbSubmittedDocumentFlag,omitempty"`
	WBSubmittedAt           *time.Time         `json:"wbSubmittedAt,omitempty"`
	GalleryBefore           *[]string          `json:"galleryBefore,omitempty"`
	PhotoOrderSnapshot      json.RawMessage    `json:"photoOrderSnapshot,omitempty"`
	PhotoOrderVATRetry      bool               `json:"photoOrderVatRetry,omitempty"`
	PhotoOrderRepairUsed    bool               `json:"photoOrderRepairUsed,omitempty"`
	LockedReads             int                `json:"lockedReads,omitempty"`
	WBPhotoMatching         bool               `json:"wbPhotoMatching,omitempty"`
	OzonOmittedPhotos       int                `json:"ozonOmittedPhotos,omitempty"`
	OzonSelectPhotos        bool               `json:"ozonSelectPhotos,omitempty"`
	PhotoCount              *int               `json:"photoCount,omitempty"`
	SitePhotos              *SitePhotoBaseline `json:"sitePhotos,omitempty"`
	PhotoWrite              []string           `json:"photoWrite,omitempty"`
	ReapplyPayload          bool               `json:"reapplyPayload,omitempty"`
	Native                  json.RawMessage    `json:"native,omitempty"`
	UpdateRequest           *Request           `json:"updateRequest,omitempty"`
	Stage                   string             `json:"stage,omitempty"`
	TaskID                  int64              `json:"taskId,omitempty"`
	IDs                     RemoteIDs          `json:"ids"`
	CreateAttempted         bool               `json:"createAttempted,omitempty"`
	Ambiguous               bool               `json:"ambiguous,omitempty"`
	Checks                  int                `json:"checks,omitempty"`
}
type Result struct {
	ReadyForNextStep     bool // A completed prerequisite permits the next stage without waiting for remote processing.
	AwaitingStock        bool // Flowwow deferred creation before any seller write.
	RetryAfter           time.Duration
	VerifiedSabyIdentity bool // Final native card and its EAN were verified independently of content.
	Progress             Progress
	Status               string
	Message              string
}
type Publisher interface {
	Advance(ctx context.Context, channel string, request Request, progress Progress) (Result, error)
}

// ChannelPublishers separates capabilities while sharing durable receipt and
// lease handling. A missing channel can never fall through to another vendor.
type ChannelPublishers map[string]Publisher

func (p ChannelPublishers) Advance(ctx context.Context, channel string, request Request, progress Progress) (Result, error) {
	provider := p[channel]
	if provider == nil {
		return Result{}, fmt.Errorf("публикация %s не подключена", channel)
	}
	return provider.Advance(ctx, channel, request, progress)
}

func SiteAttributeCode(a Attribute) string {
	n := strings.ToLower(strings.TrimSpace(a.Name))
	if strings.Contains(n, "упаков") {
		return ""
	}
	if strings.Contains(n, "диаметр") && (strings.Contains(n, "горш") || strings.Contains(n, "кашпо")) {
		return "pot_diameter_cm"
	}
	if strings.Contains(n, "высота растения") || strings.Contains(n, "высота цветка") {
		return "height_cm"
	}
	return ""
}

type StaleLink struct {
	Status     string `json:"status"`
	PreviousID string `json:"previousId"`
	Article    string `json:"article"`
}

type RemoteCard struct {
	Gallery     *[]string  `json:"gallery,omitempty"`
	StaleLink   *StaleLink `json:"-"`
	Card        Request    `json:"card"`
	ExternalIDs RemoteIDs  `json:"externalIds"`
}

func FlowwowReferenceScope(mode, shop, category string) string {
	return fmt.Sprintf("%s:%s:%s", mode, shop, category)
}
