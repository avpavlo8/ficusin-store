package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Isolated HTTP emulator: the transport never delegates to a network transport.
func NewMockFlowwowClient() *FlowwowClient {
	c := NewFlowwowClient("mock-flowwow", "255831")
	c.client.Transport = &flowwowMockTransport{cards: map[string]FlowwowProduct{}}
	return c
}

type flowwowMockTransport struct {
	mu     sync.Mutex
	cards  map[string]FlowwowProduct
	next   int64
	postal bool
}

func (m *flowwowMockTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "apis.flowwow.com" {
		return nil, fmt.Errorf("mock Flowwow refuses host")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	var response any
	status := 200
	switch r.URL.Path {
	case "/apiseller/categories/tree":
		response = map[string]any{"shopId": 255831, "data": []any{map[string]any{"categoryId": 1, "name": "Тест Flowwow: Растения", "subCategories": []any{map[string]any{"subCategoryId": 101, "name": "Горшечные"}, map[string]any{"subCategoryId": 14, "name": "Цветы в горшках"}}}}}
	case "/apiseller/categories/subCategoryProperties":
		response = map[string]any{"shopId": 255831, "data": []any{map[string]any{"name": "Высота", "field": "height", "type": "measure", "required": true, "measure": []any{map[string]any{"id": 3}}}, map[string]any{"name": "Остаток", "field": "stock", "type": "decimal", "required": true, "minValue": 1}}}
		response.(map[string]any)["data"] = append(response.(map[string]any)["data"].([]any), map[string]any{"name": "Документ соответствия", "field": "complianceDocuments", "type": "compliance_documents", "maxItems": 50, "values": []any{map[string]any{"id": 4, "name": "Товар не подлежит подтверждению соответствия"}}})
		response.(map[string]any)["data"] = append(response.(map[string]any)["data"].([]any), map[string]any{"name": "Цветущее растение", "field": "isFlowering", "type": "bool"})
		if m.postal || r.URL.Query().Get("subCategoryId") == "14" {
			data := response.(map[string]any)["data"].([]any)
			if r.URL.Query().Get("subCategoryId") == "14" {
				data = append(data, map[string]any{"name": "Ширина", "field": "width", "type": "measure", "measure": []any{map[string]any{"id": 3}}})
			}
			data = append(data, map[string]any{"name": "Почтовая доставка", "field": "isPostDelivery", "type": "bool"})
			for _, field := range []string{"postLength", "postWidth", "postHeight", "postWeight"} {
				unit := 3
				if field == "postWeight" {
					unit = 2
				}
				data = append(data, map[string]any{"name": field, "field": field, "type": "measure", "measure": []any{map[string]any{"id": unit}}})
			}
			response.(map[string]any)["data"] = data
		}
	case "/apiseller/products":
		var offers []string
		var ids []int64
		_ = json.Unmarshal(body["offerIds"], &offers)
		_ = json.Unmarshal(body["productIds"], &ids)
		// A fresh synthetic seller card per staging SKU allows parallel runs to
		// bind independently without publishing or inventing warehouse stock.
		const fixtureBase int64 = 8000000000
		// The same synthetic seller card can be looked up by ID or by seller article.
		for _, offer := range offers {
			if suffix, matched := strings.CutPrefix(offer, "STG-PRICE-"); matched {
				variant, err := strconv.ParseInt(suffix, 10, 64)
				if err == nil && variant > 0 && variant < 1000000000 && strconv.FormatInt(variant, 10) == suffix {
					ids = append(ids, fixtureBase+variant)
				}
			}
		}
		for _, id := range ids {
			if id <= fixtureBase || id >= fixtureBase+1000000000 {
				continue
			}
			offer := fmt.Sprintf("STG-PRICE-%d", id-fixtureBase)
			if _, exists := m.cards[offer]; !exists {
				active := true
				m.cards[offer] = FlowwowProduct{ProductID: id, OfferID: offer, Name: "Тестовый самшит", Images: []string{}, Type: 1, SubCategoryID: 14, IsPostDelivery: true, Price: "1490.99", Discount: "0", Properties: map[string]any{"height": map[string]any{"val": 40, "measure": 3}}, Currency: "RUB", Stock: 1, IsActive: &active}
			}
		}
		items := []FlowwowProduct{}
		for _, p := range m.cards {
			match := len(offers) == 0 && len(ids) == 0
			for _, o := range offers {
				match = match || o == p.OfferID
			}
			for _, id := range ids {
				match = match || id == p.ProductID
			}
			if match {
				items = append(items, p)
			}
		}
		response = map[string]any{"items": items, "total": len(items)}
	case "/apiseller/products/create", "/apiseller/products/update":
		var items []map[string]any
		_ = json.Unmarshal(body["products"], &items)
		data := []any{}
		errs := []any{}
		for _, item := range items {
			o, _ := item["offerId"].(string)
			p, exists := m.cards[o]
			if r.URL.Path == "/apiseller/products/create" && exists || r.URL.Path == "/apiseller/products/update" && !exists {
				errs = append(errs, map[string]any{"offerId": o, "message": "Тест: артикул уже существует либо не найден"})
				continue
			}
			if !exists {
				m.next++
				p.ProductID = 900000 + m.next
				active := true
				p.IsActive = &active
			}
			p.OfferID = o
			p.Name, _ = item["name"].(string)
			p.Description, _ = item["description"].(string)
			p.Price, _ = item["price"].(string)
			p.Discount, _ = item["discount"].(string)
			if postal, ok := item["isPostDelivery"].(bool); ok {
				p.IsPostDelivery = postal
			}
			p.Type = 1
			p.SubCategoryID = int64(item["subCategoryId"].(float64))
			p.Properties = item
			p.Images = []string{}
			for _, img := range item["images"].([]any) {
				p.Images = append(p.Images, img.(string))
			}
			if n, ok := item["stock"].(float64); ok {
				p.Stock = int(n)
			}
			p.Currency = "RUB"
			m.cards[o] = p
			data = append(data, map[string]any{"offerId": o, "productId": p.ProductID})
		}
		response = map[string]any{"shopId": 255831, "data": data, "errors": errs}
	case "/apiseller/prices/put", "/apiseller/stocks/put", "/apiseller/products/hide", "/apiseller/products/unhide":
		var offers []map[string]any
		_ = json.Unmarshal(body["offers"], &offers)
		data := []any{}
		errs := []any{}
		for _, item := range offers {
			o, _ := item["offerId"].(string)
			p, exists := m.cards[o]
			if !exists {
				errs = append(errs, map[string]any{"offerId": o, "message": "Карточка не найдена"})
				continue
			}
			if v, ok := item["price"].(string); ok {
				p.Price = v
				if discount, ok := item["discount"].(string); ok {
					p.Discount = discount
				}
			}
			if v, ok := item["stock"].(float64); ok {
				p.Stock = int(v)
			}
			if r.URL.Path == "/apiseller/products/hide" || r.URL.Path == "/apiseller/products/unhide" {
				active := r.URL.Path == "/apiseller/products/unhide"
				p.IsActive = &active
			}
			m.cards[o] = p
			data = append(data, map[string]any{"offerId": o, "productId": p.ProductID, "price": p.Price, "stock": p.Stock, "isActive": p.IsActive, "discount": p.Discount, "updated": true})
		}
		response = map[string]any{"shopId": 255831, "data": data, "errors": errs}
	default:
		status = 404
		response = map[string]any{"message": "Unsupported local Flowwow endpoint"}
	}
	b, _ := json.Marshal(response)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b))), Request: r}, nil
}
