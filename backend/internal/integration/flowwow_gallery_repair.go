package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"reflect"
	"slices"
	"strconv"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type flowwowOrderSnapshot struct {
	VAT    *string        `json:"vatBefore,omitempty"`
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
	card, fields, err := c.readGalleryRepairCard(ctx, p.IDs)
	if err != nil {
		if p.Stage == ce.FlowwowRestorePhotoOrder {
			return flowwowReadFailure(p, err)
		}
		return stop("Не удалось проверить карточку перед восстановлением порядка: " + err.Error())
	}
	if card == nil {
		return stop("Flowwow не подтвердил единственную связанную карточку.")
	}
	if card.IsArchived || card.IsActive == nil || card.Type != 1 || card.Name != r.Name || card.Description != r.Description {
		return stop("Связь, название или описание в Flowwow изменились. Проверьте карточку.")
	}
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	schema, err := c.readFlowwowFields(ctx, fmt.Sprint(card.SubCategoryID))
	if err != nil {
		return stop("Не удалось проверить доступные поля карточки Flowwow: " + err.Error())
	}
	item, err := flowwowGalleryReplacement(fields, *card, schema)
	if err != nil {
		return stop(err.Error())
	}
	if p.Stage == ce.FlowwowRestorePhotoOrder {
		ordered, err := matcher.flowwowPhotoPermutation(ctx, expected, card.Images)
		if err != nil {
			return stop(err.Error())
		}
		if c.checkFlowwowStorefront(ctx, matcher, ordered, card).issue == "" {
			p.Stage = "verify"
			return ce.Result{Progress: p, Status: "queued", Message: "Состав фотографий совпадает. Проверяем карточку без повторной отправки."}, nil
		}
		item["images"] = ordered
		p.PhotoOrderSnapshot, err = json.Marshal(flowwowOrderSnapshot{Before: card.Images, Item: item, Active: *card.IsActive, VAT: &card.VAT})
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
	if err != nil || !sameFlowwowPhotoURLs(card.Images, ordered) {
		return stop("Не удалось подтвердить сохранённый порядок фотографий Flowwow.")
	}
	if c.checkFlowwowStorefront(ctx, matcher, ordered, card).issue == "" {
		p.Stage = "verify"
		return ce.Result{Progress: p, Status: "queued", Message: "Состав фотографий совпадает. Проверяем карточку Flowwow без повторной отправки."}, nil
	}
	if p.PhotoOrderVATRetry {
		// Resume only the explicitly rejected old replacement. Freshly verify the
		// identical pixels, order, commercial data, and the same category rules.
		if snapshot.VAT != nil || snapshot.Item["vat"] != "0" || card.VAT != "0" || item["vat"] != nil {
			return stop("Ставка НДС или правила категории Flowwow изменились. Проверьте карточку.")
		}
		confirmed, err := matcher.flowwowPhotoPermutation(ctx, expected, card.Images)
		if err != nil {
			return stop(err.Error())
		}
		if !slices.Equal(confirmed, ordered) {
			return stop("Порядок фотографий изменился с момента отклонённой отправки.")
		}
		delete(snapshot.Item, "vat")
	}
	if snapshot.VAT != nil && *snapshot.VAT != card.VAT {
		return stop("Ставка НДС в Flowwow изменилась после проверки. Порядок не отправлен.")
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
func sameFlowwowPhotoURLs(before, after []string) bool {
	if len(before) != len(after) {
		return false
	}
	a, b := slices.Clone(before), slices.Clone(after)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b) && len(slices.Compact(a)) == len(a)
}

func (matcher *catalogPhotoMatcher) flowwowPhotoPermutation(ctx context.Context, expected, actual []string) ([]string, error) {
	if len(actual) != len(expected) || len(actual) > ce.FlowwowGalleryLimit {
		return nil, errors.New("В Flowwow отличается число фотографий. Проверьте галерею.")
	}
	if ordered, ok := ce.FlowwowOrderObservedPhotos(expected, actual); ok {
		return ordered, nil
	}
	remote := make([]catalogPhotoSample, len(actual))
	for j, link := range actual {
		if !isFlowwowPhotoURL(link) {
			return nil, errors.New("Flowwow не подтвердил CDN-адрес существующего фото.")
		}
		var err error
		remote[j], err = matcher.sample(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("Не удалось прочитать фото Flowwow №%d", j+1)
		}
	}
	candidates := make([][]int, len(expected))
	for i, link := range expected {
		site, err := matcher.sample(ctx, link)
		if err != nil {
			return nil, fmt.Errorf("Не удалось прочитать сохранённое фото сайта №%d", i+1)
		}
		for j, other := range remote {
			if site.equivalent(other, false) || site.square != nil && site.square.equivalent(other, false) {
				candidates[i] = append(candidates[i], j)
			}
		}
		if len(candidates[i]) == 0 {
			return nil, fmt.Errorf("Не удалось однозначно подтвердить фото сайта №%d в Flowwow. Проверьте галерею", i+1)
		}
	}
	return uniqueFlowwowOrder(candidates, actual)
}

// At most six frames. A local tie can be resolved by another frame that
// has just one match. Never choose between two complete permutations.
func uniqueFlowwowOrder(candidates [][]int, actual []string) ([]string, error) {
	var result []string
	count := 0
	order := make([]string, len(actual))
	var visit func(int, int)
	visit = func(i, used int) {
		if count > 1 {
			return
		}
		if i == len(candidates) {
			count++
			result = slices.Clone(order)
			return
		}
		for _, j := range candidates[i] {
			if used&(1<<j) == 0 {
				order[i] = actual[j]
				visit(i+1, used|(1<<j))
			}
		}
	}
	visit(0, 0)
	if count != 1 {
		return nil, errors.New("Фотографии невозможно сопоставить однозначно. Проверьте галерею.")
	}
	return result, nil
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
		case "offerId", "subCategoryId", "name", "description", "price", "discount", "stock":
		case "vat":
			if declared["vat"].Field == "" {
				if value == "0" || value == "" {
					continue
				}
				return nil, errField("vat")
			}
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
			if key == "complianceDocumentType" && flowwowDocumentMirror(card.Properties["complianceDocuments"], value) {
				continue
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
	if declared["vat"].Field != "" && card.VAT != "" && item["vat"] == nil {
		return nil, errField("vat")
	}
	if n, err := strconv.ParseFloat(card.Price, 64); err != nil || n <= 0 {
		return nil, errField("price")
	}
	normalizeFlowwowDocuments(item)
	item["images"] = card.Images
	if err := ValidateFlowwowFields(schema, item); err != nil {
		return nil, err
	}
	return item, nil
}

func (c *FlowwowClient) readGalleryRepairCard(ctx context.Context, ids ce.RemoteIDs) (*FlowwowProduct, map[string]any, error) {
	var response struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
	}
	if err := c.call(ctx, "POST", "products", map[string]any{"productIds": []int64{mustFlowwowID(ids.ProductID)}, "extended": true, "withArchive": true, "limit": 2}, &response); err != nil {
		return nil, nil, err
	}
	if len(response.Items) != 1 || response.Total != 1 {
		return nil, nil, nil
	}
	var card FlowwowProduct
	var fields map[string]any
	if err := json.Unmarshal(response.Items[0], &card); err != nil {
		return nil, nil, err
	}
	if fmt.Sprint(card.ProductID) != ids.ProductID || card.OfferID != ids.OfferID {
		return nil, nil, nil
	}
	if err := json.Unmarshal(response.Items[0], &fields); err != nil {
		return nil, nil, err
	}
	return &card, fields, nil
}

// Verify the values in the fresh native response, including the presence of zero
// stock. A later sale can legitimately change the stock; only report differences.
func flowwowPhotoOrderBusinessIssue(p ce.Progress, actual map[string]any) string {
	var snapshot flowwowOrderSnapshot
	if json.Unmarshal(p.PhotoOrderSnapshot, &snapshot) != nil {
		return "Не удалось проверить сохранённые цену, остаток и НДС Flowwow."
	}
	for _, key := range []string{"price", "discount", "stock", "vat"} {
		expected, present := snapshot.Item[key]
		if key == "vat" && snapshot.VAT != nil {
			expected, present = *snapshot.VAT, true
		}
		if !present {
			continue
		}
		got, ok := actual[key]
		if ok && reflect.DeepEqual(got, expected) {
			continue
		}
		if key == "price" || key == "discount" {
			left, ok1 := new(big.Rat).SetString(fmt.Sprint(expected))
			right, ok2 := new(big.Rat).SetString(fmt.Sprint(got))
			if ok1 && ok2 && left.Cmp(right) == 0 {
				continue
			}
		}
		field := map[string]string{"price": "Цена", "discount": "Скидка", "stock": "Остаток", "vat": "НДС"}[key]
		if !ok || got == nil {
			return "Flowwow не вернул поле «" + field + "» при проверке порядка фотографий."
		}
		return fmt.Sprintf("%s в Flowwow: было %v, сейчас %v. Проверьте карточку.", field, expected, got)
	}
	return ""
}
