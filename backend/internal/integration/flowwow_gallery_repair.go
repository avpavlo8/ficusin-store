package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type flowwowOrderSnapshot struct {
	Before []string       `json:"before"`
	Item   map[string]any `json:"item"`
	Active bool           `json:"active"`
}

func (c *FlowwowClient) restorePhotoOrder(ctx context.Context, r ce.Request, p ce.Progress) (ce.Result, error) {
	stop := func(reason string) (ce.Result, error) {
		p.Stage = "verify"
		return ce.Result{Progress: p, Status: "needs_attention", Message: reason}, nil
	}
	expected := ce.FlowwowSubmittedGallery(r, p)
	if (p.Stage == ce.FlowwowSendPhotoOrder) != p.PhotoOrderRepairUsed || len(expected) < 2 || p.IDs.OfferID == "" || p.IDs.ProductID == "" {
		return stop("Для восстановления порядка нужна подтверждённая отправка галереи этой карточки.")
	}
	var response struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	err := c.call(ctx, "POST", "products", map[string]any{"productIds": []int64{mustFlowwowID(p.IDs.ProductID)}, "extended": true, "withArchive": true, "limit": 2}, &response)
	if err != nil {
		if p.Stage == ce.FlowwowRestorePhotoOrder {
			return flowwowProductsReadFailure(p, err)
		}
		return stop("Не удалось проверить карточку перед восстановлением порядка: " + err.Error())
	}
	if len(response.Items) != 1 || response.Total != 1 {
		return stop("Flowwow не подтвердил единственную связанную карточку.")
	}
	fields := response.Items[0]
	var card FlowwowProduct
	raw, err := json.Marshal(fields)
	if err != nil {
		return ce.Result{Progress: p}, err
	}
	if err = json.Unmarshal(raw, &card); err != nil {
		return stop("Flowwow вернул неполные данные карточки.")
	}
	if card.IsArchived || card.IsActive == nil || card.Type != 1 || fmt.Sprint(card.ProductID) != p.IDs.ProductID || card.OfferID != p.IDs.OfferID || card.Name != r.Name || card.Description != r.Description {
		return stop("Связь, название или описание в Flowwow изменились. Проверьте карточку.")
	}
	schema, err := c.readFlowwowFields(ctx, fmt.Sprint(card.SubCategoryID))
	if err != nil {
		return stop("Не удалось проверить доступные поля карточки Flowwow: " + err.Error())
	}
	item, err := flowwowGalleryReplacement(fields, card, schema)
	if err != nil {
		return stop(err.Error())
	}
	if p.Stage == ce.FlowwowRestorePhotoOrder {
		ordered, err := c.flowwowPhotoPermutation(ctx, expected, card.Images)
		if err != nil {
			return stop(err.Error())
		}
		if slices.Equal(ordered, card.Images) {
			p.Stage = "verify"
			return ce.Result{Progress: p, Status: "queued", Message: "Фотографии уже в порядке сайта. Проверяем карточку."}, nil
		}
		item["images"] = ordered
		p.PhotoOrderSnapshot, err = json.Marshal(flowwowOrderSnapshot{Before: card.Images, Item: item, Active: *card.IsActive})
		if err != nil {
			return ce.Result{Progress: p}, err
		}
		p.PhotoOrderRepairUsed = true
		p.Stage = ce.FlowwowSendPhotoOrder
		return ce.Result{Progress: p, Status: "queued", Message: "Порядок фотографий проверен. Подготовлено одно обновление галереи."}, nil
	}
	var snapshot flowwowOrderSnapshot
	if json.Unmarshal(p.PhotoOrderSnapshot, &snapshot) != nil || len(snapshot.Before) != len(expected) || !slices.Equal(snapshot.Before, card.Images) || snapshot.Active != *card.IsActive {
		return stop("Фотографии или доступность карточки изменились после проверки. Порядок не отправлен.")
	}
	ordered, err := wireImages(snapshot.Item["images"])
	if err != nil || !permutationOfSameURLs(card.Images, ordered) {
		return stop("Не удалось подтвердить сохранённый порядок фотографий Flowwow.")
	}
	// Compare the exact native JSON including prices, availability and category properties.
	item["images"] = ordered
	currentJSON, _ := json.Marshal(item)
	savedJSON, _ := json.Marshal(snapshot.Item)
	if string(currentJSON) != string(savedJSON) {
		return stop("Данные карточки Flowwow изменились после проверки. Порядок не отправлен.")
	}
	receipt, err := c.batch(ctx, "POST", "products/update", "products", item)
	p.Stage = "verify"
	p.Checks = 0
	var rejected *FlowwowValidationError
	var httpErr *FlowwowError
	if errors.As(err, &rejected) || errors.As(err, &httpErr) && httpErr.Status >= 400 && httpErr.Status < 500 {
		return stop(err.Error())
	}
	if err != nil || fmt.Sprint(receipt.Data[0].ProductID) != p.IDs.ProductID {
		p.Ambiguous = true
		return ce.Result{Progress: p, Status: "queued", Message: "Отправка порядка фотографий не подтверждена. Проверяем карточку Flowwow."}, nil
	}
	return ce.Result{Progress: p, Status: "queued", Message: "Flowwow принял порядок фотографий. Проверяем обложку и галерею."}, nil
}

func wireImages(value any) ([]string, error) {
	values, ok := value.([]any)
	if !ok {
		return nil, errors.New("нет списка изображений")
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		s, ok := v.(string)
		if !ok || s == "" {
			return nil, errors.New("некорректный адрес изображения")
		}
		out = append(out, s)
	}
	return out, nil
}
func permutationOfSameURLs(before, after []string) bool {
	if len(before) != len(after) || slices.Equal(before, after) {
		return false
	}
	a, b := slices.Clone(before), slices.Clone(after)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b) && len(slices.Compact(a)) == len(a)
}

func (c *FlowwowClient) flowwowPhotoPermutation(ctx context.Context, expected, actual []string) ([]string, error) {
	if len(actual) != len(expected) || len(actual) > ce.FlowwowGalleryLimit {
		return nil, errors.New("В Flowwow отличается число фотографий. Проверьте галерею.")
	}
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	remote := make([]catalogPhotoSample, len(actual))
	for j, link := range actual {
		u, err := url.Parse(link)
		if err != nil || !publicFlowwowImage(link) || !(u.Hostname() == "flowwow-images.com" || strings.HasSuffix(u.Hostname(), ".flowwow-images.com")) {
			return nil, errors.New("Flowwow не подтвердил CDN-адрес существующего фото.")
		}
		remote[j], err = matcher.sample(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("Не удалось прочитать фото Flowwow №%d", j+1)
		}
	}
	ordered := make([]string, len(expected))
	used := map[int]bool{}
	for i, link := range expected {
		site, err := matcher.sample(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("Не удалось прочитать сохранённое фото сайта №%d", i+1)
		}
		found := -1
		for j, other := range remote {
			if !site.equivalent(other, false) && (site.square == nil || !site.square.equivalent(other, false)) {
				continue
			}
			if found >= 0 || used[j] {
				return nil, errors.New("Фотографии невозможно сопоставить однозначно. Проверьте галерею.")
			}
			found = j
		}
		if found < 0 {
			return nil, fmt.Errorf("В Flowwow не подтверждено фото сайта №%d. Проверьте галерею.", i+1)
		}
		used[found] = true
		ordered[i] = actual[found]
	}
	return ordered, nil
}

// products/update is a replacement. Build it from the fresh seller response,
// never from the site's draft or price. Unknown meaningful fields stop the write.
func flowwowGalleryReplacement(raw map[string]any, card FlowwowProduct, schema []FlowwowField) (map[string]any, error) {
	errField := func(field string) error {
		return fmt.Errorf("Для поля «%s» не подтверждено сохранение при обновлении Flowwow. Проверьте галерею в кабинете.", field)
	}
	declared := map[string]FlowwowField{}
	for _, f := range schema {
		declared[f.Field] = f
	}
	item := map[string]any{}
	copyField := func(key string, value any) error {
		// ProductShortDto returns minOrder as an integer, and the same category
		// property as an integer string. Preserve the declared numeric value.
		if text, ok := value.(string); key == "minOrderCount" && ok {
			n, err := strconv.ParseUint(text, 10, 32)
			if err != nil {
				return errField(key)
			}
			value = float64(n)
		}
		if f := declared[key]; f.Type == "bool" {
			if n, ok := value.(float64); ok && (n == 0 || n == 1) {
				value = n == 1
			}
		}
		if old, ok := item[key]; ok && !reflect.DeepEqual(old, value) {
			return errField(key)
		}
		item[key] = value
		return nil
	}
	for key, value := range raw {
		if value == nil {
			continue
		}
		dest := key
		switch key {
		case "productId", "url", "categoryId", "currencyCode", "isArchived", "isActive", "available", "shipmentTime", "canRent", "originalId", "isStarred", "stats", "properties", "images":
			continue
		case "offerId", "subCategoryId", "name", "description", "price", "discount", "vat", "stock":
		case "type":
			dest = "productType"
		case "minOrder":
			dest = "minOrderCount"
		case "isDeliveryPost":
			dest = "isPostDelivery"
		case "productionTime":
			if n, ok := value.(float64); ok && n == 0 {
				continue
			}
			if !reflect.DeepEqual(card.Properties["productionTime"], value) {
				return nil, errField(key)
			}
		default:
			if _, ok := declared[dest]; !ok {
				if flowwowPresent(value) {
					return nil, errField(key)
				}
				continue
			}
		}
		if dest == "isPostDelivery" && declared[dest].Field == "" {
			if b, ok := value.(bool); ok && !b {
				continue
			}
			return nil, errField(key)
		}
		if err := copyField(dest, value); err != nil {
			return nil, err
		}
	}
	for key, value := range card.Properties {
		if value == nil {
			continue
		}
		if _, ok := declared[key]; !ok {
			if key == "canAdditional" || key == "flowerSize" || !flowwowPresent(value) {
				continue
			}
			if key == "complianceDocumentType" {
				docs, ok := card.Properties["complianceDocuments"].([]any)
				if ok && len(docs) == 1 {
					doc, _ := docs[0].(map[string]any)
					if reflect.DeepEqual(doc["type"], value) {
						continue
					}
				}
			}
			return nil, errField(key)
		}
		if err := copyField(key, value); err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"offerId", "productType", "subCategoryId", "name", "price", "discount", "description", "minOrderCount"} {
		if _, present := item[key]; !present {
			return nil, errField(key)
		}
	}
	if len(schema) == 0 || card.SubCategoryID <= 0 {
		return nil, errField("subCategoryId")
	}
	if _, stock := item["stock"]; !stock && item["productionTime"] == nil {
		return nil, errField("stock")
	}
	if stock, ok := item["stock"].(float64); ok && stock < 0 {
		return nil, errField("stock")
	}
	if card.VAT != "" && item["vat"] == nil {
		return nil, errField("vat")
	}
	if n, err := strconv.ParseFloat(card.Price, 64); err != nil || n <= 0 {
		return nil, errField("price")
	}
	item["images"] = card.Images
	if err := ValidateFlowwowFields(schema, item); err != nil {
		return nil, err
	}
	return item, nil
}
