package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// CatalogPublisher owns card creation only. The normal pricing executor never
// acquires this capability. Constructed disabled by default in cmd/api.
type CatalogPublisher struct {
	WBPhotoStorage wbPhotoStorage
	photoClient    *http.Client
	Executor       *MarketplaceExecutor
	Mock           bool
}

func catalogPrice(raw string) (float64, error) {
	p, e := strconv.ParseFloat(strings.ReplaceAll(raw, ",", "."), 64)
	if e != nil || math.IsNaN(p) || math.IsInf(p, 0) || p <= 0 {
		return 0, errors.New("нужна положительная цена площадки")
	}
	return p, nil
}
func catalogContent(r ce.Request) (string, string) {
	return r.CatalogContent()
}
func validateCatalogRequest(ch string, r ce.Request, allowLocal bool) error {
	if r.Channel.Mode == "link" {
		if strings.TrimSpace(r.Channel.ExistingID) == "" {
			return errors.New("укажите идентификатор существующего товара")
		}
		return nil
	}
	n, _ := catalogContent(r)
	if n == "" {
		return errors.New("заполните название товара")
	}
	if r.SellerArticle(ch) == "" {
		return errors.New("заполните артикул продавца")
	}
	if ch == "wb" && len([]rune(n)) > 60 {
		return errors.New("название Wildberries должно быть не длиннее 60 символов")
	}
	if ch == "ozon" && r.Channel.Category.TypeID <= 0 {
		return errors.New("выберите категорию и тип Ozon")
	}
	if r.Action != "updating" {
		if err := validateCatalogPhotos(ch, r.Images, allowLocal); err != nil {
			return err
		}
	}
	p := r.Packaging
	if p.Length <= 0 || p.Width <= 0 || p.Height <= 0 || p.Weight <= 0 {
		return errors.New("заполните габариты и вес упаковки")
	}
	for _, x := range []float64{p.Length, p.Width, p.Height, p.Weight} {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return errors.New("некорректные габариты")
		}
	}
	if len(r.Schema) == 0 {
		return errors.New("загрузите характеристики выбранной категории")
	}
	return nil
}

const ozonCatalogPhotoLimit = 15

func validateCatalogPhotos(ch string, images []string, allowLocal bool) error {
	if len(images) == 0 {
		return errors.New("добавьте фотографию")
	}
	max := 30
	if ch == "ozon" {
		max = ozonCatalogPhotoLimit
	}
	if len(images) > max {
		return fmt.Errorf("для %s допустимо максимум %d фото", ch, max)
	}
	for _, image := range images {
		u, e := url.Parse(image)
		if e != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && !(allowLocal && u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
			return errors.New("для площадки нужны прямые публичные HTTPS-ссылки на фото")
		}
		ip := net.ParseIP(u.Hostname())
		if !allowLocal && (isLoopbackHost(u.Hostname()) || strings.HasSuffix(u.Hostname(), ".local") || ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified())) {
			return errors.New("локальные фото недоступны площадке")
		}
	}
	return nil
}

func catalogAttributes(ch string, r ce.Request) ([]map[string]any, error) {
	return catalogAttributesForCard(ch, r, false)
}
func catalogAttributesForCard(ch string, r ce.Request, submission bool) ([]map[string]any, error) {
	result := []map[string]any{}
	name, description := catalogContent(r)
	if submission && ch == "ozon" {
		description = ozonDescriptionText(description)
	}
	for _, a := range r.Schema {
		role := a.Role(ch)
		if role == "description" && ch == "wb" && a.Mandatory() && description == "" && r.Action != "updating" {
			return nil, fmt.Errorf("заполните «%s»", a.Name)
		}
		if role == "vat" && ch == "ozon" || ch == "wb" && (role == "brand" || role == "name" || role == "description" || role == "article") {
			continue
		}
		raw := r.Channel.Attributes[strconv.FormatInt(a.Key(), 10)]
		if submission && ch == "ozon" && a.ID == 4497 && a.ComplexID == 0 && a.DictionaryID == 0 &&
			strings.EqualFold(strings.TrimSpace(a.Name), "Вес с упаковкой, г") && len(ce.Values(raw)) == 1 &&
			r.Packaging.Weight > 0 && !math.IsInf(r.Packaging.Weight, 0) && !r.ProcurementMeasurements {
			raw = math.Ceil(r.Packaging.Weight)
		}
		if code := ce.SiteAttributeCode(a); code != "" {
			value := r.SiteAttributes[code]
			if r.ProcurementMeasurements {
				value = procurementMarketplaceMeasurement(a, value, ch)
			}
			if value != nil || r.Action != "updating" {
				raw = value
			}
		}
		if role != "" {
			raw = ce.CommonValue(a, r.Marketplace, r.Channel, ch, name, description)
		}
		if ch == "ozon" && a.ID == 4191 && submission {
			// A saved copy of the old annotation must not outrank editor text.
			raw = description
		}
		if r.Action == "updating" && !(ch == "wb" && role == "tnved" && r.Channel.TNVED != nil) {
			a.Required = false
			a.IsRequired = false
		}
		values, e := ce.AttributeValues(a, raw, ch)
		if e != nil {
			return nil, e
		}
		if len(values) == 0 {
			continue
		}
		if ch == "ozon" {
			vv := []map[string]any{}
			for _, v := range values {
				item := map[string]any{"value": v.Value}
				if a.DictionaryID > 0 || role == "type" {
					item["dictionary_value_id"] = v.DictionaryID
				}
				vv = append(vv, item)
			}
			result = append(result, map[string]any{"id": a.Key(), "complex_id": a.ComplexID, "values": vv})
		} else {
			var value any
			if a.Numeric(ch) {
				n, _ := strconv.ParseFloat(strings.ReplaceAll(values[0].Value, ",", "."), 64)
				value = n
			} else {
				texts := []string{}
				for _, v := range values {
					texts = append(texts, v.Value)
				}
				value = texts
			}
			result = append(result, map[string]any{"id": a.Key(), "value": value})
		}
	}
	return result, nil
}

// Ozon mirrors gross grams in both weight and attribute 4497. Build the
// outgoing values from the same package snapshot. Never normalize a live
// response or mutate stored attributes while comparing it.
func ozonSubmissionAttributes(r ce.Request) ([]map[string]any, error) {
	return catalogAttributesForCard("ozon", r, true)
}

func BuildOzonCard(r ce.Request, allowLocal bool) (map[string]any, error) {
	if e := validateCatalogRequest("ozon", r, allowLocal); e != nil {
		return nil, e
	}
	if r.Action == "updating" {
		if err := validateCatalogPhotos("ozon", r.Images, allowLocal); err != nil {
			return nil, err
		}
	}
	price, e := catalogPrice(r.OzonPrice)
	if e != nil {
		return nil, e
	}
	attrs, e := ozonSubmissionAttributes(r)
	if e != nil {
		return nil, e
	}
	category, e := strconv.ParseInt(r.Channel.Category.ID, 10, 64)
	if e != nil || category <= 0 {
		return nil, errors.New("некорректная категория Ozon")
	}
	name, _ := catalogContent(r)
	plain := append([]map[string]any{}, r.OzonUnlistedAttributes...)
	groups := map[int64][]map[string]any{}
	complex := []map[string]any{}
	for _, a := range attrs {
		if id, _ := a["complex_id"].(int64); id > 0 {
			groups[id] = append(groups[id], a)
		} else {
			plain = append(plain, a)
		}
	}
	if len(r.OzonOriginalGroups) > 0 {
		kept, err := mergeExistingOzonGroups(r.OzonOriginalGroups, groups)
		if err != nil {
			return nil, err
		}
		complex = append(complex, kept...)
	}
	for _, group := range groups {
		if len(group) > 0 {
			complex = append(complex, map[string]any{"attributes": group})
		}
	}
	return map[string]any{"items": []any{map[string]any{"offer_id": r.SellerArticle("ozon"), "name": name, "description_category_id": category, "type_id": r.Channel.Category.TypeID, "attributes": plain, "complex_attributes": complex, "barcode": r.Barcode, "price": strconv.FormatFloat(price, 'f', 2, 64), "currency_code": "RUB", "vat": "0", "depth": int64(math.Ceil(r.Packaging.Length * 10)), "width": int64(math.Ceil(r.Packaging.Width * 10)), "height": int64(math.Ceil(r.Packaging.Height * 10)), "dimension_unit": "mm", "weight": int64(math.Ceil(r.Packaging.Weight)), "weight_unit": "g", "primary_image": r.Images[0], "images": r.Images[1:]}}}, nil
}

// Keep each remote complex row intact when the category schema omits a
// characteristic. A flat editor value may replace a field in one row only.
func mergeExistingOzonGroups(original []ce.OzonAttributeGroup, groups map[int64][]map[string]any) ([]map[string]any, error) {
	existing := map[int64][]map[string]any{}
	for _, group := range original {
		for _, attr := range group.Attributes {
			id := numberID(attr["id"])
			existing[id] = append(existing[id], attr)
		}
	}
	replacements := map[int64]map[string]any{}
	for gid, attrs := range groups {
		added := []map[string]any{}
		for _, attr := range attrs {
			id := numberID(attr["id"])
			switch values := existing[id]; len(values) {
			case 0:
				added = append(added, attr)
			case 1:
				replacements[id] = attr
			default:
				desired, _ := json.Marshal(attr["values"])
				if !slices.ContainsFunc(values, func(old map[string]any) bool {
					raw, _ := json.Marshal(old["values"])
					return string(raw) == string(desired)
				}) {
					return nil, errors.New("для изменения повторяющейся группы характеристик Ozon требуется выбрать строку в кабинете продавца")
				}
			}
		}
		groups[gid] = added
	}
	result := make([]map[string]any, 0, len(original))
	for _, group := range original {
		attrs := append([]map[string]any(nil), group.Attributes...)
		for i, attr := range attrs {
			if replacement := replacements[numberID(attr["id"])]; replacement != nil {
				attrs[i] = replacement
			}
		}
		result = append(result, map[string]any{"attributes": attrs})
	}
	return result, nil
}
func BuildWBCard(r ce.Request, allowLocal bool) ([]map[string]any, error) {
	return buildWBCard(r, allowLocal, r.Action == "" || r.Action == "create" || r.Action == "creating")
}

func buildWBCard(r ce.Request, allowLocal, creating bool) ([]map[string]any, error) {
	if e := validateCatalogRequest("wb", r, allowLocal); e != nil {
		return nil, e
	}
	size := map[string]any{"techSize": "0", "skus": []string{r.Barcode}}
	if r.Action != "updating" {
		price, err := catalogPrice(r.WBPrice)
		if err != nil {
			return nil, err
		}
		size["price"] = int64(math.Ceil(price))
		if r.WBInitialPrice != nil {
			// Creation accepts whole rubles. The normal price stage applies the
			// approved base and discount after WB assigns the new nmID.
			size["price"] = (r.WBInitialPrice.SellerMinor() + 99) / 100
		}
	}
	attrs, e := catalogAttributes("wb", r)
	if e != nil {
		return nil, e
	}
	category, e := strconv.ParseInt(r.Channel.Category.ID, 10, 64)
	if e != nil || category <= 0 {
		return nil, errors.New("некорректная категория Wildberries")
	}
	name, description := catalogContent(r)
	variant := map[string]any{"vendorCode": r.SellerArticle("wb"), "title": name, "dimensions": map[string]any{"length": int64(math.Ceil(r.Packaging.Length)), "width": int64(math.Ceil(r.Packaging.Width)), "height": int64(math.Ceil(r.Packaging.Height)), "weightBrutto": r.Packaging.Weight / 1000}, "characteristics": attrs, "sizes": []any{size}}
	if brand := r.Channel.WBBrand(r.Marketplace); brand != "" || !creating {
		variant["brand"] = brand
	}
	hasPermit := wbHasPermitCharacteristics(attrs)
	if flag := r.Channel.ExcludeDocuments; flag != nil {
		if *flag && hasPermit {
			return nil, errors.New("Заполнены реквизиты разрешительного документа Wildberries. Снимите отметку «Документы не требуются»")
		}
		variant["documents"] = map[string]any{"excludeDocuments": *flag}
	} else if creating && !hasPermit {
		variant["documents"] = map[string]any{"excludeDocuments": true}
	}
	if description != "" || r.Action == "updating" {
		variant["description"] = description
	}
	return []map[string]any{{"subjectID": category, "variants": []any{variant}}}, nil
}
func (p *CatalogPublisher) read(ctx context.Context, ch, path string, payload any, target any) error {
	e := p.Executor
	headers := map[string]string{"Client-Id": e.ozonClientID, "Api-Key": e.ozonAPIKey}
	base := e.ozonBase
	if ch == "wb" {
		headers = map[string]string{"Authorization": e.wbToken}
		base = e.wbContentBase
	}
	return e.requestRead(ctx, http.MethodPost, base+path, payload, headers, target)
}
func (p *CatalogPublisher) write(ctx context.Context, ch, path string, payload any, target any) error {
	e := p.Executor
	headers := map[string]string{"Client-Id": e.ozonClientID, "Api-Key": e.ozonAPIKey}
	base := e.ozonBase
	if ch == "wb" {
		headers = map[string]string{"Authorization": e.wbToken}
		base = e.wbContentBase
	}
	return e.request(ctx, http.MethodPost, base+path, payload, headers, target)
}
func (p *CatalogPublisher) lookup(ctx context.Context, ch, identifier string, byArticle bool) (ce.RemoteIDs, error) {
	if ch == "ozon" {
		body := map[string]any{"offer_id": []string{}, "product_id": []int64{}, "sku": []int64{}}
		if !byArticle {
			if strings.HasPrefix(identifier, "sku:") {
				id, e := strconv.ParseInt(strings.TrimPrefix(identifier, "sku:"), 10, 64)
				if e != nil {
					return ce.RemoteIDs{}, errors.New("некорректный SKU Ozon")
				}
				body["sku"] = []int64{id}
			} else if strings.HasPrefix(identifier, "id:") {
				id, e := strconv.ParseInt(strings.TrimPrefix(identifier, "id:"), 10, 64)
				if e != nil {
					return ce.RemoteIDs{}, errors.New("некорректный product_id Ozon")
				}
				body["product_id"] = []int64{id}
			} else {
				body["offer_id"] = []string{strings.TrimPrefix(identifier, "offer:")}
			}
		} else {
			body["offer_id"] = []string{identifier}
		}
		var out struct {
			Items []struct {
				ID           int64             `json:"id"`
				OfferID      string            `json:"offer_id"`
				Barcodes     []string          `json:"barcodes"`
				Images       any               `json:"images"`
				PrimaryImage any               `json:"primary_image"`
				Errors       []json.RawMessage `json:"errors"`
				Statuses     struct {
					StatusName string `json:"status_name"`
					IsCreated  *bool  `json:"is_created"`
				} `json:"statuses"`
				Sources []struct {
					SKU int64 `json:"sku"`
				} `json:"sources"`
			} `json:"items"`
		}
		if e := p.read(ctx, ch, "/v3/product/info/list", body, &out); e != nil {
			return ce.RemoteIDs{}, e
		}
		if out.Items == nil {
			return ce.RemoteIDs{}, errors.New("Ozon вернул неполный ответ поиска")
		}
		if len(out.Items) == 0 {
			return ce.RemoteIDs{}, nil
		}
		if len(out.Items) != 1 {
			return ce.RemoteIDs{}, errors.New("найдено несколько товаров Ozon, уточните идентификатор")
		}
		v := out.Items[0]
		if v.ID <= 0 {
			return ce.RemoteIDs{}, errors.New("Ozon не вернул идентификатор карточки")
		}
		if byArticle && v.OfferID != identifier {
			return ce.RemoteIDs{}, errors.New("Ozon вернул товар с другим артикулом")
		}
		images, imagesOK := catalogPhotoURLs(v.Images)
		primary, primaryOK := catalogPhotoURLs(v.PrimaryImage)
		cover := slices.Clone(primary)
		primaryPhoto := ""
		if len(primary) == 1 && primaryOK {
			primaryPhoto = primary[0]
		}
		for _, photo := range images {
			if index := slices.Index(cover, photo); index >= 0 {
				cover = slices.Delete(cover, index, index+1)
				continue
			}
			primary = append(primary, photo)
		}
		ids := ce.RemoteIDs{ProductID: strconv.FormatInt(v.ID, 10), OfferID: v.OfferID,
			ImageCount: len(primary), Gallery: &ce.RemoteGallery{PrimaryPhoto: primaryPhoto, Photos: primary, Incomplete: !imagesOK || !primaryOK},
			RemoteStatus: v.Statuses.StatusName, IsCreated: v.Statuses.IsCreated}
		ids.OzonModerationClear = v.Errors != nil && len(v.Errors) == 0 && ids.IsCreated != nil && *ids.IsCreated &&
			(ids.RemoteStatus == "Продаётся" || ids.RemoteStatus == "Продается" || ids.RemoteStatus == "Готов к продаже")
		if len(v.Barcodes) > 0 {
			ids.Barcode = v.Barcodes[0]
		}
		if len(v.Sources) > 0 {
			ids.SKU = strconv.FormatInt(v.Sources[0].SKU, 10)
		}
		return ids, nil
	}
	match := wbArticleOrID
	if byArticle {
		match = wbExactArticle
	}
	card, err := p.findWBCard(ctx, identifier, match)
	if err != nil || card == nil {
		return ce.RemoteIDs{}, err
	}
	return card.ids, nil
}

type wbCatalogCard struct {
	ids ce.RemoteIDs
	raw json.RawMessage
}

type wbMatch int

const (
	wbArticleOrID wbMatch = iota
	wbExactArticle
	wbExactID
)

func (m wbMatch) accepts(identifier, article, id string) bool {
	return m != wbExactID && article == identifier || m != wbExactArticle && id == identifier
}

func (p *CatalogPublisher) findWBCard(ctx context.Context, identifier string, match wbMatch) (*wbCatalogCard, error) {
	return p.searchWBCard(ctx, identifier, identifier, match)
}

func (p *CatalogPublisher) searchWBCard(ctx context.Context, search, identifier string, match wbMatch) (*wbCatalogCard, error) {
	// WB search is partial; accept an exact nmID or vendorCode only.
	var out struct {
		Cards  []json.RawMessage `json:"cards"`
		Cursor struct {
			UpdatedAt string `json:"updatedAt"`
			NmID      int64  `json:"nmID"`
			Total     *int   `json:"total"`
		} `json:"cursor"`
	}
	cursor := map[string]any{"limit": 100}
	filter := map[string]any{"withPhoto": -1}
	if search != "" {
		filter["textSearch"] = search
	}
	var found *wbCatalogCard
	for page := 0; page < 100; page++ {
		out.Cards = nil
		out.Cursor.Total = nil
		out.Cursor.UpdatedAt = ""
		out.Cursor.NmID = 0
		if e := p.read(ctx, "wb", "/content/v2/get/cards/list", map[string]any{"settings": map[string]any{"cursor": cursor, "filter": filter}}, &out); e != nil {
			return nil, e
		}
		if out.Cards == nil {
			return nil, errors.New("WB вернул неполный ответ поиска")
		}
		for _, raw := range out.Cards {
			var v struct {
				ID        int64  `json:"nmID"`
				Article   string `json:"vendorCode"`
				Documents struct {
					ExcludeDocuments *bool `json:"excludeDocuments"`
				} `json:"documents"`
				Photos any    `json:"photos"`
				Video  string `json:"video"`
				Sizes  []struct {
					SKUs []string `json:"skus"`
				} `json:"sizes"`
			}
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, err
			}
			if v.ID <= 0 || strings.TrimSpace(v.Article) == "" {
				return nil, errors.New("WB не вернул nmID или артикул карточки; поиск не подтверждён")
			}
			if !match.accepts(identifier, v.Article, strconv.FormatInt(v.ID, 10)) {
				continue
			}
			photos, ok := catalogPhotoURLs(v.Photos)
			ids := ce.RemoteIDs{ProductID: strconv.FormatInt(v.ID, 10), OfferID: v.Article, WBExcludeDocuments: v.Documents.ExcludeDocuments,
				ImageCount: len(photos), Gallery: &ce.RemoteGallery{Photos: photos, Incomplete: !ok, Video: v.Video}}
			if len(v.Sizes) > 0 && len(v.Sizes[0].SKUs) > 0 {
				ids.Barcode = v.Sizes[0].SKUs[0]
			}
			if found != nil {
				return nil, errors.New("найдено несколько товаров WB; укажите точный артикул WB")
			}
			found = &wbCatalogCard{ids: ids, raw: raw}
		}
		if (out.Cursor.Total != nil && *out.Cursor.Total != len(out.Cards)) || (len(out.Cards) == 100 && (out.Cursor.Total == nil || *out.Cursor.Total != 100)) {
			return nil, errors.New("WB вернул неполную страницу поиска")
		}
		if len(out.Cards) < 100 {
			break
		}
		if out.Cursor.UpdatedAt == "" || out.Cursor.NmID <= 0 {
			return nil, errors.New("WB не вернул курсор поиска")
		}
		cursor = map[string]any{"limit": 100, "updatedAt": out.Cursor.UpdatedAt, "nmID": out.Cursor.NmID}
		if page == 99 {
			return nil, errors.New("слишком много совпадений WB; уточните артикул")
		}
	}
	return found, nil
}

func (p *CatalogPublisher) lookupCatalogTarget(ctx context.Context, channel string, expected ce.RemoteIDs) (ce.RemoteIDs, error) {
	if channel != "wb" || expected.ProductID == "" || expected.OfferID == "" {
		return p.lookup(ctx, channel, expected.OfferID, true)
	}
	card, err := p.findLinkedWBCard(ctx, expected.ProductID, expected.OfferID)
	if err != nil {
		return ce.RemoteIDs{}, err
	}
	if card == nil {
		return ce.RemoteIDs{}, errors.New("Wildberries не подтвердил сохранённую карточку. Повторите проверку связи.")
	}
	return card.ids, nil
}

func (p *CatalogPublisher) lookupResolution(ctx context.Context, channel string, r ce.Request) (ce.RemoteIDs, error) {
	if channel == "wb" && r.Channel.StaleLinkID != "" {
		card, err := p.findLinkedWBCard(ctx, r.Channel.StaleLinkID, r.SellerArticle(channel))
		if err != nil || card == nil {
			return ce.RemoteIDs{}, err
		}
		return card.ids, nil
	}
	return p.lookup(ctx, channel, r.SellerArticle(channel), true)
}

func (p *CatalogPublisher) Advance(ctx context.Context, ch string, r ce.Request, s ce.Progress) (ce.Result, error) {
	if ch != "wb" && ch != "ozon" {
		return ce.Result{}, errors.New("неизвестная площадка")
	}
	if ch == "ozon" && s.Stage == ce.OzonPlanRead {
		return p.verifyOzonPlan(ctx, r, s)
	}
	if ch == "ozon" && (s.Stage == "" || s.Stage == "check" || s.Stage == "update" || s.Stage == "create") {
		// Old queued saves may predate the editor-side exclusion. Do not
		// change receipts already submitted or any seller gallery baseline.
		r = ozonOutgoingPhotos(r)
		if s.UpdateRequest != nil {
			current := ozonOutgoingPhotos(*s.UpdateRequest)
			s.UpdateRequest = &current
		}
		if s.SitePhotos != nil {
			base := *s.SitePhotos
			base.Before = ce.OzonPhotos(base.Before)
			s.SitePhotos = &base
		}
	}
	if ch == "wb" && (s.Stage == ce.WBTitleWrite || s.Stage == ce.WBTitleRead) {
		return p.wbTitle(ctx, s), nil
	}
	if ch == "wb" && s.Stage == ce.CurrentGalleryCheck {
		return p.checkCurrentWB(ctx, s)
	}
	if ch == "wb" && !p.Mock {
		if warning := wbReceiptPhotoWarning(r, s); warning != "" {
			h := s.UpdateRequest
			if h != nil && h.Action == "updating" && h.Price == nil && h.WBInitialPrice == nil && !h.PackagingOnly && !h.ProcurementMeasurements &&
				!s.Ambiguous && !s.ReapplyPayload && s.IDs.ProductID != "" && h.ExistingID == s.IDs.ProductID &&
				s.IDs.OfferID != "" && h.SellerArticle("wb") == s.IDs.OfferID && s.PhotoCount != nil {
				s.Stage = ce.GalleryConflictStage
			}
			return ce.Result{Progress: s, Status: "needs_attention", Message: warning}, nil
		}
	}
	if ch == "wb" && s.Stage == ce.WBLinkedGalleryReadback {
		return p.verifyLinkedWBGallery(ctx, s)
	}
	if ch == "wb" && (s.Stage == "wb-content-readback" || s.Stage == "update" && s.Ambiguous) {
		return p.verifyWBContent(ctx, s)
	}
	if ch == "wb" && s.Stage == "wb-media-readback" {
		ids, err := p.lookupCatalogTarget(ctx, ch, s.IDs)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if ids.ProductID != s.IDs.ProductID || ids.Gallery == nil || ids.Gallery.Incomplete {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "Wildberries не подтвердил привязку или состав галереи после отправки фото."}, nil
		}
		check := s
		count := len(r.Images)
		check.PhotoWrite, check.PhotoCount = r.Images, &count
		if len(check.WBSubmittedPhotos) == 0 {
			check.WBSubmittedPhotos = r.Images
		}
		matcher := p.galleryMatcher(ch)
		issue, err := publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, check)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if issue != "" || len(r.Images) == 0 {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "После потери ответа Wildberries не подтвердил фотографии созданной карточки."}, nil
		}
		s.Stage, s.Ambiguous = "price", false
		return ce.Result{Progress: s, Status: "queued", ReadyForNextStep: true, Message: "Wildberries подтвердил отправленные фото. Ожидается первичная отправка цены."}, nil
	}
	if ch == "ozon" && s.Stage == ce.OzonModerationReadback {
		if !ce.CanCheckOzonModeration(r, s) {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "Проверьте привязку отклонённой карточки Ozon."}, nil
		}
		return p.verifyOzonModeration(ctx, s)
	}
	if s.Stage == "verify-gallery-on-save" {
		return p.verifyEditorGalleryOnSave(ctx, ch, r, s)
	}
	if s.Stage == "packaging-obsolete" {
		return ce.Result{Progress: s, Status: "synced", Message: "Упаковка изменилась после постановки в очередь"}, nil
	}
	if s.Stage == ce.GalleryConflictStage {
		if ch == "wb" {
			if s.UpdateRequest != nil {
				r = *s.UpdateRequest
			}
			message := wbGalleryRecovery
			if !p.Mock && s.PhotoCount == nil && r.Channel.GalleryBase != nil && s.IDs.ProductID != "" && s.IDs.OfferID != "" {
				live, err := p.lookupCatalogTarget(ctx, ch, s.IDs)
				if err == nil {
					var conflict string
					conflict, err = galleryReplacementConflict(ctx, p.galleryMatcher(ch), r, s, live)
					if conflict != "" {
						message = conflict
					}
				}
				if err != nil {
					message = "Не удалось перечитать галерею Wildberries. Повторите проверку. " + wbGalleryRecovery
				}
			}
			return ce.Result{Progress: s, Status: "needs_attention", Message: message}, nil
		}
		return ce.Result{Progress: s, Status: "needs_attention", Message: "Откройте актуальную галерею площадки и сохраните новый выбор."}, nil
	}
	if s.Stage == "gallery-update-unknown" {
		return ce.Result{Progress: s, Status: "needs_attention", Message: "Площадка не подтвердила сохранение. Проверьте карточку и галерею в кабинете"}, nil
	}
	// Resolve a changed seller article before touching either remote card.
	// Returning after this read lets the worker reserve/check ownership first.
	if r.Action == "resolve" && s.Stage == "" {
		var ids ce.RemoteIDs
		var snapshot *wbCatalogCard
		var e error
		if ch == "wb" && r.Channel.StaleLinkID != "" {
			snapshot, e = p.findLinkedWBCard(ctx, r.Channel.StaleLinkID, r.SellerArticle(ch))
			if snapshot != nil {
				ids = snapshot.ids
			}
		} else {
			ids, e = p.lookup(ctx, ch, r.SellerArticle(ch), true)
		}
		if e != nil {
			return ce.Result{}, e
		}
		if ch == "wb" && r.Channel.StaleLinkID != "" && r.Channel.ExistingID != "" && ids.ProductID != r.Channel.ExistingID {
			return ce.Result{}, errors.New("карточка Wildberries изменилась после проверки; обновите данные перед сохранением")
		}
		if ids.ProductID != "" && ids.ProductID != "0" {
			r.ExistingID = ids.OfferID
			if ch == "wb" {
				r.ExistingID = ids.ProductID
			}
			var hydrated ce.Request
			var found ce.RemoteIDs
			var err error
			if snapshot != nil {
				var fields map[string]any
				if err = json.Unmarshal(snapshot.raw, &fields); err == nil {
					hydrated, found, err = p.hydrateSnapshot(ctx, ch, r, snapshot.ids, fields)
				}
			} else {
				hydrated, found, err = p.hydrateCatalogUpdate(ctx, ch, r)
			}
			if err != nil {
				return ce.Result{}, err
			}
			s.UpdateRequest = &hydrated
			if r.Channel.Gallery != nil {
				s.GalleryBefore = completeEditorGallery(found.Gallery)
			}
			s.IDs = found
			s.Stage = "update"
			s.CreateAttempted = true
			return ce.Result{Progress: s, Status: "queued", ReadyForNextStep: true, Message: "Новая связь проверена. Подготовлено обновление найденной карточки."}, nil
		}
		cat, _ := strconv.ParseInt(r.Channel.Category.ID, 10, 64)
		raw, err := p.Executor.ReadEditorReference(ctx, ch, "attributes", cat, r.Channel.Category.TypeID, 0, "")
		if err != nil {
			return ce.Result{}, err
		}
		var schema struct {
			Result []ce.Attribute `json:"result"`
			Data   []ce.Attribute `json:"data"`
		}
		if err = json.Unmarshal(raw, &schema); err != nil {
			return ce.Result{}, err
		}
		r.Schema = append(schema.Result, schema.Data...)
		r.Action = "creating"
		s.UpdateRequest = &r
		s.Stage = "check"
		return ce.Result{Progress: s, Status: "queued", ReadyForNextStep: true, Message: "Артикул свободен. Подготовлено создание новой карточки."}, nil
	}
	if (r.Action == "resolve" || r.Action == "link" && r.Channel.UpdateLinkedContent) && s.UpdateRequest != nil {
		r = *s.UpdateRequest
	}
	if r.Action == "update" {
		// Ozon import replaces content. Refresh it just before sending, even
		// if the initial read spent a long time in the seasonal queue.
		refresh := ch == "ozon" && r.PackagingOnly && s.Stage == "update" && s.UpdateRequest != nil
		if s.UpdateRequest == nil || refresh {
			card, ids, e := p.readCatalogCard(ctx, ch, r)
			if e != nil {
				return ce.Result{}, e
			}
			if r.PackagingOnly {
				if !seasonCardIdentity(ch, r.ExistingID, ids) || s.IDs.ProductID != "" && s.IDs.ProductID != ids.ProductID || s.IDs.OfferID != "" && s.IDs.OfferID != ids.OfferID {
					return ce.Result{Progress: s, Status: "needs_attention", Message: "Связь с карточкой изменилась. Упаковка не отправлена."}, nil
				}
				if catalogPackagingMatches(cardPackaging(ch, card), r.Packaging, ch) {
					s.IDs = ids
					return ce.Result{Progress: s, Status: "synced", Message: "Габариты и вес уже совпадают с выбранной упаковкой"}, nil
				}
			}
			hydrated, ids, e := p.hydrateSnapshot(ctx, ch, r, ids, card)
			if e != nil {
				return ce.Result{}, e
			}
			if ch == "ozon" && s.OzonSelectPhotos && (ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID || ids.Barcode != s.IDs.Barcode) {
				return ce.Result{Progress: s, Status: "needs_attention", Message: "Связь с карточкой Ozon изменилась. Проверьте артикул и штрихкод."}, nil
			}
			if r.ProcurementMeasurements && !hasProcurementMarketplaceMeasurement(hydrated, ch) {
				return ce.Result{Progress: s, Status: "needs_attention", Message: "В категории площадки не найдено поле для подтверждённого размера растения. Проверьте карточку."}, nil
			}
			if refresh && s.IDs.Barcode != ids.Barcode {
				return ce.Result{Progress: s, Status: "needs_attention", Message: "Штрихкод Ozon изменился. Упаковка не отправлена."}, nil
			}
			s.UpdateRequest = &hydrated
			if r.Channel.Gallery != nil {
				s.GalleryBefore = completeEditorGallery(ids.Gallery)
			}
			s.IDs = ids
			s.Stage = "update"
			s.CreateAttempted = true
			if !refresh {
				return ce.Result{Progress: s, Status: "queued", ReadyForNextStep: true, Message: "Обновляем связанную карточку. Создание новой не требуется."}, nil
			}
		}
		r = *s.UpdateRequest
	}
	if e := validateCatalogRequest(ch, r, p.Mock); e != nil {
		if s.ReapplyPayload {
			s.Stage = "reconcile"
			return ce.Result{Progress: s}, e
		}
		return ce.Result{Progress: ce.Progress{Stage: "check", SitePhotos: s.SitePhotos}}, e
	}
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	ready := func(message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: "queued", ReadyForNextStep: true, Message: message}, nil
	}
	if r.Channel.Mode == "link" {
		ids, e := p.lookup(ctx, ch, strings.TrimSpace(r.Channel.ExistingID), false)
		if e != nil {
			return ce.Result{}, e
		}
		if ids.ProductID == "" || ids.ProductID == "0" {
			return ce.Result{}, errors.New("товар не найден в кабинете продавца")
		}
		// New article searches carry both the seller article and the stable
		// external ID shown by the lookup. Neither may change before Save.
		if r.Channel.Article != nil {
			expectedID := strings.TrimSpace(r.Channel.ExistingID)
			if ch == "ozon" {
				if id, ok := strings.CutPrefix(expectedID, "id:"); ok {
					expectedID = id
				} else {
					expectedID = ""
				}
			} else if _, err := strconv.ParseInt(expectedID, 10, 64); err != nil {
				expectedID = ""
			}
			if ids.OfferID != r.SellerArticle(ch) || expectedID != "" && ids.ProductID != expectedID {
				return ce.Result{}, errors.New("карточка площадки изменилась: проверьте артикул и выберите связь заново")
			}
		}
		s.IDs = ids
		if r.Action == "link" && r.Channel.Article != nil && r.Channel.UpdateLinkedContent {
			r.ExistingID = r.Channel.ExistingID
			hydrated, checked, err := p.hydrateCatalogUpdate(ctx, ch, r)
			if err != nil {
				return ce.Result{}, err
			}
			if checked.ProductID != ids.ProductID || checked.OfferID != ids.OfferID {
				return ce.Result{}, errors.New("карточка изменилась во время проверки связи")
			}
			if r.Channel.Gallery != nil {
				s.GalleryBefore = completeEditorGallery(checked.Gallery)
			}
			s.UpdateRequest, s.Stage, s.CreateAttempted = &hydrated, "update", true
			s.SitePhotos = &ce.SitePhotoBaseline{Before: r.Images, Unmanaged: r.Images}
			return ready("Связь проверена. Подготовлено обновление заполненных полей.")
		}
		return result("linked", "Товар найден и связан. Данные площадки не изменялись.")
	}
	if s.Stage == "" {
		s.Stage = "check"
	}
	if ch == "wb" && r.Action == "updating" && (s.Stage == "price" || s.Stage == "price-readback") {
		ids, err := p.lookupCatalogTarget(ctx, ch, s.IDs)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if ids.ProductID != s.IDs.ProductID || ids.OfferID != r.SellerArticle(ch) {
			return result("needs_attention", "Связь WB изменилась. Цена не отправлялась")
		}
		matcher := p.galleryMatcher("wb")
		legacyPhotoWrite := !s.WBPhotoMatching && s.PhotoCount != nil && s.SitePhotos != nil
		check := s
		if legacyPhotoWrite {
			count := len(ids.Gallery.Photos)
			check.PhotoCount = &count
		}
		var issue string
		if ids.Gallery == nil || ids.Gallery.Incomplete && s.PhotoCount != nil {
			issue = "Wildberries пока возвращает неполную галерею"
		} else {
			issue, _ = publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, check)
		}
		if issue != "" {
			s.Checks++
			if s.Checks > 90 {
				return result("needs_attention", issue+". Проверьте галерею в кабинете Wildberries.")
			}
			return result("queued", issue+". Цена и скидка не менялись.")
		}
		if legacyPhotoWrite {
			// An earlier worker may have appended the right photos but missed
			// copies with WB's black bars. Reconcile once against a fresh list.
			changes, err := matcher.delta(ctx, ids.Gallery.Photos, s.SitePhotos, r.Images)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			if len(changes.Added) != 0 {
				return result("needs_attention", "Wildberries не подтвердил загрузку фотографий. Проверьте галерею в кабинете")
			}
			if len(changes.Removed) > 0 {
				s.Stage = "media"
				s.Checks = 0
				return result("queued", "Найдены прежние снимки сайта с полями Wildberries. Подготавливаем их удаление")
			}
			s.PhotoCount = check.PhotoCount
			s.WBPhotoMatching = true
		}
		return result("synced", "Контент WB обновлён. Цена и скидка сохранены; изменения цен подтверждаются отдельно")
	}
	switch s.Stage {
	case "check", "reconcile":
		var ids ce.RemoteIDs
		var e error
		if ch == "wb" && r.Action == "updating" && s.Stage == "reconcile" {
			ids, e = p.lookupCatalogTarget(ctx, ch, s.IDs)
			if e == nil && (ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID) {
				return result("needs_attention", "Wildberries вернул другую карточку при проверке обновления.")
			}
		} else {
			ids, e = p.lookupResolution(ctx, ch, r)
		}
		if e != nil {
			return ce.Result{}, e
		}
		if ids.ProductID != "" && ids.ProductID != "0" {
			if !s.CreateAttempted {
				if ch == "wb" && r.Channel.StaleLinkID != "" && s.Stage == "check" {
					return ce.Result{Progress: ce.Progress{SitePhotos: s.SitePhotos}, Status: "queued", Message: "Карточка появилась на Wildberries. Проверяем её перед обновлением."}, nil
				}
				return ce.Result{}, errors.New("этот артикул уже существует на площадке; выберите «Уже есть»")
			}
			if ids.Barcode != r.Barcode {
				return ce.Result{}, errors.New("артикул найден, но штрихкод не совпадает; нужна проверка связи")
			}
			expectedDocumentFlag := s.WBSubmittedDocumentFlag
			if expectedDocumentFlag == nil {
				expectedDocumentFlag = r.Channel.ExcludeDocuments
			}
			if ch == "wb" && !wbDocumentFlagMatches(expectedDocumentFlag, ids.WBExcludeDocuments) {
				if err := p.wbCardErrors(ctx, ids.OfferID); err != nil {
					return ce.Result{Progress: s}, err
				}
				s.Checks++
				if s.Checks > 90 {
					return result("needs_attention", "Wildberries не подтвердил признак «Документы не требуются». Проверьте карточку.")
				}
				return result("queued", "Ожидаем подтверждения признака «Документы не требуются» от Wildberries.")
			}
			if s.ReapplyPayload && s.IDs.ProductID != "" && ids.ProductID != s.IDs.ProductID {
				return ce.Result{}, errors.New("идентификатор ранее созданной карточки изменился; нужна проверка связи")
			}
			s.IDs = ids
			if ch == "ozon" && s.ReapplyPayload {
				s.Stage = "update"
				s.Ambiguous = false
				return ready("Созданная этой попыткой карточка проверена. Отправим исправленные данные.")
			} else if ch == "wb" {
				if r.PackagingOnly {
					s.Stage = "packaging-readback"
					return result("queued", "Проверяем габариты упаковки Wildberries.")
				} else if r.ProcurementMeasurements {
					s.Stage = "measurements-readback"
					return result("queued", "Проверяем размеры растения в карточке Wildberries.")
				}
				if r.Channel.Gallery != nil && r.Action != "updating" {
					empty := []string{}
					s.GalleryBefore = &empty
				}
				s.Stage = "media"
				if r.PreserveChannelGallery {
					s.Stage = "price"
				} else if r.Action == "updating" && s.SitePhotos != nil && r.Channel.Gallery == nil {
					removed, added := catalogSitePhotoDelta(s.SitePhotos, r.Images)
					if len(removed) == 0 && len(added) == 0 {
						s.Stage = "price"
					}
				}
			} else {
				s.Stage = "ozon-readback"
			}
			return ready("Карточка найдена. Проверяем результат.")
		}
		if s.Stage == "reconcile" || s.ReapplyPayload {
			s.Stage = "reconcile"
			s.Checks++
			if s.Checks > 90 {
				return result("needs_attention", "Площадка не подтвердила создание. Повторная отправка заблокирована во избежание дубля; проверьте кабинет.")
			}
			if ch == "wb" {
				subjectID, _ := strconv.ParseInt(r.Channel.Category.ID, 10, 64)
				if e := p.wbCardErrorsSince(ctx, r.SellerArticle(ch), subjectID, s.WBSubmittedAt); e != nil {
					return ce.Result{}, e
				}
			}
			return result("queued", "Ожидаем появления карточки на площадке.")
		}
		s.Stage = "create"
		return ready("Проверка пройдена. Карточка ожидает отправки.")
	case "create", "update":
		updating := s.Stage == "update"
		ownedUncreatedUpdate := false
		var live ce.RemoteIDs
		var wbSnapshot *wbCatalogCard
		if !updating {
			// A save and the previous check can be separated by a lease or by
			// minutes of queueing. In particular Ozon import is also an upsert.
			ids, err := p.lookupResolution(ctx, ch, r)
			if err != nil || ids.ProductID != "" {
				s.Stage, s.CreateAttempted = "check", false
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				if ch == "wb" && r.Channel.StaleLinkID != "" {
					return ce.Result{Progress: ce.Progress{SitePhotos: s.SitePhotos}, Status: "queued", Message: "Карточка появилась на Wildberries. Проверяем её перед обновлением."}, nil
				}
				return result("failed", "Артикул уже появился на площадке. Проверьте найденную карточку перед привязкой.")
			}
		}
		if updating {
			var ids ce.RemoteIDs
			var e error
			if ch == "wb" {
				wbSnapshot, e = p.findLinkedWBCard(ctx, s.IDs.ProductID, s.IDs.OfferID)
				if e == nil && wbSnapshot == nil {
					return ce.Result{Progress: s}, errors.New("Wildberries не подтвердил сохранённую карточку. Повторите проверку связи.")
				}
				if wbSnapshot != nil {
					ids = wbSnapshot.ids
				}
			} else {
				ids, e = p.lookupCatalogTarget(ctx, ch, s.IDs)
			}
			if e != nil {
				return ce.Result{}, e
			}
			conflict, checkErr := galleryReplacementConflict(ctx, p.galleryMatcher(ch), r, s, ids)
			if checkErr != nil {
				return ce.Result{Progress: s}, checkErr
			}
			if conflict != "" {
				s.Stage = ce.GalleryConflictStage
				return result("needs_attention", conflict)
			}
			if ids.ProductID != s.IDs.ProductID || ids.OfferID != r.SellerArticle(ch) {
				return ce.Result{}, errors.New("связанный товар изменился; артикул созданной карточки менять нельзя")
			}
			if ch == "ozon" && s.OzonSelectPhotos && (s.IDs.Barcode == "" || ids.Barcode != s.IDs.Barcode || r.Barcode != ids.Barcode) {
				return result("needs_attention", "Ozon не подтвердил штрихкод связанной карточки. Обновление не отправлено.")
			}
			if ch == "wb" && s.IDs.Barcode != "" && ids.Barcode != s.IDs.Barcode {
				return ce.Result{Progress: s}, errors.New("штрихкод связанной карточки Wildberries изменился; проверьте привязку")
			}
			if s.ReapplyPayload && (r.Barcode == "" || ids.Barcode != r.Barcode) {
				return ce.Result{}, errors.New("штрихкод ранее созданной карточки не подтверждён; нужна явная проверка связи")
			}
			// A positively identified rejected creation may not have a price-list
			// record yet. Its corrected initial import retains the creation intent.
			// Published cards and unknown vendor states must preserve live prices.
			creationRetry := s.ReapplyPayload && s.CreateAttempted && s.TaskID > 0 && r.Action == "create" && r.Channel.Mode == "create"
			trustedLink := r.Action == "updating" && r.ExistingID != "" && s.UpdateRequest != nil && ids.Barcode == s.IDs.Barcode
			live = ids
			ownedUncreatedUpdate = ch == "ozon" && ids.IsCreated != nil && !*ids.IsCreated && (creationRetry || trustedLink)
		}
		s.CreateAttempted = true
		if ch == "ozon" {
			if updating && !ownedUncreatedUpdate {
				if live.Gallery.Incomplete {
					return result("needs_attention", "Ozon не вернул полный список фотографий. Галерею нужно проверить")
				}
				if len(live.Gallery.Photos) >= ozonCatalogPhotoLimit && (r.Channel.Gallery == nil || r.PreserveChannelGallery) &&
					!s.ReapplyPayload && !s.Ambiguous && r.Action == "updating" && r.Price == nil && !r.ProcurementMeasurements && !r.PackagingOnly {
					checked, send, err := p.checkFullOzonGallery(ctx, r, s, live)
					if err != nil || !send {
						return checked, err
					}
					r.Images = live.Gallery.Photos
					count := len(r.Images)
					s.OzonSelectPhotos, s.PhotoCount, s.PhotoWrite = true, &count, r.Images
				} else if r.ProcurementMeasurements || r.PackagingOnly || r.PreserveChannelGallery {
					r.Images = live.Gallery.Photos
				} else if r.Channel.Gallery == nil {
					matcher := p.galleryMatcher("ozon")
					changes, err := matcher.delta(ctx, live.Gallery.Photos, s.SitePhotos, r.Images)
					if err != nil {
						return ce.Result{Progress: s}, err
					}
					photos := live.Gallery.Photos
					r.Images = changes.apply(photos)
					toVerify := changes.Added
					if s.OzonSelectPhotos || len(r.Images) > ozonCatalogPhotoLimit {
						r.Images, s.OzonOmittedPhotos, err = matcher.fillOzonGallery(ctx, live.Gallery, changes.Added)
						if err != nil {
							return ce.Result{Progress: s}, err
						}
						s.OzonSelectPhotos = true
						toVerify = r.Images
					}
					if len(toVerify)+len(changes.Removed) > 0 {
						count := len(r.Images)
						s.PhotoCount, s.PhotoWrite = &count, toVerify
					}
				}
			}
			if r.Channel.Gallery != nil && !r.PreserveChannelGallery {
				count := len(r.Images)
				s.PhotoCount, s.PhotoWrite = &count, r.Images
			}
			body, e := BuildOzonCard(r, p.Mock)
			if e != nil {
				if s.ReapplyPayload {
					s.Stage = "reconcile"
					return ce.Result{Progress: s}, e
				}
				return ce.Result{Progress: ce.Progress{Stage: "check", SitePhotos: s.SitePhotos}}, e
			}
			if updating && !ownedUncreatedUpdate {
				price, oldPrice, err := p.Executor.readEditorOzonPrice(ctx, s.IDs.OfferID)
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				item := body["items"].([]any)[0].(map[string]any)
				item["price"] = strconv.FormatFloat(price, 'f', 2, 64)
				item["old_price"] = strconv.FormatFloat(oldPrice, 'f', 2, 64)
			}
			var out struct {
				Result struct {
					TaskID int64 `json:"task_id"`
				} `json:"result"`
			}
			e = p.write(ctx, ch, "/v3/product/import", body, &out)
			if e != nil {
				if ambiguousCatalogError(e) {
					s.Stage = "reconcile"
					if r.PackagingOnly {
						s.Stage = "packaging-readback"
					} else if r.ProcurementMeasurements {
						s.Stage = "measurements-readback"
					} else if updating {
						s.Stage = "gallery-update-unknown"
						if s.ReapplyPayload {
							s.Stage = "ozon-reapply-unknown"
						}
					}
					s.Ambiguous = true
					return result("queued", "Ozon не подтвердил запись. Проверяем результат отправки.")
				}
				if s.ReapplyPayload {
					s.Stage = "reconcile"
				} else {
					s.CreateAttempted = false
					s.Stage = "check"
				}
				return ce.Result{Progress: s}, e
			}
			if out.Result.TaskID <= 0 {
				s.Stage = "reconcile"
				if r.PackagingOnly {
					s.Stage = "packaging-readback"
				} else if r.ProcurementMeasurements {
					s.Stage = "measurements-readback"
				} else if updating {
					s.Stage = "gallery-update-unknown"
					if s.ReapplyPayload {
						s.Stage = "ozon-reapply-unknown"
					}
				}
				s.Ambiguous = true
				return result("queued", "Нет номера задания Ozon; проверяем товар по артикулу.")
			}
			s.TaskID = out.Result.TaskID
			s.Stage = "ozon-poll"
		} else {
			body, e := buildWBCard(r, p.Mock, !updating)
			if e != nil {
				return ce.Result{Progress: ce.Progress{Stage: "check", SitePhotos: s.SitePhotos}}, e
			}
			var out struct {
				Error     bool   `json:"error"`
				ErrorText string `json:"errorText"`
			}
			endpoint := "/content/v2/cards/upload"
			var requestBody any = body
			if updating {
				updated, err := buildWBUpdate(wbSnapshot.raw, body, r.PackagingOnly, wbClearedTNVED(r)...)
				if err != nil {
					return ce.Result{}, err
				}
				requestBody = updated
				endpoint = "/content/v2/cards/update"
			} else {
				// Older receipts did not send a default declaration. Only verify
				// the default for a creation whose payload actually contained it.
				variant := body[0]["variants"].([]any)[0].(map[string]any)
				if docs, ok := variant["documents"].(map[string]any); ok {
					flag := docs["excludeDocuments"].(bool)
					s.WBSubmittedDocumentFlag = &flag
				}
			}
			if !updating && s.WBSubmittedAt == nil {
				now := time.Now().UTC()
				s.WBSubmittedAt = &now
			}
			e = p.write(ctx, ch, endpoint, requestBody, &out)
			if e != nil {
				if ambiguousCatalogError(e) {
					s.Stage = "reconcile"
					if r.PackagingOnly {
						s.Stage = "packaging-readback"
					} else if r.ProcurementMeasurements {
						s.Stage = "measurements-readback"
					} else if updating {
						s.Stage = "wb-content-readback"
					}
					s.Ambiguous = true
					return result("queued", "Wildberries не подтвердил запись карточки. Проверяем ответ по артикулу.")
				}
				return ce.Result{Progress: ce.Progress{Stage: "check", SitePhotos: s.SitePhotos}}, e
			}
			if out.Error {
				return ce.Result{Progress: ce.Progress{Stage: "check", SitePhotos: s.SitePhotos}}, errors.New(safeRemoteMessage(out.ErrorText))
			}
			s.Stage = "reconcile"
			if r.PackagingOnly {
				s.Stage = "packaging-readback"
			} else if r.ProcurementMeasurements {
				s.Stage = "measurements-readback"
			}
		}
		return result("queued", "Данные отправлены. Площадка обрабатывает карточку.")
	case "ozon-poll", "ozon-check-rejected", ce.OzonImportSkipped:
		var out struct {
			Result struct {
				Items []struct {
					Offer     string `json:"offer_id"`
					ProductID int64  `json:"product_id"`
					Status    string `json:"status"`
					Errors    []struct {
						Code        string `json:"code"`
						Message     string `json:"message"`
						Description string `json:"description"`
						Level       string `json:"level"`
					} `json:"errors"`
				} `json:"items"`
			} `json:"result"`
		}
		if e := p.read(ctx, ch, "/v1/product/import/info", map[string]any{"task_id": s.TaskID}, &out); e != nil {
			var remote *remoteError
			if errors.As(e, &remote) && remote.Status == 404 && strings.Contains(remote.Message, "task not found") && s.TaskID > 0 &&
				(s.Stage == "ozon-poll" || s.Stage == "ozon-check-rejected" || s.Stage == ce.OzonImportSkipped) && s.UpdateRequest != nil && r.Action == "updating" &&
				!s.ReapplyPayload && !r.PackagingOnly && !r.ProcurementMeasurements && r.Price == nil && s.IDs.ProductID != "" && s.IDs.OfferID != "" && r.ExistingID == s.IDs.OfferID && r.SellerArticle(ch) == s.IDs.OfferID && (s.IDs.IsCreated == nil || *s.IDs.IsCreated) {
				// A known skipped task keeps its shared-description policy
				// even after Ozon expires the original task number.
				if s.Stage != ce.OzonImportSkipped {
					s.Stage = "verify-gallery-on-save"
				}
				return p.verifyEditorGalleryOnSave(ctx, ch, r, s)
			}
			return ce.Result{Progress: s}, e
		}
		canVerifyLinkedUpdate := (s.Stage == "ozon-poll" || s.Stage == ce.OzonImportSkipped) && r.Action == "updating" && s.UpdateRequest != nil &&
			(s.IDs.IsCreated == nil || *s.IDs.IsCreated) &&
			!s.ReapplyPayload && !r.PackagingOnly && !r.ProcurementMeasurements && r.Price == nil
		taskReported := false
		for _, v := range out.Result.Items {
			if v.Offer != r.SellerArticle(ch) {
				continue
			}
			taskReported = true
			for _, e := range v.Errors {
				if e.Level != "warning" {
					return ozonImportRejected(r, s, fmt.Errorf("Ozon: %s: %s", e.Code, safeRemoteMessage(firstNonEmpty(e.Description, e.Message))))
				}
			}
			if v.Status == "failed" {
				return ozonImportRejected(r, s, errors.New("Ozon отклонил импорт"))
			}
			if v.Status == "skipped" {
				if canVerifyLinkedUpdate && v.ProductID > 0 && strconv.FormatInt(v.ProductID, 10) == s.IDs.ProductID {
					s.Stage = ce.OzonImportSkipped
					return p.verifyEditorGalleryOnSave(ctx, ch, r, s)
				}
				return result("needs_attention", fmt.Sprintf("Ozon пропустил импорт №%d. Проверьте связь и данные карточки.", s.TaskID))
			}
			if v.Status == "imported" && v.ProductID > 0 {
				s.IDs.ProductID = strconv.FormatInt(v.ProductID, 10)
				s.IDs.OfferID = v.Offer
				s.Stage = "ozon-readback"
				if r.PackagingOnly {
					s.Stage = "packaging-readback"
				} else if r.ProcurementMeasurements {
					s.Stage = "measurements-readback"
				}
				return ready("Ozon импортировал карточку. Проверяем данные и модерацию.")
			}
		}
		s.Checks++
		if s.Checks > ce.OzonImportPollLimit {
			if !taskReported && canVerifyLinkedUpdate {
				// For an existing card the live content can confirm the result
				// even when Ozon no longer reports the import task.
				return p.verifyEditorGalleryOnSave(ctx, ch, r, s)
			}
			return result("needs_attention", fmt.Sprintf("Ozon ещё не подтвердил задание №%d по артикулу %s после %d проверок.", s.TaskID, r.SellerArticle(ch), s.Checks))
		}
		return result("queued", "Ожидаем результат задания Ozon.")
	case "packaging-readback":
		current := ce.Request{ExistingID: r.ExistingID, WBPrice: r.WBPrice, OzonPrice: r.OzonPrice}
		if ch == "wb" {
			current.Channel.Article = &s.IDs.OfferID
		}
		actual, ids, err := p.hydrateCatalogUpdate(ctx, ch, current)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID {
			return result("needs_attention", "Габариты упаковки не подтверждены: связь с карточкой изменилась")
		}
		if catalogPackagingMatches(actual.Packaging, r.Packaging, ch) {
			return result("synced", "Габариты выбранной упаковки обновлены")
		}
		s.Checks++
		if s.Checks >= 10 {
			return result("needs_attention", "Площадка не подтвердила габариты выбранной упаковки")
		}
		return result("queued", "Ожидаем подтверждения габаритов упаковки")
	case "measurements-readback":
		return p.verifyProcurementMarketplaceMeasurements(ctx, ch, r, s)
	case "ozon-reapply-unknown":
		// No task receipt means the corrected import may already be in flight.
		// Read ownership again, but do not claim its content was applied or
		// blindly repeat an import based only on the existence of an old card.
		ids, err := p.lookup(ctx, ch, r.SellerArticle(ch), true)
		if err != nil {
			return ce.Result{}, err
		}
		if ids.ProductID != s.IDs.ProductID || ids.Barcode != r.Barcode || r.Barcode == "" {
			return result("needs_attention", "Результат обновления и связь карточки не подтверждены. Проверьте кабинет Ozon; повтор не отправлен.")
		}
		return result("needs_attention", "Карточка найдена, но результат исправленного импорта неизвестен. Проверьте задание Ozon; повтор не отправлен.")
	case "ozon-readback":
		ids, e := p.lookup(ctx, ch, r.SellerArticle(ch), true)
		if e != nil {
			return ce.Result{}, e
		}
		if ids.ProductID == "" {
			return result("queued", "Ожидаем синхронизацию карточки Ozon.")
		}
		if s.ReapplyPayload && (ids.ProductID != s.IDs.ProductID || r.Barcode == "" || ids.Barcode != r.Barcode) ||
			(r.Channel.Gallery != nil || s.OzonSelectPhotos) && s.IDs.ProductID != "" && ids.ProductID != s.IDs.ProductID {
			return result("needs_attention", "Ozon не подтвердил идентификаторы обновлённой карточки. Проверьте связь; повтор не отправлен.")
		}
		s.IDs = ids
		issue, err := publicationPhotoIssue(ctx, p.galleryMatcher(ch), r, ids.Gallery.Photos, s)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if ids.ImageCount == 0 || issue != "" || ids.Gallery.Incomplete && s.PhotoCount != nil || s.OzonSelectPhotos && ids.Gallery.PrimaryPhoto == "" {
			s.Checks++
			if s.Checks > 90 {
				return result("needs_attention", "Ozon создал карточку, но не подтвердил фотографии. Проверьте кабинет.")
			}
			return result("queued", "Ozon обрабатывает фотографии карточки.")
		}
		if r.Action == "updating" {
			if s.OzonOmittedPhotos > 0 {
				return result("synced", fmt.Sprintf("Ozon подтвердил обновление. Сохранены обложка и прежние фото. Не поместилось новых фото — %d из-за лимита 15.", s.OzonOmittedPhotos))
			}
			return result("synced", "Данные связанной карточки Ozon обновлены")
		}
		message := "Карточка создана в Ozon. Допуск к продаже зависит от проверки площадки."
		if ids.RemoteStatus != "" {
			message = "Карточка создана. Статус Ozon: " + safeRemoteMessage(ids.RemoteStatus)
		}
		return result("created", message)
	case "media":
		if r.PreserveChannelGallery {
			s.Stage = "price"
			return ready("Сохраняем текущую галерею Wildberries.")
		}
		id, _ := strconv.ParseInt(s.IDs.ProductID, 10, 64)
		media := r.Images
		var remotePhotos []string
		var videoURL string
		if r.Action == "updating" || r.Channel.Gallery != nil {
			live, err := p.lookupCatalogTarget(ctx, ch, s.IDs)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			if live.ProductID != s.IDs.ProductID || live.OfferID != s.IDs.OfferID || live.Gallery == nil || live.Gallery.Incomplete {
				return result("needs_attention", "Wildberries не подтвердил связь или полный список фотографий")
			}
			conflict, checkErr := galleryReplacementConflict(ctx, p.galleryMatcher(ch), r, s, live)
			if checkErr != nil {
				return ce.Result{Progress: s}, checkErr
			}
			if conflict != "" {
				s.Stage = ce.GalleryConflictStage
				return result("needs_attention", conflict)
			}
			remotePhotos = live.Gallery.Photos
			if r.Action == "updating" && r.Channel.Gallery != nil && len(r.Images) > 0 && len(remotePhotos) == len(r.Images) && missingWBOriginal(r.Images, r.Channel.GalleryBase) == "" {
				issue, err := orderedPhotoIssue(ctx, p.galleryMatcher(ch), r.Images, remotePhotos)
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				if issue == "" {
					s.IDs = live
					return result("synced", "Wildberries подтвердил фотографии и обложку без замены галереи")
				}
			}
			if r.Channel.Gallery != nil {
				s.PhotoWrite = r.Images
			} else {
				matcher := p.galleryMatcher("wb")
				changes, err := matcher.delta(ctx, live.Gallery.Photos, s.SitePhotos, r.Images)
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				if len(changes.Removed)+len(changes.Added) == 0 {
					return result("synced", "Контент Wildberries обновлён. Состав фотографий на площадке сохранён")
				}
				media = changes.apply(live.Gallery.Photos)
				s.PhotoWrite = slices.Clone(changes.Added)
				if len(media) > 30 && len(live.Gallery.Photos) > 0 {
					media, _, err = matcher.appendAvailable(ctx, live.Gallery.Photos, changes.Added, 30)
					if err != nil {
						return ce.Result{Progress: s}, err
					}
					if len(media) == len(live.Gallery.Photos) {
						return result("synced", "Контент Wildberries обновлён. Галерея сохранена, свободных мест для новых фото нет.")
					}
					s.PhotoWrite = slices.Clone(media[len(live.Gallery.Photos):])
				}
			}
			if err := validateCatalogPhotos(ch, media, p.Mock); err != nil {
				return ce.Result{Progress: s}, err
			}
			count := len(media)
			s.PhotoCount = &count
			s.WBPhotoMatching = true
			if live.Gallery.Video != "" {
				video, err := url.Parse(live.Gallery.Video)
				if err != nil || video.Scheme != "https" || !(strings.HasSuffix(strings.ToLower(video.Path), ".mp4") || strings.HasSuffix(strings.ToLower(video.Path), ".mov")) {
					return result("needs_attention", ce.WBVideoProtected)
				}
				videoURL = live.Gallery.Video
			}
		}
		prepared, err := p.prepareWBSubmittedPhotos(ctx, media, remotePhotos, &s)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if prepared {
			return ready("Исходные фотографии для Wildberries сохранены. Отправляем галерею.")
		}
		media = slices.Clone(s.WBSubmittedPhotos)
		if videoURL != "" {
			media = append(media, videoURL)
		}

		var out struct {
			Error     bool   `json:"error"`
			ErrorText string `json:"errorText"`
		}
		if e := p.write(ctx, ch, "/content/v3/media/save", map[string]any{"nmId": id, "data": media}, &out); e != nil {
			if r.Action != "updating" && ambiguousCatalogError(e) {
				s.Stage, s.Ambiguous = "wb-media-readback", true
				return result("queued", "Ответ Wildberries на отправку фото потерян. Проверяем галерею.")
			}
			if r.Action == "updating" && ambiguousCatalogError(e) {
				s.Stage, s.Ambiguous = "gallery-update-unknown", true
				return result("needs_attention", "Wildberries не подтвердил запись фотографий. Проверьте галерею в кабинете")
			}
			return ce.Result{Progress: s}, e
		}
		if out.Error {
			return ce.Result{}, errors.New(safeRemoteMessage(out.ErrorText))
		}
		s.Stage = "price"
		if r.Action == "updating" {
			return result("queued", "Изменения фотографий отправлены в Wildberries. Проверяем результат")
		}
		return result("queued", "Фото отправлены в Wildberries. Устанавливаем цену.")
	case "price", "price-readback":
		price, e := catalogPrice(r.WBPrice)
		if e != nil {
			return ce.Result{}, e
		}
		base, discount := int64(math.Ceil(price)), int64(0)
		if r.WBInitialPrice != nil {
			base, discount = r.WBInitialPrice.BaseRubles, r.WBInitialPrice.Discount
		}
		if s.Stage == "price" {
			id, err := strconv.ParseInt(s.IDs.ProductID, 10, 64)
			if err != nil || id <= 0 {
				return ce.Result{}, errors.New("для установки цены Wildberries нужен числовой nmID")
			}
			var out struct {
				Error     bool   `json:"error"`
				ErrorText string `json:"errorText"`
			}
			if e = p.Executor.request(ctx, http.MethodPost, p.Executor.wbBase+"/api/v2/upload/task", map[string]any{"data": []any{map[string]any{"nmID": id, "price": base, "discount": discount}}}, map[string]string{"Authorization": p.Executor.wbToken}, &out); e != nil {
				if ambiguousCatalogError(e) {
					s.Stage, s.Ambiguous = "price-readback", true
					return result("queued", "Ответ Wildberries на загрузку цены потерян. Проверяем цену в карточке.")
				}
				var remote *remoteError
				if !errors.As(e, &remote) || remote.Status != http.StatusBadRequest || json.Unmarshal([]byte(remote.Message), &out) != nil || !out.Error {
					return ce.Result{}, e
				}
			}
			if out.Error {
				if !strings.EqualFold(strings.TrimSpace(out.ErrorText), "Specified prices and discounts are already set") {
					if e != nil {
						return ce.Result{}, e
					}
					return ce.Result{}, errors.New(safeRemoteMessage(out.ErrorText))
				}
				s.Stage = "price-readback"
				return result("queued", "Wildberries сообщает, что цена и скидка уже установлены. Сверяем их в карточке.")
			}
			s.Stage = "price-readback"
			return result("queued", "Цена отправлена. Проверяем её применение.")
		}
		confirmed, err := p.Executor.verifyWBPriceTuple(ctx, s.IDs.ProductID, base, discount)
		if err != nil {
			return ce.Result{}, err
		}
		if confirmed {
			ids, err := p.lookup(ctx, ch, r.SellerArticle(ch), true)
			if err != nil {
				return ce.Result{}, err
			}
			if ids.ProductID != s.IDs.ProductID {
				return result("needs_attention", "Артикул на Wildberries указывает на другую карточку после проверки цены.")
			}
			if r.Channel.Gallery != nil || len(s.WBSubmittedPhotos) > 0 {
				matcher := p.galleryMatcher(ch)
				if ids.Gallery == nil || ids.Gallery.Incomplete {
					return result("needs_attention", "Wildberries не вернул полную галерею.")
				}
				issue, err := publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, s)
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				if issue != "" {
					s.Checks++
					if s.Checks > 90 {
						return result("needs_attention", issue)
					}
					return result("queued", issue)
				}
			}
			if ids.ImageCount < len(r.Images) {
				s.Checks++
				if s.Checks > 90 {
					return result("needs_attention", "WB создал карточку и применил цену, но не подтвердил все фотографии.")
				}
				return result("queued", "Ожидаем обработки фотографий Wildberries.")
			}
			s.IDs = ids
			return result("created", "Карточка Wildberries создана, фото отправлены, цена подтверждена. Допуск к продаже проверяется площадкой.")
		}
		s.Checks++
		if s.Checks > 90 {
			return result("needs_attention", "Карточка создана, но WB пока не подтвердил цену. Проверьте кабинет.")
		}
		return result("queued", "Ожидаем применения цены Wildberries.")
	}
	return ce.Result{}, errors.New("неизвестный этап публикации")
}
func ambiguousCatalogError(err error) bool {
	var remote *remoteError
	return !errors.As(err, &remote) || remote.Status >= 500
}
func (p *CatalogPublisher) wbCardErrors(ctx context.Context, article string) error {
	return p.wbCardErrorsSince(ctx, article, 0, nil)
}

func (p *CatalogPublisher) wbCardErrorsSince(ctx context.Context, article string, subjectID int64, submittedAt *time.Time) error {
	cursor := map[string]any{"limit": 100}
	for page := 0; page < 100; page++ {
		var out struct {
			Data json.RawMessage `json:"data"`
		}
		if e := p.read(ctx, "wb", "/content/v2/cards/error/list", map[string]any{"cursor": cursor, "order": map[string]any{"ascending": false}}, &out); e != nil {
			return e
		}
		// Current API returns batches; retain support for older array responses.
		var batches struct {
			Items []struct {
				Errors    map[string][]string `json:"errors"`
				UpdatedAt time.Time           `json:"updatedAt"`
				Subjects  map[string]struct {
					ID int64 `json:"id"`
				} `json:"subjects"`
			} `json:"items"`
			Cursor struct {
				Next      bool   `json:"next"`
				UpdatedAt string `json:"updatedAt"`
				BatchUUID string `json:"batchUUID"`
			} `json:"cursor"`
		}
		if json.Unmarshal(out.Data, &batches) == nil {
			for _, batch := range batches.Items {
				if submittedAt != nil && (batch.UpdatedAt.IsZero() || batch.UpdatedAt.Before(submittedAt.Truncate(time.Second))) {
					continue
				}
				if remoteSubject := batch.Subjects[article].ID; subjectID != 0 && remoteSubject != 0 && remoteSubject != subjectID {
					continue
				}
				if messages := batch.Errors[article]; len(messages) > 0 {
					return fmt.Errorf("Wildberries: %s", safeRemoteMessage(strings.Join(messages, "; ")))
				}
			}
			if !batches.Cursor.Next {
				return nil
			}
			if batches.Cursor.UpdatedAt == "" || batches.Cursor.BatchUUID == "" {
				return errors.New("WB не вернул курсор ошибок")
			}
			cursor = map[string]any{"limit": 100, "updatedAt": batches.Cursor.UpdatedAt, "batchUUID": batches.Cursor.BatchUUID}
			continue
		}
		var old []struct {
			VendorCode string   `json:"vendorCode"`
			Errors     []string `json:"errors"`
		}
		if e := json.Unmarshal(out.Data, &old); e != nil {
			return e
		}
		// A legacy error list has no timestamps to associate with a new upload.
		if submittedAt != nil {
			return nil
		}
		for _, v := range old {
			if v.VendorCode == article {
				return fmt.Errorf("Wildberries: %s", safeRemoteMessage(strings.Join(v.Errors, "; ")))
			}
		}
		return nil
	}
	return errors.New("слишком много страниц ошибок WB; повторите проверку позже")
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// LookupEditorCard only performs seller-owned catalogue reads.
func (e *MarketplaceExecutor) LookupEditorCard(ctx context.Context, channel, identifier string) (ce.RemoteIDs, error) {
	if channel != "ozon" && channel != "wb" {
		return ce.RemoteIDs{}, errors.New("неизвестная площадка")
	}
	return (&CatalogPublisher{Executor: e}).lookup(ctx, channel, strings.TrimSpace(identifier), false)
}

func catalogPackagingMatches(actual, desired ce.Packaging, channel string) bool {
	scale := 1.0
	weight := desired.Weight
	if channel == "ozon" {
		scale = 10
		weight = math.Ceil(weight)
	}
	for _, size := range [][2]float64{{actual.Length, desired.Length}, {actual.Width, desired.Width}, {actual.Height, desired.Height}} {
		if math.Abs(size[0]-math.Ceil(size[1]*scale)/scale) > .001 {
			return false
		}
	}
	return math.Abs(actual.Weight-weight) <= .001
}

func wbClearedTNVED(r ce.Request) []int64 {
	if r.Channel.TNVED == nil || strings.TrimSpace(*r.Channel.TNVED) != "" {
		return nil
	}
	var ids []int64
	for _, a := range r.Schema {
		if a.Role("wb") == "tnved" && !a.Mandatory() {
			ids = append(ids, a.Key())
		}
	}
	return ids
}

func buildWBUpdate(snapshot json.RawMessage, created []map[string]any, packagingOnly bool, cleared ...int64) ([]map[string]any, error) {
	var card map[string]any
	if err := json.Unmarshal(snapshot, &card); err != nil {
		return nil, err
	}
	desired := created[0]["variants"].([]any)[0].(map[string]any)
	var selected map[string]any
	if !packagingOnly {
		selected, _ = desired["documents"].(map[string]any)
	}
	update, err := wbContentBase(card, selected)
	if err != nil {
		return nil, err
	}
	if packagingOnly {
		update["dimensions"] = desired["dimensions"]
		return []map[string]any{update}, nil
	}
	for _, key := range []string{"vendorCode", "title", "description", "brand", "dimensions"} {
		update[key] = desired[key]
	}
	attrs := map[int64]map[string]any{}
	if old, ok := card["characteristics"].([]any); ok {
		for _, item := range old {
			if attr, ok := item.(map[string]any); ok {
				if n, ok := attr["id"].(float64); ok {
					attrs[int64(n)] = attr
				}
			}
		}
	}
	for _, attr := range desired["characteristics"].([]map[string]any) {
		attrs[attr["id"].(int64)] = attr
	}
	for _, id := range cleared {
		delete(attrs, id)
	}
	merged := []map[string]any{}
	for _, attr := range attrs {
		merged = append(merged, attr)
	}
	update["characteristics"] = merged
	// Keep existing size IDs and barcodes.
	return []map[string]any{update}, nil
}

func wbContentBase(card, selected map[string]any) (map[string]any, error) {
	update := map[string]any{}
	for _, key := range []string{"nmID", "vendorCode", "title", "description", "brand", "dimensions", "characteristics", "sizes", "kizMarked", "wholesale", "gtin"} {
		if v, ok := card[key]; ok {
			update[key] = v
		}
	}
	if selected["excludeDocuments"] == true && wbRemoteHasPermit(card["characteristics"]) {
		return nil, errors.New("В карточке Wildberries заполнены реквизиты разрешительного документа. Снимите отметку «Документы не требуются»")
	}
	documents, err := wbDocumentsForUpdate(card["documents"], selected)
	if err != nil {
		return nil, err
	}
	if documents != nil {
		update["documents"] = documents
	}
	// The content endpoint also accepts prices inside sizes. Only the approved
	// price job may write an existing card's price.
	if sizes, ok := update["sizes"].([]any); ok {
		for _, row := range sizes {
			if size, ok := row.(map[string]any); ok {
				delete(size, "price")
			}
		}
	}

	return update, nil
}

func (p *CatalogPublisher) wbTitle(ctx context.Context, s ce.Progress) ce.Result {
	stop := func() ce.Result {
		return ce.Result{Progress: s, Status: "needs_attention", Message: ce.WBVideoProtected}
	}
	poll := func() ce.Result {
		s.Stage = ce.WBTitleRead
		return ce.Result{Progress: s, Status: "queued", Message: "Проверяем название WB"}
	}
	if s.WBSiteTitle == "" || s.IDs.ProductID == "" || s.IDs.OfferID == "" {
		return stop()
	}
	card, err := p.findWBCard(ctx, s.IDs.ProductID, wbExactID)
	if err != nil || card == nil {
		if s.Stage == ce.WBTitleRead {
			return poll()
		}
		return stop()
	}
	if card.ids.OfferID != s.IDs.OfferID || card.ids.Barcode == "" || (s.IDs.Barcode != "" && card.ids.Barcode != s.IDs.Barcode) {
		return stop()
	}
	var live map[string]any
	if json.Unmarshal(card.raw, &live) != nil {
		return stop()
	}
	heightChanged, ok := wbMatchPlantHeight(live, s.WBSiteHeight)
	if !ok {
		return stop()
	}
	if live["title"] == s.WBSiteTitle && !heightChanged {
		s.WBHeightConfirmed = s.WBSiteHeight
		s.WBTitleConfirmed = s.WBSiteTitle
		return stop()
	}
	if s.Stage == ce.WBTitleRead {
		return poll()
	}
	for _, field := range []string{"title", "dimensions", "sizes", "characteristics", "brand", "description"} {
		if live[field] == nil {
			return stop()
		}
	}
	update, err := wbContentBase(live, nil)
	if err != nil {
		return stop()
	}
	update["title"] = s.WBSiteTitle
	var out struct {
		Error bool `json:"error"`
	}
	err = p.write(ctx, "wb", "/content/v2/cards/update", []map[string]any{update}, &out)
	if out.Error || err != nil && !ambiguousCatalogError(err) {
		return stop()
	}
	return poll()
}

// Modify only the existing numeric plant characteristic, never the shipping box.
func wbMatchPlantHeight(live map[string]any, height int) (changed, ok bool) {
	if height == 0 {
		return false, true
	}
	rows, _ := live["characteristics"].([]any)
	var target map[string]any
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if m["id"] == float64(5147018) || m["id"] == "5147018" {
			if target != nil {
				return false, false
			}
			target = m
		}
	}
	if target == nil {
		return false, false
	}
	current := target["value"]
	values, array := current.([]any)
	if array {
		if len(values) != 1 {
			return false, false
		}
		current = values[0]
	}
	old, err := strconv.ParseFloat(fmt.Sprint(current), 64)
	if err != nil || old <= 0 {
		return false, false
	}
	if old == float64(height) {
		return false, true
	}
	if array {
		target["value"] = []any{height}
	} else {
		target["value"] = height
	}
	return true, true
}
