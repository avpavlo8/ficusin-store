package integration

// Flowwow's official Seller API: https://seller-docs.flowwow.com/5.-instrumenty-prodavca/5.1-dokumentaciya-i-podderzhka-po-api/otkrytoe-api-dlya-prodavcov-0.0.1
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type FlowwowClient struct {
	token, shopID string
	client        *http.Client
	mu            sync.Mutex
	retryAt       time.Time
}

func NewFlowwowClient(token, shopID string) *FlowwowClient {
	return &FlowwowClient{token: strings.TrimSpace(token), shopID: strings.TrimSpace(shopID), client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *FlowwowClient) Configured() bool {
	id, e := strconv.ParseUint(c.shopID, 10, 32)
	return c.token != "" && e == nil && id > 0
}
func (c *FlowwowClient) ShopID() string { return c.shopID }
func (c *FlowwowClient) call(ctx context.Context, method, path string, body any, out any) error {
	if !c.Configured() {
		return errors.New("Flowwow: задайте FLOWWOW_API_TOKEN и FLOWWOW_SHOP_ID на сервере")
	}
	c.mu.Lock()
	cooling := time.Now().Before(c.retryAt)
	c.mu.Unlock()
	if cooling {
		return &FlowwowError{Status: 429}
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
		return errors.New("Flowwow: не получен ответ API; проверьте результат операции")
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if e != nil {
		return errors.New("Flowwow: ответ не прочитан")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		delay := flowwowRetryAfter(resp.Header.Get("Retry-After"), time.Minute)
		c.mu.Lock()
		until := time.Now().Add(delay)
		if until.After(c.retryAt) {
			c.retryAt = until
		}
		c.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &FlowwowError{Status: resp.StatusCode}
		if resp.StatusCode == http.StatusLocked {
			failure.RetryAfter = flowwowRetryAfter(resp.Header.Get("Retry-After"), 0)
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

func flowwowRetryAfter(header string, fallback time.Duration) time.Duration {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds >= 0 && seconds < 86400 {
		return time.Duration(seconds) * time.Second
	}
	if until, err := http.ParseTime(header); err == nil {
		return max(0, time.Until(until))
	}
	return fallback
}

type FlowwowError struct {
	Status     int
	Message    string
	RetryAfter time.Duration
}

func (e *FlowwowError) Error() string {
	message := fmt.Sprintf("Flowwow: API вернул HTTP %d", e.Status)
	if e.Message != "" {
		message += " — " + e.Message
	}
	return message
}
func (e *FlowwowError) HTTPStatus() int { return e.Status }

type FlowwowProduct struct {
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
	items, _, e := c.Products(ctx, filter)
	if e != nil {
		return nil, e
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
	if kind == "existing" {
		identifier := strings.TrimSpace(category)
		if identifier == "" || len(identifier) > 64 {
			return nil, errors.New("Flowwow: укажите артикул или ID карточки")
		}
		var card *FlowwowProduct
		var err error
		if strings.HasPrefix(identifier, "id:") {
			id, parseErr := strconv.ParseInt(strings.TrimPrefix(identifier, "id:"), 10, 64)
			if parseErr != nil || id <= 0 {
				return nil, errors.New("Flowwow: укажите числовой ID карточки")
			}
			card, err = c.ReadAttachCard(ctx, id)
		} else {
			card, err = c.find(ctx, strings.TrimPrefix(identifier, "offer:"), "")
		}
		if err != nil {
			return nil, err
		}
		if card == nil || card.IsArchived || card.Type != 1 {
			return nil, errors.New("Активная карточка Flowwow не найдена в каталоге магазина")
		}
		return json.Marshal(map[string]any{"data": card})
	}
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
func (c *FlowwowClient) Advance(ctx context.Context, channel string, r ce.Request, p ce.Progress) (ce.Result, error) {
	if channel != "flowwow" {
		return ce.Result{}, errors.New("Flowwow: неверный канал")
	}
	if !c.Configured() {
		return ce.Result{Progress: p, Status: "failed", Message: "Flowwow API не подключён"}, nil
	}
	if r.Action == "price" {
		return c.advancePrice(ctx, r, p)
	}
	now := time.Now()
	if p.FlowwowLockedSince != nil && !now.Before(p.FlowwowLockedSince.Add(flowwowLockRetryWindow)) {
		return flowwowLockFailure(p, ""), nil
	}
	result, err := c.advanceContent(ctx, r, p)
	if err == nil {
		result.Progress.FlowwowLockedSince = nil
		return result, nil
	}
	// Lookup, readback and updates of a known card can resume after an
	// explicit rejection. The create and mapping write paths keep their safeguards.
	switch p.Stage {
	case "", "update", "verify", "reconcile":
		var locked *FlowwowError
		if errors.As(err, &locked) && locked.Status == http.StatusLocked {
			return flowwowLockedResult(p, locked, time.Now()), nil
		}
	}
	return result, err
}

const flowwowLockRetryWindow = 15 * time.Minute

func flowwowLockedResult(p ce.Progress, locked *FlowwowError, now time.Time) ce.Result {
	if p.FlowwowLockedSince == nil {
		p.FlowwowLockedSince = &now
	}
	delay := max(time.Minute, locked.RetryAfter)
	if !now.Add(delay).Before(p.FlowwowLockedSince.Add(flowwowLockRetryWindow)) {
		return flowwowLockFailure(p, locked.Message)
	}
	return ce.Result{Progress: p, Status: "queued", RetryAfter: delay,
		Message: "Flowwow временно заблокировал обновление карточки. Повторим автоматически."}
}

func flowwowLockFailure(p ce.Progress, detail string) ce.Result {
	message := "Flowwow заблокировал обновление карточки (HTTP 423). Проверьте карточку в кабинете Flowwow и повторите обмен."
	if detail != "" {
		message += " Ответ Flowwow: " + detail
	}
	p.FlowwowLockedSince = nil
	return ce.Result{Progress: p, Status: "failed", Message: message}
}

func (c *FlowwowClient) advanceContent(ctx context.Context, r ce.Request, p ce.Progress) (ce.Result, error) {
	result := func(stage, status, message string) ce.Result {
		p.Stage = stage
		return ce.Result{Progress: p, Status: status, Message: message}
	}
	if r.Action == "create" && r.Channel.PriceMinor > 0 {
		r.PriceMinor = r.Channel.PriceMinor
	}
	if r.Channel.Content != nil {
		r.Name, r.Description = r.Channel.Content.Name, r.Channel.Content.Description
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
	if r.ProcurementMeasurements && (r.Action != "update" || r.ExistingID == "" || r.ExistingID != offer) {
		return result(p.Stage, "needs_attention", "Для изменения размеров нужна прежняя подтверждённая связь с карточкой Flowwow"), nil
	}
	if offer == "" || len(offer) > 50 {
		return ce.Result{}, errors.New("Flowwow: артикул должен содержать от 1 до 50 символов")
	}
	switch p.Stage {
	case "packaging-obsolete":
		return result("done", "synced", "Упаковка или связь карточки изменилась. Старая отправка пропущена."), nil
	case "gallery-update-unknown":
		return result(p.Stage, "needs_attention", "Flowwow не подтвердил сохранение. Проверьте карточку и галерею в кабинете"), nil
	case "":
		productID := ""
		if r.Action == "link" {
			productID = r.Channel.ExistingID
		}
		remote, e := c.find(ctx, offer, productID)
		if e != nil {
			return ce.Result{}, e
		}
		if remote != nil {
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
		item, e := c.productPayload(ctx, r, offer, nil)
		if e != nil {
			return ce.Result{}, e
		}
		p.Native, _ = json.Marshal(item)
		return result("create", "queued", "Готовим создание карточки Flowwow"), nil
	case "mapping":
		_, e := c.batch(ctx, "POST", "products/offersMappings", "offers", map[string]any{"offerId": offer, "productId": mustFlowwowID(p.IDs.ProductID)})
		if e != nil {
			return ce.Result{}, e
		}
		return result("update", "queued", "Артикул назначен, готовим обновление"), nil
	case "reconcile":
		remote, e := c.find(ctx, offer, "")
		if e != nil {
			return ce.Result{}, e
		}
		if remote == nil {
			return result("reconcile", "needs_attention", "Ответ на создание не получен, карточка пока не найдена. Повторное создание остановлено; проверьте кабинет Flowwow"), nil
		}
		p.IDs = ce.RemoteIDs{ProductID: fmt.Sprint(remote.ProductID), OfferID: remote.OfferID}
		return result("update", "queued", "Карточка после создания найдена"), nil
	case "create", "update":
		var remote *FlowwowProduct
		if p.Stage == "update" {
			var e error
			remote, e = c.find(ctx, offer, "")
			if e != nil {
				return ce.Result{}, e
			}
			if remote == nil || fmt.Sprint(remote.ProductID) != p.IDs.ProductID {
				return result("update", "needs_attention", "Связь карточки Flowwow изменилась; проверьте её перед обновлением"), nil
			}
		}
		var item map[string]any
		var e error
		if p.Stage == "create" {
			if json.Unmarshal(p.Native, &item) != nil || item["offerId"] != offer {
				return result("create", "needs_attention", "Не сохранён запрос создания Flowwow; повторная отправка остановлена"), nil
			}
			if r.PriceMinor <= 0 {
				p.CreateAttempted = false
				p.Native = nil
				return result("", "failed", "Flowwow: для создания нужна положительная цена"), nil
			}
			if item["stock"] != nil && r.Channel.Attributes["stock"] != nil {
				item["stock"] = r.Channel.Attributes["stock"]
			}
			item["price"] = flowwowPrice(r.PriceMinor)
		} else if r.PackagingOnly {
			if remote.IsArchived || !remote.IsPostDelivery || len(remote.Images) > 6 {
				return result("update", "failed", errFlowwowPostalPackaging.Error()), nil
			}
			r.Name, r.Description, r.Images = remote.Name, remote.Description, remote.Images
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
			fields := map[string]string{}
			item, e = c.productPayloadWithMeasurements(ctx, r, offer, remote, fields)
			if e != nil {
				return ce.Result{Progress: p}, e
			}
			// A regular Flowwow update replaces the gallery with the site's
			// ordered photos. Keep the full set for exact readback.
			images := flowwowImages(r.Images)
			count := len(images)
			p.PhotoCount, p.PhotoWrite, p.PhotoRemoved = &count, nil, nil
			properties := map[string]any{}
			for field := range fields {
				properties[field] = item[field]
			}
			p.Native, _ = json.Marshal(flowwowMeasurementReceipt{Properties: properties, Fields: fields, Images: images})
		}
		path := "products/" + p.Stage
		b, e := c.batch(ctx, "POST", path, "products", item)
		if e != nil {
			var rejected *FlowwowValidationError
			var httpErr *FlowwowError
			if p.Stage == "create" && errors.As(e, &httpErr) && httpErr.Status == 429 {
				p.CreateAttempted = false
				return result("create", "queued", e.Error()), nil
			}
			if p.Stage == "update" && !errors.As(e, &rejected) && (!errors.As(e, &httpErr) || httpErr.Status >= 500) {
				p.Ambiguous = true
				if r.PackagingOnly {
					return result("verify", "queued", "Flowwow не подтвердил запрос. Проверяем габариты упаковки."), nil
				}
				return result("gallery-update-unknown", "needs_attention", "Flowwow не подтвердил сохранение. Проверьте карточку и галерею в кабинете"), nil
			}
			if p.Stage == "create" && (errors.As(e, &rejected) || errors.As(e, &httpErr) && (httpErr.Status == 400 || httpErr.Status == 401 || httpErr.Status == 403 || httpErr.Status == 422)) {
				p.CreateAttempted = false
				p.Native = nil
				return result("", "failed", e.Error()), nil
			}
			return ce.Result{Progress: p}, e
		}
		remoteID := fmt.Sprint(b.Data[0].ProductID)
		if p.Stage == "update" && remoteID != p.IDs.ProductID {
			return result("update", "needs_attention", "Flowwow вернул другой ID после обновления. Проверьте существующую карточку"), nil
		}
		p.IDs = ce.RemoteIDs{ProductID: remoteID, OfferID: offer}
		p.Checks = 0
		return result("verify", "queued", "Flowwow принял данные; проверяем карточку"), nil
	case "verify":
		remote, e := c.find(ctx, offer, "")
		if e != nil {
			return ce.Result{}, e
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
		var receipt flowwowMeasurementReceipt
		receiptErr := json.Unmarshal(p.Native, &receipt)
		photosVerified := false
		if remote != nil && fmt.Sprint(remote.ProductID) == p.IDs.ProductID {
			photosVerified = len(remote.Images) == len(flowwowImages(r.Images))
			if len(receipt.Images) != 0 {
				photosVerified, e = confirmFlowwowGallery(ctx, nil, receipt.Images, remote.Images)
				if e != nil {
					if p.Checks >= 100 {
						return result("verify", "needs_attention", "Не удалось прочитать фотографии из галереи Flowwow для сверки"), nil
					}
					return result("verify", "queued", "Ожидаем доступности фотографий Flowwow для сверки"), nil
				}
			} else if p.PhotoCount != nil {
				// Old durable updates recorded only additions and removals.
				photosVerified, e = catalogPhotoWriteConfirmed(ctx, nil, remote.Images, p)
				if e != nil {
					return ce.Result{Progress: p}, e
				}
			}
		}
		var differences []string
		if remote == nil || fmt.Sprint(remote.ProductID) != p.IDs.ProductID {
			differences = append(differences, "привязка карточки")
		} else {
			if strings.TrimSpace(remote.Name) != strings.TrimSpace(r.Name) {
				differences = append(differences, "название")
			}
			if flowwowPlainText(remote.Description) != flowwowPlainText(r.Description) {
				differences = append(differences, "описание")
			}
			if r.Action == "create" && p.PhotoCount == nil && (!flowwowPriceEqual(remote.Price, r.PriceMinor) || !flowwowPriceEqual(remote.Discount, 0)) {
				differences = append(differences, "цена или скидка")
			}
			if !photosVerified {
				differences = append(differences, fmt.Sprintf("фотографии (получено %d, ожидается %d)", len(remote.Images), len(flowwowImages(r.Images))))
			}
		}
		if len(differences) > 0 {
			if p.Checks >= 100 {
				return result("verify", "needs_attention", "Flowwow не подтвердил: "+strings.Join(differences, ", ")), nil
			}
			return result("verify", "queued", "Ожидаем подтверждения Flowwow: "+strings.Join(differences, ", ")), nil
		}

		if r.SavedContent {
			if receiptErr != nil {
				return result("verify", "needs_attention", "Не удалось проверить отправленные характеристики Flowwow"), nil
			}
			available := map[string]bool{}
			for field, want := range receipt.Properties {
				desired, _ := json.Marshal(want)
				actual, _ := json.Marshal(remote.Properties[field])
				if string(actual) != string(desired) {
					message := "Flowwow не подтвердил высоту растения"
					if receipt.Fields[field] == "packaging" {
						message = "Flowwow не подтвердил габариты почтовой упаковки"
					} else if receipt.Fields[field] == "pot_diameter_cm" {
						message = "Flowwow не подтвердил диаметр горшка"
					}
					if p.Checks >= 15 {
						return result("verify", "needs_attention", message), nil
					}
					return result("verify", "queued", message), nil
				}
				available[receipt.Fields[field]] = true
			}
			p.MissingMeasurements = ce.MissingMeasurementMessage(r.ChangedMeasurements, available)
		}
		return result("done", "synced", "Карточка обновлена и проверена в Flowwow"), nil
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
func flowwowPrice(minor int64) string {
	return fmt.Sprintf("%d.%02d", minor/100, minor%100)
}
func (c *FlowwowClient) productPayload(ctx context.Context, r ce.Request, offer string, remote *FlowwowProduct) (map[string]any, error) {
	return c.productPayloadWithMeasurements(ctx, r, offer, remote, nil)
}

func (c *FlowwowClient) productPayloadWithMeasurements(ctx context.Context, r ce.Request, offer string, remote *FlowwowProduct, measurements map[string]string) (map[string]any, error) {
	r.Images = flowwowImages(r.Images)
	category := r.Channel.Category.ID
	if remote != nil {
		if remote.Type != 1 {
			return nil, errors.New("Flowwow: готовые и дополнительные товары не поддерживаются этим каналом")
		}
		category = fmt.Sprint(remote.SubCategoryID)
		if r.Channel.Category.ID != "" && r.Channel.Category.ID != category {
			return nil, errors.New("Подкатегория не обновлена: API Flowwow не позволяет менять подкатегорию существующей карточки")
		}
	}
	schema, e := c.readFlowwowFields(ctx, category)
	if e != nil {
		return nil, e
	}
	item := map[string]any{}
	allowed := map[string]bool{}
	// Only fields allowed by the current category are retained from the remote card.
	for _, f := range schema {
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
		if v, ok := r.Channel.Attributes[f.Field]; ok {
			item[f.Field] = v
		}
		if (remote == nil && item[f.Field] == nil) || r.SavedContent {
			if code, value := flowwowPlantMeasurement(f, r.SiteAttributes); code != "" {
				item[f.Field] = value
				if measurements != nil {
					measurements[f.Field] = code
				}
			}
		}
		if r.ProcurementMeasurements && measurements != nil {
			if code, value := flowwowPlantMeasurement(f, r.SiteAttributes); code != "" {
				item[f.Field] = value
				measurements[f.Field] = code
			}
		}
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
		fields := flowwowPostalMeasurements(schema, r.Packaging)
		if len(fields) != 0 {
			delete(item, "approximateWeight")
			for field, value := range fields {
				item[field] = value
				if measurements != nil {
					measurements[field] = "packaging"
				}
			}
		} else if r.PackagingOnly {
			return nil, errFlowwowPostalPackaging
		}
	}
	item["offerId"], item["productType"], item["subCategoryId"] = offer, 1, mustFlowwowID(category)
	item["name"], item["description"], item["price"], item["discount"], item["images"] = r.Name, r.Description, flowwowPrice(r.PriceMinor), "0", r.Images
	if remote != nil {
		item["price"], item["discount"] = remote.Price, remote.Discount
	}
	if r.ProcurementMeasurements {
		if len(measurements) == 0 {
			return nil, errFlowwowPlantMeasurementsUnavailable
		}
	}
	if (r.PriceMinor <= 0 && remote == nil) || strings.TrimSpace(r.Name) == "" || len([]rune(r.Name)) > 255 || len([]rune(r.Description)) > 5000 || len(r.Images) == 0 {
		return nil, errors.New("Flowwow: нужны название до 255 символов, описание до 5000, положительная цена и фото")
	}
	for _, image := range r.Images {
		if !publicFlowwowImage(image) {
			return nil, errors.New("Flowwow: фотографии должны иметь публичные HTTPS-ссылки")
		}
	}
	if e = ValidateFlowwowFields(schema, item); e != nil {
		return nil, e
	}
	return item, nil
}

func (c *FlowwowClient) readFlowwowFields(ctx context.Context, category string) ([]FlowwowField, error) {
	raw, err := c.Reference(ctx, "attributes", category)
	if err != nil {
		return nil, err
	}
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
	if len(images) > 6 {
		return images[:6]
	}
	return images
}

func confirmFlowwowGallery(ctx context.Context, client *http.Client, expected, actual []string) (bool, error) {
	if len(expected) != len(actual) {
		return false, nil
	}
	// The API serves square renditions and can list the cover last.
	// Confirm that each submitted photo has a distinct gallery entry.
	matcher := newCatalogPhotoMatcher(client)
	matcher.flowwow = true
	candidates := make([][]int, 0, len(expected))
	for _, source := range expected {
		matches, err := matcher.matches(ctx, source, actual, false)
		if err != nil || len(matches) == 0 {
			return false, err
		}
		candidates = append(candidates, matches)
	}
	return distinctCatalogPhotoMatches(candidates, len(actual)), nil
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
	Measure []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"measure"`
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
		if card.Stock == nil || *card.Stock != stock {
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
			return nil
		}
	}
	return fmt.Errorf("Flowwow: API не подтвердил %s связанной карточки", operation)
}

type FlowwowValidationError struct{ Message string }

func (e *FlowwowValidationError) Error() string { return e.Message }

func flowwowPlainText(value string) string {
	return strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
}
