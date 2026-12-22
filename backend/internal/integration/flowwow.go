package integration

// Flowwow's official Seller API: https://seller-docs.flowwow.com/5.-instrumenty-prodavca/5.1-dokumentaciya-i-podderzhka-po-api/otkrytoe-api-dlya-prodavcov-0.0.1
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type FlowwowClient struct {
	storefrontClient *http.Client // only transport is shared with the public-page reader
	imageClient      *http.Client // nil uses the restricted public image downloader
	token, shopID    string
	client           *http.Client
	mu               sync.Mutex
	retryAt          time.Time
}

func NewFlowwowClient(token, shopID string) *FlowwowClient {
	return &FlowwowClient{token: strings.TrimSpace(token), shopID: strings.TrimSpace(shopID), client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *FlowwowClient) Configured() bool {
	id, e := strconv.ParseUint(c.shopID, 10, 32)
	return c.token != "" && e == nil && id > 0
}
func (c *FlowwowClient) ShopID() string { return c.shopID }

var (
	errFlowwowNoResponse   = errors.New("Flowwow: не получен ответ API; проверьте результат операции")
	errFlowwowResponseRead = errors.New("Flowwow: ответ не прочитан")
)

func (c *FlowwowClient) call(ctx context.Context, method, path string, body any, out any) error {
	if !c.Configured() {
		return errors.New("Flowwow: задайте FLOWWOW_API_TOKEN и FLOWWOW_SHOP_ID на сервере")
	}
	c.mu.Lock()
	cooling := time.Until(c.retryAt)
	c.mu.Unlock()
	if cooling > 0 {
		return &FlowwowError{Status: 429, retryDelay: cooling}
	}
	raw, e := json.Marshal(body)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, method, "https://apis.flowwow.com/apiseller/"+path, bytes.NewReader(raw))
	if e != nil {
		return e
	}
	q := req.URL.Query()
	q.Set("shopId", c.shopID)
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, e := c.client.Do(req)
	if e != nil {
		return errFlowwowNoResponse
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if e != nil {
		return errFlowwowResponseRead
	}
	retryDelay := time.Duration(0)
	if resp.StatusCode == 429 || (resp.StatusCode == http.StatusLocked && (path == "products" || path == "products/create" || path == "products/update" || requestPath(path) == "categories/subCategoryProperties")) {
		delay := time.Minute
		if seconds, e := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); e == nil && seconds >= 0 && seconds <= math.MaxInt64/int64(time.Second) {
			delay = time.Duration(seconds) * time.Second
		} else if until, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil {
			delay = max(0, time.Until(until))
		}
		retryDelay = delay
		if resp.StatusCode == 429 {
			c.mu.Lock()
			until := time.Now().Add(delay)
			if until.After(c.retryAt) {
				c.retryAt = until
			}
			c.mu.Unlock()
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &FlowwowError{Status: resp.StatusCode, retryDelay: retryDelay}
		if resp.StatusCode == http.StatusLocked {
			failure.Operation = requestPath(path)
		}
		if resp.StatusCode == 400 || resp.StatusCode == 422 || resp.StatusCode == http.StatusLocked {
			var diagnostic struct {
				Message string `json:"message"`
				Fields  []struct {
					Path     string   `json:"path"`
					Messages []string `json:"messages"`
				} `json:"fields"`
			}
			if json.Unmarshal(data, &diagnostic) == nil {
				parts := []string{diagnostic.Message}
				for _, field := range diagnostic.Fields {
					parts = append(parts, field.Path+": "+strings.Join(field.Messages, ", "))
				}
				detail := []rune(strings.ReplaceAll(strings.Join(parts, "; "), c.token, "[скрыто]"))
				if len(detail) > 700 {
					detail = detail[:700]
				}
				failure.Message = strings.TrimSpace(string(detail))
			}
		}
		return failure
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("Flowwow: некорректный ответ API (%s): %s", path, strings.ReplaceAll(err.Error(), c.token, "[скрыто]"))
	}
	return nil
}

type FlowwowError struct {
	retryDelay time.Duration
	Status     int
	Message    string
	Operation  string
}

func (e *FlowwowError) Error() string {
	message := fmt.Sprintf("Flowwow: API вернул HTTP %d", e.Status)
	if e.Operation != "" {
		message += " (" + e.Operation + ")"
	}
	if e.Message != "" {
		message += " — " + e.Message
	}
	return message
}
func (e *FlowwowError) HTTPStatus() int           { return e.Status }
func (e *FlowwowError) RetryAfter() time.Duration { return e.retryDelay }

type FlowwowProduct struct {
	URL            string         `json:"url,omitempty"`
	MinOrder       int            `json:"minOrder"`
	VAT            string         `json:"vat"`
	IsPostDelivery bool           `json:"isDeliveryPost"`
	ProductID      int64          `json:"productId"`
	OfferID        string         `json:"offerId"`
	IsActive       *bool          `json:"isActive,omitempty"`
	IsArchived     bool           `json:"isArchived"`
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Price          string         `json:"price"`
	Discount       string         `json:"discount"`
	Type           int            `json:"type"`
	SubCategoryID  int64          `json:"subCategoryId"`
	Stock          int            `json:"stock"`
	Images         []string       `json:"images"`
	Properties     map[string]any `json:"properties"`
	Currency       string         `json:"currencyCode"`
}

func (c *FlowwowClient) Products(ctx context.Context, filter map[string]any) ([]FlowwowProduct, int, error) {
	var out struct {
		Items []FlowwowProduct `json:"items"`
		Total int              `json:"total"`
	}
	e := c.call(ctx, "POST", "products", filter, &out)
	return out.Items, out.Total, e
}
func (c *FlowwowClient) find(ctx context.Context, offer, product string) (*FlowwowProduct, error) {
	filter := map[string]any{"extended": true, "withArchive": true, "limit": 2}
	if product != "" {
		id, e := strconv.ParseInt(product, 10, 64)
		if e != nil || id <= 0 {
			return nil, errors.New("Flowwow: укажите числовой ID карточки")
		}
		filter["productIds"] = []int64{id}
	} else {
		filter["offerIds"] = []string{offer}
	}
	items, total, e := c.Products(ctx, filter)
	if e != nil {
		return nil, e
	}
	if items == nil || total > len(items) {
		return nil, errors.New("Flowwow вернул неполный результат поиска")
	}
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) != 1 {
		return nil, errors.New("Flowwow: найдено несколько карточек, проверьте связь")
	}
	p := items[0]
	if product != "" && fmt.Sprint(p.ProductID) != product || product == "" && p.OfferID != offer {
		return nil, errors.New("Flowwow: ответ не соответствует запрошенному товару")
	}
	return &p, nil
}
func (c *FlowwowClient) Reference(ctx context.Context, kind, category string) (json.RawMessage, error) {
	path := "categories/tree"
	if kind == "attributes" {
		id, e := strconv.ParseInt(category, 10, 64)
		if e != nil || id <= 0 {
			return nil, errors.New("Flowwow: выберите подкатегорию")
		}
		path = "categories/subCategoryProperties?subCategoryId=" + url.QueryEscape(category) + "&productType=1"
	} else if kind != "categories" {
		return nil, errors.New("Flowwow: неизвестный справочник")
	}
	var raw json.RawMessage
	e := c.call(ctx, "POST", path, map[string]any{}, &raw)
	return raw, e
}

type flowwowBatch struct {
	Data []struct {
		ProductID int64  `json:"productId"`
		OfferID   string `json:"offerId"`
	} `json:"data"`
	Errors []struct {
		Message json.RawMessage `json:"message"`
	} `json:"errors"`
}

func (c *FlowwowClient) batch(ctx context.Context, method, path, key string, item map[string]any) (flowwowBatch, error) {
	var b flowwowBatch
	e := c.call(ctx, method, path, map[string]any{key: []any{item}}, &b)
	if e != nil {
		return b, e
	}
	if len(b.Errors) > 0 {
		message := string(b.Errors[0].Message)
		var plain string
		if json.Unmarshal(b.Errors[0].Message, &plain) == nil {
			message = plain
		}
		detail := []rune(strings.ReplaceAll(message, c.token, "[скрыто]"))
		if len(detail) > 700 {
			detail = detail[:700]
		}
		return b, &FlowwowValidationError{Message: "Flowwow: товар не принят — " + string(detail)}
	}
	if len(b.Data) != 1 || b.Data[0].OfferID != item["offerId"] || b.Data[0].ProductID <= 0 {
		return b, errors.New("Flowwow: API не подтвердил обработку товара")
	}
	return b, nil
}

// Advance uses the existing durable publication lease. The create boundary is
// persisted by the worker BEFORE POST; an unknown response is only reconciled.
// A products or category read lock happens before any write at this step. Preserve the stage:
// update still requires its guarded preparation, verify can only read.
func flowwowReadFailure(p ce.Progress, err error) (ce.Result, error) {
	var locked *FlowwowError
	if !errors.As(err, &locked) || locked.Status != http.StatusLocked || (locked.Operation != "products" && locked.Operation != "categories/subCategoryProperties") {
		return ce.Result{Progress: p}, err
	}
	p.LockedReads++
	status := "queued"
	if p.LockedReads >= 3 {
		status = "failed"
	}
	return ce.Result{Progress: p, Status: status, Message: err.Error(), RetryAfter: max(time.Duration(p.LockedReads)*time.Minute, locked.retryDelay)}, nil
}

func (c *FlowwowClient) Advance(ctx context.Context, channel string, r ce.Request, p ce.Progress) (ce.Result, error) {
	return c.advance(ctx, channel, r, p, nil)
}

// ResolveOrWaitForStock looks up a replacement article once. Existing cards
// proceed to update at zero stock; only a new card waits for the warehouse.
func (c *FlowwowClient) ResolveOrWaitForStock(ctx context.Context, r ce.Request, p ce.Progress, wait ce.Result) (ce.Result, error) {
	return c.advance(ctx, "flowwow", r, p, &wait)
}

func (c *FlowwowClient) advance(ctx context.Context, channel string, r ce.Request, p ce.Progress, wait *ce.Result) (ce.Result, error) {
	result := func(stage, status, message string) ce.Result {
		p.Stage = stage
		return ce.Result{Progress: p, Status: status, Message: message}
	}
	if channel != "flowwow" {
		return ce.Result{}, errors.New("Flowwow: неверный канал")
	}
	if !c.Configured() {
		return result(p.Stage, "failed", "Flowwow API не подключён"), nil
	}
	if !r.PackagingOnly && !r.ProcurementMeasurements {
		if r.Channel.Name != nil {
			r.Name = *r.Channel.Name
		}
		if r.Channel.Description != nil {
			r.Description = *r.Channel.Description
		}
	}
	// Verify the actual text submitted with an update, including empty descriptions.
	if p.FlowwowSubmittedText != nil {
		r.Name, r.Description = p.FlowwowSubmittedText.Name, p.FlowwowSubmittedText.Description
	}
	offer := strings.TrimSpace(r.SKU)
	if r.PackagingOnly {
		offer = r.ExistingID
	}
	if r.Channel.Article != nil {
		offer = strings.TrimSpace(*r.Channel.Article)
	}
	if p.IDs.OfferID != "" {
		offer = p.IDs.OfferID
	}
	if (r.ProcurementMeasurements || r.PackagingOnly) && (r.Action != "update" || r.ExistingID == "" || r.ExistingID != offer) {
		return result(p.Stage, "needs_attention", "Для изменения размеров нужна прежняя подтверждённая связь с карточкой Flowwow"), nil
	}
	if offer == "" || len(offer) > 50 {
		return ce.Result{}, errors.New("Flowwow: артикул должен содержать от 1 до 50 символов")
	}
	if p.Stage == ce.CurrentGalleryCheck {
		return c.checkCurrentFlowwow(ctx, r, p)
	}
	if r.Channel.Gallery != nil && !r.PreserveChannelGallery && (len(r.Images) == 0 || len(r.Images) > ce.FlowwowGalleryLimit) {
		return ce.Result{}, fmt.Errorf("Для Flowwow выберите от 1 до %d фотографий", ce.FlowwowGalleryLimit)
	}
	if p.Stage == ce.FlowwowRestorePhotoOrder || p.Stage == ce.FlowwowSendPhotoOrder {
		return c.restorePhotoOrder(ctx, r, p)
	}
	switch p.Stage {
	case "packaging-obsolete":
		return result("done", "synced", "Упаковка или связь карточки изменилась. Старая отправка пропущена."), nil
	case "flowwow-compare":
		// Read-only recovery. A seller can return gallery frames in an arbitrary
		// order. Never use that order as a replacement gallery.
		if r.Action != "update" || r.ExistingID != offer || !ce.FlowwowKeepsExistingGallery(r, p.SitePhotos) || p.Ambiguous || r.PackagingOnly || r.ProcurementMeasurements {
			return result(ce.GalleryConflictStage, "needs_attention", ce.FlowwowUnknownCover), nil
		}
		card, err := c.find(ctx, offer, "")
		if err != nil {
			return flowwowReadFailure(p, err)
		}
		if card == nil || card.IsArchived || card.OfferID != offer || fmt.Sprint(card.ProductID) != p.IDs.ProductID || len(card.Images) == 0 {
			return result(ce.GalleryConflictStage, "needs_attention", ce.FlowwowUnknownCover), nil
		}
		if r.Channel.Name == nil && !r.ApplySiteName {
			r.Name = card.Name
		}
		if r.Channel.Description == nil && !r.ApplySiteDescription {
			r.Description = card.Description
		}
		r.Images = card.Images
		item, err := c.buildFlowwowPayload(ctx, r, offer, card, nil, true)
		if err != nil {
			if locked, other := flowwowReadFailure(p, err); other == nil {
				return locked, nil
			}
		} else if flowwowFieldsAlreadyMatch(item, r, card) {
			p.LockedReads = 0
			return result("done", "synced", "Поля Flowwow проверены. Изменения фотографий не запрашивались."), nil
		}
		return result(ce.GalleryConflictStage, "needs_attention", ce.FlowwowUnknownCover), nil
	case ce.GalleryConflictStage:
		return result(p.Stage, "needs_attention", "Откройте актуальную галерею Flowwow и сохраните новый выбор."), nil
	case "gallery-update-unknown":
		return result(p.Stage, "needs_attention", "Flowwow не подтвердил сохранение. Проверьте карточку и галерею в кабинете"), nil
	case "":
		productID := ""
		if r.Action == "link" {
			productID = r.Channel.ExistingID
		}
		remote, e := c.find(ctx, offer, productID)
		if e != nil {
			return flowwowReadFailure(p, e)
		}
		p.LockedReads = 0
		if remote != nil {
			if remote.IsArchived {
				return result("", "failed", "Карточка Flowwow в архиве. Создание дубликата остановлено."), nil
			}
			if r.Action == "create" && r.Channel.Article != nil {
				return result("", "failed", "Этот артикул Flowwow уже занят. Для новой карточки сгенерируйте другой артикул."), nil
			}
			if remote.Type != 1 {
				return result("", "failed", "Через API можно связать только обычный товар Flowwow"), nil
			}
			if remote.OfferID == "" { // mapping is a separate durable, repeatable step.
				p.IDs = ce.RemoteIDs{ProductID: fmt.Sprint(remote.ProductID), OfferID: offer}
				return result("mapping", "queued", "Назначаем артикул существующей карточке"), nil
			}
			if r.Action == "link" && remote.OfferID != offer {
				return result("", "failed", "У карточки Flowwow другой артикул. Укажите его, чтобы сохранить существующую связь"), nil
			}
			p.IDs = ce.RemoteIDs{ProductID: fmt.Sprint(remote.ProductID), OfferID: remote.OfferID}
			return result("update", "queued", "Карточка найдена, готовим обновление с сайта"), nil
		}
		if r.Action == "update" || r.Action == "link" {
			return result("", "failed", "Связанная карточка Flowwow не найдена. Новая автоматически не создавалась"), nil
		}
		if wait != nil {
			return *wait, nil
		}
		item, e := c.productPayload(ctx, r, offer, nil)
		if e != nil {
			return ce.Result{}, e
		}
		p.Native, _ = json.Marshal(item)
		return result("create", "queued", "Готовим создание карточки Flowwow"), nil
	case "mapping-verify":
		remote, err := c.find(ctx, offer, p.IDs.ProductID)
		if err != nil {
			return ce.Result{Progress: p}, err
		}
		if remote == nil || remote.OfferID != offer {
			return result("mapping-verify", "needs_attention", "Flowwow не подтвердил привязку артикула после отправки."), nil
		}
		return result("update", "queued", "Flowwow подтвердил артикул. Подготовлено первое обновление карточки."), nil
	case "mapping":
		_, e := c.batch(ctx, "POST", "products/offersMappings", "offers", map[string]any{"offerId": offer, "productId": mustFlowwowID(p.IDs.ProductID)})
		if e != nil {
			var rejection *FlowwowValidationError
			var httpErr *FlowwowError
			if !errors.As(e, &rejection) && (!errors.As(e, &httpErr) || httpErr.Status >= 500) {
				return result("mapping-verify", "queued", "Ответ на привязку артикула потерян. Проверяем карточку."), nil
			}
			return ce.Result{Progress: p}, e
		}
		return result("update", "queued", "Артикул назначен, готовим обновление"), nil
	case "reconcile":
		remote, e := c.find(ctx, offer, "")
		if e != nil {
			return flowwowReadFailure(p, e)
		}
		p.LockedReads = 0
		if remote == nil {
			return result("reconcile", "needs_attention", fmt.Sprintf("Flowwow пока не подтвердил создание. Проверьте в кабинете карточку с артикулом %s. Повторная отправка остановлена.", offer)), nil
		}
		p.IDs = ce.RemoteIDs{ProductID: fmt.Sprint(remote.ProductID), OfferID: remote.OfferID}
		return result("verify", "queued", "Созданная карточка найдена. Проверяем её поля и фотографии"), nil
	case "create", "update", ce.FlowwowRetrySavedGallery, ce.FlowwowRetryObservedGallery:
		p.WaitingStock = false
		retryGallery := p.Stage == ce.FlowwowRetrySavedGallery
		observedGallery := p.Stage == ce.FlowwowRetryObservedGallery
		savedOrderConfirmed := false
		if retryGallery {
			if !ce.FrozenFlowwowGallery(r, p.IDs) || p.Ambiguous || r.ProcurementMeasurements || r.PackagingOnly || r.Price != nil {
				return result(ce.GalleryConflictStage, "needs_attention", "Изменилась сохранённая галерея Flowwow. Перечитайте карточку и проверьте выбор фотографий."), nil
			}
		}
		var remote *FlowwowProduct
		if p.Stage == "update" || retryGallery || observedGallery {
			var e error
			remote, e = c.find(ctx, offer, "")
			if e != nil {
				return flowwowReadFailure(p, e)
			}
			if remote == nil || remote.IsArchived || fmt.Sprint(remote.ProductID) != p.IDs.ProductID || remote.OfferID != offer {
				return result("update", "needs_attention", "Связь карточки Flowwow изменилась; проверьте её перед обновлением"), nil
			}
		}
		var item map[string]any
		var e error
		if p.Stage == "create" {
			if json.Unmarshal(p.Native, &item) != nil || item["offerId"] != offer {
				return result("create", "needs_attention", "Не сохранён запрос создания Flowwow; повторная отправка остановлена"), nil
			}
			if stock, ok := r.Channel.Attributes["stock"]; ok && item["stock"] != nil {
				item["stock"] = stock
			}
		} else if r.PackagingOnly {
			if !remote.IsPostDelivery {
				return result("done", "synced", "Почтовая доставка Flowwow отключена. Передача габаритов не требуется."), nil
			}
			if len(remote.Images) > ce.FlowwowGalleryLimit || len(remote.Images) == 0 {
				return result("update", "failed", errFlowwowPostalPackaging.Error()), nil
			}
			gallery, known := c.editorGallery(ctx, remote)
			if !known || gallery == nil {
				return result("update", "needs_attention", "Не удалось подтвердить обложку Flowwow для обновления почтовой упаковки. Фото не изменялись."), nil
			}
			r.Name, r.Description, r.Images = remote.Name, remote.Description, *gallery
			fields := map[string]string{}
			item, e = c.productPayloadWithMeasurements(ctx, r, offer, remote, fields)
			if errors.Is(e, errFlowwowPostalPackaging) {
				return result("update", "failed", e.Error()), nil
			}
			if e != nil {
				return ce.Result{Progress: p}, e
			}
			verified := map[string]any{}
			for field := range fields {
				verified[field] = item[field]
			}
			p.Native, _ = json.Marshal(verified)
		} else if r.ProcurementMeasurements {
			item, p.Native, e = c.flowwowMeasurementUpdate(ctx, r, offer, remote)
			if errors.Is(e, errFlowwowPlantMeasurementsUnavailable) {
				return result("update", "needs_attention", "В подкатегории Flowwow нет доступных полей для подтверждённых размеров растения."), nil
			}
			if e != nil {
				return ce.Result{Progress: p}, e
			}
		} else {
			if remote != nil {
				if r.Channel.Name == nil && !r.ApplySiteName {
					r.Name = remote.Name
				}
				if r.Channel.Description == nil && !r.ApplySiteDescription {
					r.Description = remote.Description
				}
				p.FlowwowSubmittedText = &ce.FlowwowSubmittedText{Name: r.Name, Description: r.Description}
				var gallery *[]string
				var coverKnown bool
				if observedGallery {
					order, match := ce.FlowwowOrderObservedPhotos(p.FlowwowObservedOrder, remote.Images)
					if !match {
						p.FlowwowObservedOrder, p.PhotoWrite, p.PhotoCount = nil, nil, nil
						return result(ce.GalleryConflictStage, "needs_attention", ce.FlowwowObservedGalleryMismatch), nil
					}
					r.PreserveChannelGallery = true
					r.Channel.Attributes = maps.Clone(r.Channel.Attributes)
					// The separate stock exchange owns current quantities.
					delete(r.Channel.Attributes, "stock")
					if remote.Stock <= 0 && r.FreshFlowwowStock > 0 {
						if r.Channel.Attributes == nil {
							r.Channel.Attributes = map[string]any{}
						}
						r.Channel.Attributes["stock"] = r.FreshFlowwowStock
					}
					gallery, coverKnown = &order, true
				} else {
					gallery, coverKnown = c.editorGallery(ctx, remote)
					if !coverKnown && r.Action == "update" && r.ExistingID == offer && r.Channel.Gallery == nil && p.SitePhotos != nil &&
						p.SitePhotos.FlowwowProductID == p.IDs.ProductID && slices.Equal(p.SitePhotos.Before, r.Images) {
						if order, ok := ce.FlowwowOrderObservedPhotos(p.SitePhotos.FlowwowSellerOrder, remote.Images); ok {
							gallery, coverKnown = &order, true
						}
					}
				}
				if r.Channel.Gallery == nil || r.PreserveChannelGallery {
					if !retryGallery && r.Action == "update" && r.Price == nil &&
						ce.FlowwowKeepsExistingGallery(r, p.SitePhotos) && gallery != nil &&
						len(*gallery) > 0 && (!coverKnown || len(*gallery) > ce.FlowwowGalleryLimit) {
						// No photo change was requested. The seller's unordered list is
						// sufficient for comparing the other fields, never for a write.
						readback := r
						readback.Images = *gallery
						fields, err := c.buildFlowwowPayload(ctx, readback, offer, remote, nil, true)
						if err == nil && flowwowFieldsAlreadyMatch(fields, readback, remote) {
							return result("done", "synced", "Поля уже совпадают с карточкой Flowwow. Галерея не изменялась."), nil
						}
					}
					if (retryGallery || !coverKnown) && gallery != nil {
						ordered := c.savedFlowwowPhotoOrder(ctx, r, remote)
						if ordered == nil && retryGallery && slices.Equal(*gallery, r.Channel.GalleryBase.Photos) {
							// The explicitly requested retry can apply the saved selection
							// when the marketplace still matches the editor's exact baseline.
							ordered = *r.Channel.Gallery
						}
						if ordered == nil {
							if retryGallery {
								return result(ce.GalleryConflictStage, "needs_attention", "Изменилась галерея Flowwow. Перечитайте карточку и проверьте выбор фотографий."), nil
							}
							return result(ce.GalleryConflictStage, "needs_attention", ce.FlowwowUnknownCover), nil
						}
						savedOrderConfirmed = coverKnown && slices.Equal(*gallery, ordered)
						gallery = &ordered
					}
					if gallery == nil || len(*gallery) == 0 || len(*gallery) > ce.FlowwowGalleryLimit {
						return result(ce.GalleryConflictStage, "needs_attention", "Не получилось сохранить полный список фотографий Flowwow. Проверьте карточку."), nil
					}
					if retryGallery {
						r.Images = *gallery
					} else {
						merged, mergeErr := c.defaultUpdateGallery(ctx, r, p.SitePhotos, *gallery)
						if mergeErr != nil {
							return ce.Result{Progress: p}, mergeErr
						}
						r.Images = merged
					}
				} else {
					matcher := newCatalogPhotoMatcher(c.imageClient)
					matcher.flowwow = true
					ids := p.IDs
					if gallery != nil {
						ids.Gallery = &ce.RemoteGallery{Photos: *gallery}
					}
					conflict, err := galleryReplacementConflict(ctx, matcher, r, p, ids)
					if err != nil {
						return ce.Result{Progress: p}, err
					}
					if conflict != "" {
						base := r.Channel.GalleryBase
						if !coverKnown || gallery == nil || base == nil || base.ProductID != ids.ProductID || base.OfferID != ids.OfferID {
							return result(ce.GalleryConflictStage, "needs_attention", conflict), nil
						}
						if _, ok := ce.FlowwowOrderObservedPhotos(base.Photos, *gallery); !ok {
							return result(ce.GalleryConflictStage, "needs_attention", conflict), nil
						}
						filled, fillErr := matcher.appendFlowwowPhotos(ctx, *gallery, r.Images)
						if fillErr != nil {
							return ce.Result{Progress: p}, fillErr
						}
						r.Images = filled
					}
				}
			}
			r.Images = flowwowImages(r.Images)
			item, e = c.productPayload(ctx, r, offer, remote)
			if remote != nil && !p.Ambiguous && errors.Is(e, errFlowwowMissingStock) {
				p.WaitingStock = true
				return ce.Result{Progress: p, Status: "queued", Message: e.Error(), RetryAfter: 5 * time.Minute}, nil
			}
			if e != nil {
				p.FlowwowSubmittedText = nil
				return flowwowReadFailure(p, e)
			}
			if (observedGallery || retryGallery && savedOrderConfirmed) && flowwowFieldsAlreadyMatch(item, r, remote) {
				return result("done", "synced", "Сохранённые данные, фотографии и обложка уже совпадают с карточкой Flowwow."), nil
			}
			count := len(r.Images)
			p.PhotoCount = &count
			p.PhotoWrite = r.Images
		}
		if retryGallery || observedGallery {
			p.Stage = "update"
		}
		path := "products/" + p.Stage
		b, e := c.batch(ctx, "POST", path, "products", item)
		if e != nil {
			var rejected *FlowwowValidationError
			var httpErr *FlowwowError
			if p.Stage == "update" && errors.As(e, &httpErr) && httpErr.Status == http.StatusLocked {
				p.Ambiguous = true
				p.Checks, p.LockedReads = 0, 0
				pending := result("verify", "queued", "Flowwow временно заблокировал обновление. Проверим результат без повторной отправки.")
				pending.RetryAfter = max(time.Minute, httpErr.retryDelay)
				return pending, nil
			}
			if p.Stage == "create" && errors.As(e, &httpErr) && httpErr.Status == http.StatusLocked {
				p.CreateAttempted, p.Ambiguous = true, true
				p.IDs.OfferID = offer
				pending := result("reconcile", "queued", fmt.Sprintf("Flowwow вернул 423 при создании. Проверим, появилась ли карточка с артикулом %s.", offer))
				pending.RetryAfter = httpErr.retryDelay
				return pending, nil
			}
			if p.Stage == "create" && errors.As(e, &httpErr) && httpErr.Status == 429 {
				p.CreateAttempted = false
				return result("create", "failed", e.Error()), nil
			}
			if p.Stage == "update" && !errors.As(e, &rejected) && (!errors.As(e, &httpErr) || httpErr.Status >= 500) {
				p.Ambiguous = true
				return result("verify", "queued", "Ответ Flowwow на обновление потерян. Проверяем поля и фотографии"), nil
			}
			if p.Stage == "create" && (errors.As(e, &rejected) || errors.As(e, &httpErr) && (httpErr.Status == 400 || httpErr.Status == 401 || httpErr.Status == 403 || httpErr.Status == 422)) {
				p.CreateAttempted = false
				p.Native = nil
				return result("", "failed", e.Error()), nil
			}
			return ce.Result{Progress: p}, e
		}
		p.IDs = ce.RemoteIDs{ProductID: fmt.Sprint(b.Data[0].ProductID), OfferID: offer}
		p.Checks = 0
		p.LockedReads = 0
		return result("verify", "queued", "Flowwow принял данные; проверяем карточку"), nil
	case "verify":
		var remote *FlowwowProduct
		var fields map[string]any
		var e error
		if p.PhotoOrderRepairUsed {
			remote, fields, e = c.readGalleryRepairCard(ctx, p.IDs)
		} else {
			remote, e = c.find(ctx, offer, "")
		}
		if e != nil {
			return flowwowReadFailure(p, e)
		}
		p.Checks++
		if r.PackagingOnly {
			ok, err := c.flowwowPackagingReadback(ctx, r, p, remote)
			if err != nil {
				return ce.Result{Progress: p}, err
			}
			if ok {
				p.Ambiguous = false
				return result("done", "synced", "Flowwow подтвердил габариты почтовой упаковки"), nil
			}
			if p.Checks >= 10 {
				return result("verify", "needs_attention", "Flowwow не подтвердил габариты почтовой упаковки"), nil
			}
			return result("verify", "queued", "Ожидаем подтверждения габаритов упаковки Flowwow"), nil
		}
		if r.ProcurementMeasurements {
			return flowwowMeasurementReadback(r, p, remote), nil
		}
		verifyInitialPrice := (r.Action == "create" || r.Action == "resolve") && p.PhotoCount == nil && !p.PhotoOrderRepairUsed
		var issue string
		confirmation := "Название, описание и фотографии подтверждены в Flowwow"
		switch {
		case remote == nil:
			issue = "Flowwow пока не возвращает карточку по артикулу"
		case fmt.Sprint(remote.ProductID) != p.IDs.ProductID:
			issue = "Flowwow вернул другую карточку по артикулу"
		case remote.Name != r.Name:
			issue = "В карточке Flowwow пока отличается название"
		case remote.Description != r.Description:
			issue = "В карточке Flowwow пока отличается описание"
		case verifyInitialPrice && (!flowwowPriceEqual(remote.Price, r.PriceMinor) || !flowwowPriceEqual(remote.Discount, 0)):
			issue = "Flowwow пока не подтвердил начальную цену и скидку"
		default:
			if p.PhotoOrderRepairUsed {
				if problem := flowwowPhotoOrderBusinessIssue(p, fields); problem != "" {
					return result("verify", "needs_attention", problem), nil
				}
			}
			expected := flowwowImages(r.Images)
			if p.PhotoCount != nil && *p.PhotoCount == len(p.PhotoWrite) && len(p.PhotoWrite) > 0 {
				expected = p.PhotoWrite
			}
			gallery := c.verifyFlowwowGallery(ctx, expected, remote)
			issue = gallery.issue
			p.FlowwowConfirmedOrder = gallery.confirmedOrder
			if gallery.confirmation != "" {
				confirmation = gallery.confirmation
			}
		}
		if issue != "" {
			if p.Checks >= 100 {
				return result("verify", "needs_attention", strings.TrimSuffix(issue, ".")+". Проверьте карточку в кабинете Flowwow."), nil
			}
			return result("verify", "queued", strings.TrimSuffix(issue, ".")+". Проверим снова."), nil
		}
		return result("done", "synced", confirmation), nil
	case "done":
		return result("done", "synced", "Данные Flowwow обновлены"), nil
	}
	return result(p.Stage, "needs_attention", "Неизвестный этап обмена Flowwow"), nil
}
func mustFlowwowID(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
func flowwowPriceEqual(s string, minor int64) bool {
	v, e := strconv.ParseFloat(s, 64)
	return e == nil && v == float64(minor)/100
}
func (c *FlowwowClient) productPayload(ctx context.Context, r ce.Request, offer string, remote *FlowwowProduct) (map[string]any, error) {
	return c.productPayloadWithMeasurements(ctx, r, offer, remote, nil)
}

func (c *FlowwowClient) productPayloadWithMeasurements(ctx context.Context, r ce.Request, offer string, remote *FlowwowProduct, measurements map[string]string) (map[string]any, error) {
	return c.buildFlowwowPayload(ctx, r, offer, remote, measurements, false)
}

func (c *FlowwowClient) buildFlowwowPayload(ctx context.Context, r ce.Request, offer string, remote *FlowwowProduct, measurements map[string]string, readOnly bool) (map[string]any, error) {
	r.Images = flowwowImages(r.Images)
	category := r.Channel.Category.ID
	if remote != nil {
		if remote.Type != 1 {
			return nil, errors.New("Flowwow: готовые и дополнительные товары не поддерживаются этим каналом")
		}
		category = fmt.Sprint(remote.SubCategoryID)
		if r.Channel.Category.ID != "" && r.Channel.Category.ID != category {
			return nil, errors.New("Flowwow: API не позволяет менять подкатегорию существующей карточки")
		}
	}
	fields, e := c.readFlowwowFields(ctx, category)
	if e != nil {
		return nil, e
	}
	item := map[string]any{}
	allowed := map[string]bool{}
	// The form hydrates old plans with full marketplace snapshots. Optional
	// properties hidden in the editor belong to the latest remote card, since
	// this is a full replacement request.
	editable := map[string]bool{"stock": true, "productionTime": true, "height": true, "width": true}
	for _, f := range fields {
		if f.Required {
			editable[f.Field] = true
			for _, alternative := range f.DependsOn {
				editable[alternative] = true
			}
		}
	}
	// Only fields allowed by the current category are retained from the remote card.
	for _, f := range fields {
		allowed[f.Field] = true
		if remote != nil && remote.Properties[f.Field] != nil {
			value := remote.Properties[f.Field]
			// Seller API reads may encode a declared bool as JSON 0/1.
			// Normalize only that exact wire form; other invalid values still fail.
			if n, ok := value.(float64); f.Type == "bool" && ok && (n == 0 || n == 1) {
				value = n == 1
			}
			item[f.Field] = value
		}
		if v, ok := r.Channel.Attributes[f.Field]; ok && (remote == nil || editable[f.Field] || r.ProcurementMeasurements || r.PackagingOnly) {
			if n, ok := v.(float64); f.Type == "bool" && ok && (n == 0 || n == 1) {
				v = n == 1
			}
			if v == nil {
				delete(item, f.Field)
			} else {
				item[f.Field] = v
			}
		}
		if r.ProcurementMeasurements && measurements != nil {
			if code, value := flowwowPlantMeasurement(f, r.SiteAttributes); code != "" {
				item[f.Field] = value
				measurements[f.Field] = code
			}
		}
	}
	if !r.PackagingOnly && !r.ProcurementMeasurements {
		applyFlowwowEditorDimensions(fields, r, item)
	}
	if remote != nil && remote.Stock > 0 && item["stock"] == nil {
		item["stock"] = remote.Stock
	}
	if remote != nil {
		if remote.MinOrder > 0 {
			item["minOrderCount"] = remote.MinOrder
		}
		if remote.VAT != "" && allowed["vat"] {
			item["vat"] = remote.VAT
		}
		if allowed["isPostDelivery"] {
			item["isPostDelivery"] = remote.IsPostDelivery
		} else if remote.IsPostDelivery {
			return nil, errors.New("Flowwow: API категории не позволяет сохранить почтовую доставку; проверьте карточку")
		}
	}
	if r.PackagingOnly || (!r.ProcurementMeasurements && item["isPostDelivery"] == true) {
		packagingFields := applyFlowwowPostalMeasurements(fields, r.Packaging, item)
		if len(packagingFields) != 0 {
			for field := range packagingFields {
				if measurements != nil {
					measurements[field] = "packaging"
				}
			}
		} else if r.PackagingOnly {
			return nil, errFlowwowPostalPackaging
		}
	}
	item["offerId"], item["productType"], item["subCategoryId"] = offer, 1, mustFlowwowID(category)
	item["name"], item["description"], item["price"], item["discount"], item["images"] = r.Name, r.Description, fmt.Sprintf("%d.%02d", r.PriceMinor/100, r.PriceMinor%100), "0", r.Images
	if remote != nil {
		item["price"], item["discount"] = remote.Price, remote.Discount
	}
	normalizeFlowwowDocuments(item)
	// A GET compares the saved intent with the returned card. Missing
	// required fields on both sides only block a future replacement.
	if readOnly && remote != nil {
		for _, f := range fields {
			if f.Type == "bool" {
				if n, ok := remote.Properties[f.Field].(float64); ok && (n == 0 || n == 1) {
					if b, ok := item[f.Field].(bool); ok && b == (n == 1) {
						item[f.Field] = n
					}
				}
			}
		}
		for field, value := range r.Channel.Attributes {
			if field == "complianceDocumentType" && flowwowDocumentMirror(item["complianceDocuments"], value) {
				continue
			}
			if !allowed[field] && field != "stock" && field != "images" {
				item[field] = value
			}
		}
		return item, nil
	}
	if remote != nil {
		for field, previous := range remote.Properties {
			if _, sent := item[field]; sent || !flowwowPresent(previous) || allowed[field] {
				continue
			}
			if field == "complianceDocumentType" && flowwowDocumentMirror(item["complianceDocuments"], previous) {
				continue
			}
			// These are returned product metadata, not writable properties.
			switch field {
			case "productId", "isArchived", "isActive", "currencyCode", "categoryId", "isDeliveryPost", "type", "minOrder", "canAdditional", "flowerSize":
				continue
			}
			return nil, fmt.Errorf("Flowwow: в карточке есть характеристика %q, которой нет в текущей схеме подкатегории. Обновление остановлено для сохранения её значения", field)
		}
	}
	if r.ProcurementMeasurements && len(measurements) == 0 {
		return nil, errFlowwowPlantMeasurementsUnavailable
	}
	switch {
	case strings.TrimSpace(r.Name) == "" || len([]rune(r.Name)) > 255:
		return nil, errors.New("Flowwow: введите название до 255 символов")
	case len([]rune(r.Description)) > 5000:
		return nil, errors.New("Flowwow: сократите описание до 5000 символов")
	case remote == nil && r.PriceMinor <= 0:
		return nil, errors.New("Flowwow: проверьте цену сайта и тариф для выбранной подкатегории")
	case len(r.Images) == 0:
		return nil, errors.New("Flowwow: добавьте фотографию")
	}
	for _, image := range r.Images {
		if !publicFlowwowImage(image) {
			return nil, errors.New("Flowwow: фотографии должны иметь публичные HTTPS-ссылки")
		}
	}
	if e = ValidateFlowwowFields(fields, item); e != nil {
		return nil, e
	}
	return item, nil
}

func (c *FlowwowClient) readFlowwowFields(ctx context.Context, category string) ([]FlowwowField, error) {
	raw, err := c.Reference(ctx, "attributes", category)
	if err != nil {
		return nil, err
	}
	return ParseFlowwowFields(raw)
}

func applyFlowwowEditorDimensions(fields []FlowwowField, r ce.Request, item map[string]any) {
	for _, f := range fields {
		if flowwowPresent(r.Channel.Attributes[f.Field]) {
			continue
		}
		alternative := false
		for _, dep := range f.DependsOn {
			if flowwowPresent(item[dep]) {
				alternative = true
				break
			}
		}
		if !alternative {
			if _, value := flowwowEditorDimension(f, r.SiteAttributes); value != nil {
				item[f.Field] = value
			}
		}
	}
}

// Validate the inputs a manager supplies. Stock is filled at dispatch, even if
// a card currently waits for a warehouse receipt.
func ValidateFlowwowEditorCreation(fields []FlowwowField, r ce.Request) error {
	name, description := r.Name, r.Description
	if r.Channel.Name != nil {
		name = *r.Channel.Name
	}
	if r.Channel.Description != nil {
		description = *r.Channel.Description
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("Flowwow: заполните название товара")
	}
	if len(r.Images) == 0 {
		return errors.New("Flowwow: добавьте фотографию")
	}
	item := make(map[string]any, len(fields))
	userFields := make([]FlowwowField, 0, len(fields))
	for _, f := range fields {
		switch f.Field {
		case "offerId", "subCategoryId", "productType", "stock", "price", "discount":
			// Managed fields are available as alternatives for required fields.
			item[f.Field] = true
		case "productionTime": // Removed by the warehouse stock workflow.
		case "name":
			item[f.Field] = name
			userFields = append(userFields, f)
		case "description":
			item[f.Field] = description
			userFields = append(userFields, f)
		case "images":
			item[f.Field] = flowwowImages(r.Images)
			userFields = append(userFields, f)
		default:
			v := r.Channel.Attributes[f.Field]
			if n, ok := v.(float64); f.Type == "bool" && ok && (n == 0 || n == 1) {
				v = n == 1
			}
			item[f.Field] = v
			userFields = append(userFields, f)
		}
	}
	applyFlowwowEditorDimensions(fields, r, item)
	if item["isPostDelivery"] == true {
		applyFlowwowPostalMeasurements(fields, r.Packaging, item)
	}
	normalizeFlowwowDocuments(item)
	return ValidateFlowwowFields(userFields, item)
}

func FlowwowEditorValuePresent(v any) bool {
	switch value := v.(type) {
	case []string:
		return len(value) > 0
	case map[string]any:
		if len(value) == 0 {
			return false
		}
		if val, ok := value["val"]; ok {
			return flowwowPresent(val) && flowwowPresent(value["measure"])
		}
	}
	return flowwowPresent(v)
}

// Only explicit edits may clear remote values; omitted properties are merged
// from the live card by the publisher.
func ValidateFlowwowRequiredEdits(fields []FlowwowField, ch ce.Channel, site map[string]any) error {
	item := make(map[string]any, len(ch.Attributes))
	for k, v := range ch.Attributes {
		item[k] = v
	}
	delete(item, "productionTime")
	item["stock"] = true
	if ch.Description != nil {
		item["description"] = *ch.Description
	}
	applyFlowwowEditorDimensions(fields, ce.Request{Channel: ch, SiteAttributes: site}, item)
	for _, f := range fields {
		if !f.Required || f.Field == "productionTime" {
			continue
		}
		v, edited := item[f.Field]
		if !edited || FlowwowEditorValuePresent(v) {
			continue
		}
		alternative := false
		for _, dep := range f.DependsOn {
			if FlowwowEditorValuePresent(item[dep]) {
				alternative = true
				break
			}
		}
		if !alternative {
			return fmt.Errorf("Flowwow: заполните «%s»", f.Name)
		}
	}
	return nil
}

func ParseFlowwowFields(raw json.RawMessage) ([]FlowwowField, error) {
	var schema struct {
		Data []FlowwowField `json:"data"`
	}
	if json.Unmarshal(raw, &schema) != nil || len(schema.Data) == 0 {
		return nil, errors.New("Flowwow: не получены правила подкатегории")
	}
	return schema.Data, nil
}

// Flowwow accepts at most six photos, ordered with the cover first.
func flowwowImages(images []string) []string {
	if len(images) > ce.FlowwowGalleryLimit {
		return images[:ce.FlowwowGalleryLimit]
	}
	return images
}

type FlowwowField struct {
	MaxItems  int      `json:"maxItems,omitempty"`
	Name      string   `json:"name"`
	Field     string   `json:"field"`
	Type      string   `json:"type"`
	Required  bool     `json:"required"`
	DependsOn []string `json:"dependsOn"`
	Min       *float64 `json:"minValue"`
	Max       *float64 `json:"maxValue"`
	Decimals  *int     `json:"maxDecimalPlaces"`
	Values    []struct {
		ID   any    `json:"id"`
		Name string `json:"name"`
	} `json:"values"`
	Measure []FlowwowMeasure `json:"measure"`
}

type FlowwowMeasure struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Min      *float64 `json:"minValue"`
	Max      *float64 `json:"maxValue"`
	Decimals *int     `json:"maxDecimalPlaces"`
}

func (c *FlowwowClient) SyncStock(ctx context.Context, offer, remoteID string, stock int) error {
	if stock < 0 {
		return errors.New("Flowwow: неверный остаток")
	}
	if stock > 0 {
		card, err := c.stockCard(ctx, offer, remoteID)
		if err != nil {
			return err
		}
		if card.Stock != nil && *card.Stock == stock {
			return nil
		}
	}
	_, err := c.batch(ctx, "PUT", "stocks/put", "offers", map[string]any{"offerId": offer, "stock": stock})
	if err == nil {
		card, readErr := c.stockCard(ctx, offer, remoteID)
		if readErr != nil {
			return readErr
		}
		if card.Stock == nil || *card.Stock != stock || stock == 0 && (card.IsActive == nil || *card.IsActive) {
			return errors.New("Flowwow: остаток пока не подтверждён чтением карточки")
		}
		return nil
	}
	var rejected *FlowwowValidationError
	if stock == 0 && errors.As(err, &rejected) &&
		rejected.Message == "Flowwow: товар не принят — Товар не может иметь доступное количество" {
		card, readErr := c.stockCard(ctx, offer, remoteID)
		if readErr == nil && card.IsActive != nil && !*card.IsActive && card.Stock != nil && *card.Stock == 0 {
			return nil
		}
	}
	return err
}

type flowwowStockCard struct {
	ProductID  int64  `json:"productId"`
	OfferID    string `json:"offerId"`
	Price      string `json:"price"`
	Discount   string `json:"discount"`
	IsActive   *bool  `json:"isActive"`
	IsArchived bool   `json:"isArchived"`
	Stock      *int   `json:"stock"`
}

func (c *FlowwowClient) stockCard(ctx context.Context, offer, remoteID string) (flowwowStockCard, error) {
	id, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil || id <= 0 || offer == "" {
		return flowwowStockCard{}, errors.New("Flowwow: проверьте ID и артикул связанной карточки")
	}
	var result struct {
		Items []flowwowStockCard `json:"items"`
	}
	if err = c.call(ctx, "POST", "products", map[string]any{"productIds": []int64{id}, "withArchive": false, "limit": 2}, &result); err != nil {
		return flowwowStockCard{}, err
	}
	if len(result.Items) == 1 {
		card := result.Items[0]
		if card.ProductID == id && card.OfferID == offer && !card.IsArchived {
			return card, nil
		}
	}
	return flowwowStockCard{}, errors.New("Flowwow: связанная карточка не найдена по ID и артикулу")
}

// HideOutOfStock applies an independently confirmed zero from the source
// warehouse, including made-to-order cards that reject numeric stock changes.
func (c *FlowwowClient) HideOutOfStock(ctx context.Context, offer, remoteID string, beforeHide func() error) (bool, error) {
	card, err := c.stockCard(ctx, offer, remoteID)
	if err != nil {
		return false, err
	}
	if card.IsActive == nil {
		return false, errors.New("Flowwow: не удалось подтвердить видимость карточки")
	}
	stockAlreadyZero := card.Stock != nil && *card.Stock == 0
	if !*card.IsActive {
		return stockAlreadyZero, nil
	}
	if beforeHide != nil {
		if err := beforeHide(); err != nil {
			return false, err
		}
	}
	if err := c.setStockVisibility(ctx, card, false); err != nil {
		return false, err
	}
	return stockAlreadyZero, nil
}

func (c *FlowwowClient) RestoreInStock(ctx context.Context, offer, remoteID string, stock int) error {
	card, err := c.stockCard(ctx, offer, remoteID)
	if err != nil {
		return err
	}
	if stock <= 0 || card.Stock == nil || *card.Stock != stock || card.IsActive == nil {
		return errors.New("Flowwow: перед возвратом в продажу нужно подтвердить положительный остаток")
	}
	if *card.IsActive {
		return nil
	}
	return c.setStockVisibility(ctx, card, true)
}

func (c *FlowwowClient) setStockVisibility(ctx context.Context, card flowwowStockCard, active bool) error {
	path := "products/hide"
	operation := "скрытие"
	if active {
		path, operation = "products/unhide", "возврат в продажу"
	}
	var result struct {
		Data   []flowwowStockCard `json:"data"`
		Errors []json.RawMessage  `json:"errors"`
	}
	if err := c.call(ctx, "POST", path, map[string]any{"offers": []map[string]string{{"offerId": card.OfferID}}}, &result); err != nil {
		return err
	}
	if len(result.Errors) == 0 && len(result.Data) == 1 {
		confirmed := result.Data[0]
		if confirmed.ProductID == card.ProductID && confirmed.OfferID == card.OfferID && confirmed.IsActive != nil && *confirmed.IsActive == active && !confirmed.IsArchived {
			readBack, e := c.stockCard(ctx, card.OfferID, strconv.FormatInt(card.ProductID, 10))
			if e != nil {
				return e
			}
			if readBack.IsActive != nil && *readBack.IsActive == active {
				return nil
			}
		}
	}
	return fmt.Errorf("Flowwow: API не подтвердил %s связанной карточки", operation)
}

type FlowwowValidationError struct{ Message string }

func (e *FlowwowValidationError) Error() string { return e.Message }

func (c *FlowwowClient) ReadEditorCardByArticle(ctx context.Context, channel, article string) (*ce.RemoteCard, error) {
	if channel != "flowwow" {
		return nil, errors.New("Неизвестная площадка")
	}
	card, err := c.find(ctx, article, "")
	if err != nil || card == nil {
		return nil, err
	}
	if card.ProductID <= 0 || card.IsArchived || card.Type != 1 || card.SubCategoryID <= 0 {
		return nil, errors.New("Карточка Flowwow найдена, но недоступна для привязки")
	}
	gallery, _ := c.editorGallery(ctx, card)
	normalizeFlowwowDocuments(card.Properties)
	return &ce.RemoteCard{Gallery: gallery, ExternalIDs: ce.RemoteIDs{OfferID: card.OfferID, ProductID: strconv.FormatInt(card.ProductID, 10)}, Card: ce.Request{Name: card.Name, Description: card.Description, Channel: ce.Channel{Category: ce.Category{ID: strconv.FormatInt(card.SubCategoryID, 10)}, Attributes: card.Properties}}}, nil
}
