package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"strconv"
	"strings"
	"time"
)

// Hydrate updates from the existing remote card. Missing creation-form fields
// must not erase remote characteristics, barcode, category, sizes or documents.
func (p *CatalogPublisher) hydrateCatalogUpdate(ctx context.Context, ch string, r ce.Request) (ce.Request, ce.RemoteIDs, error) {
	card, ids, err := p.readCatalogCard(ctx, ch, r)
	if err != nil {
		return r, ids, err
	}
	return p.hydrateSnapshot(ctx, ch, r, ids, card)
}

func (p *CatalogPublisher) readCatalogCard(ctx context.Context, ch string, r ce.Request) (map[string]any, ce.RemoteIDs, error) {
	if ch == "wb" {
		id := strings.TrimSpace(r.ExistingID)
		article := r.SellerArticle(ch)
		var snapshot *wbCatalogCard
		var err error
		if nmID, parseErr := strconv.ParseInt(id, 10, 64); parseErr == nil && nmID > 0 && article != "" && article != id {
			snapshot, err = p.findLinkedWBCard(ctx, id, article)
			if err == nil && snapshot != nil && snapshot.ids.ProductID != id {
				return nil, ce.RemoteIDs{}, errors.New("связанный товар Wildberries изменился; проверьте привязку")
			}
		} else {
			snapshot, err = p.findWBCard(ctx, id, wbArticleOrID)
		}
		if err != nil {
			return nil, ce.RemoteIDs{}, err
		}
		if snapshot == nil {
			return nil, ce.RemoteIDs{}, errors.New("связанная карточка Wildberries не найдена")
		}
		var card map[string]any
		if err := json.Unmarshal(snapshot.raw, &card); err != nil {
			return nil, snapshot.ids, err
		}
		return card, snapshot.ids, nil
	}

	ids, e := p.lookup(ctx, ch, r.ExistingID, false)
	if e != nil {
		return nil, ids, e
	}
	if ids.ProductID == "" || ids.ProductID == "0" {
		return nil, ids, errors.New("связанная карточка не найдена на площадке")
	}
	var out struct {
		Result []map[string]any `json:"result"`
	}
	e = p.read(ctx, ch, "/v4/product/info/attributes", map[string]any{"filter": map[string]any{"offer_id": []string{ids.OfferID}, "visibility": "ALL"}, "limit": 100, "last_id": ""}, &out)
	if e != nil {
		return nil, ids, e
	}
	for _, item := range out.Result {
		if item["offer_id"] == ids.OfferID {
			return item, ids, nil
		}
	}
	return nil, ids, errors.New("не удалось получить характеристики связанной карточки")
}

func (p *CatalogPublisher) hydrateSnapshot(ctx context.Context, ch string, r ce.Request, ids ce.RemoteIDs, card map[string]any) (ce.Request, ce.RemoteIDs, error) {
	if r.ProcurementMeasurements || r.PackagingOnly {
		r.ApplySiteName, r.ApplySiteDescription = false, false
	}
	if r.ProcurementMeasurements {
		// Use the card's current content and transport dimensions. The only
		// overrides below are the checked physical attributes from procurement.
		r.Name, r.Description = "", ""
		r.Packaging = ce.Packaging{}
		r.Channel, r.Marketplace = ce.Channel{}, ce.Marketplace{}
		r.WBPrice, r.OzonPrice = "", ""
	}
	if r.PackagingOnly {
		r.Name, r.Description = "", ""
		r.Channel, r.Marketplace = ce.Channel{}, ce.Marketplace{}
		r.SiteAttributes = nil
	}
	if r.Channel.Name == nil && !r.ApplySiteName {
		key := "name"
		if ch == "wb" {
			key = "title"
		}
		r.Name, _ = card[key].(string)
	}
	if r.Channel.Description == nil && !r.ApplySiteDescription {
		r.Description, _ = card["description"].(string)
	}
	configuredCategory := r.Channel.Category.ID != ""
	category := ce.Category{ID: numericID(card["description_category_id"]), TypeID: numberID(card["type_id"])}
	if ch == "wb" {
		category.ID = numericID(card["subjectID"])
		category.Name, _ = card["subjectName"].(string)
	}
	if r.Channel.Category.ID != "" {
		if ch == "wb" && r.Channel.Category.ID != category.ID {
			return r, ids, errors.New("категория созданной карточки Wildberries отличается; проверьте связь")
		}
		category = r.Channel.Category
	}
	cat, _ := strconv.ParseInt(category.ID, 10, 64)
	schemaRaw, e := p.Executor.ReadEditorReference(ctx, ch, "attributes", cat, category.TypeID, 0, "")
	if e != nil {
		return r, ids, e
	}
	var schema struct {
		Result []ce.Attribute `json:"result"`
		Data   []ce.Attribute `json:"data"`
	}
	if e = json.Unmarshal(schemaRaw, &schema); e != nil {
		return r, ids, e
	}
	old := map[string]any{}
	if ch == "wb" {
		if attrs, ok := card["characteristics"].([]any); ok {
			for _, raw := range attrs {
				a, _ := raw.(map[string]any)
				vv := []ce.Value{}
				switch v := a["value"].(type) {
				case []any:
					for _, item := range v {
						vv = append(vv, ce.Value{Value: fmt.Sprint(item)})
					}
				default:
					if v != nil {
						vv = append(vv, ce.Value{Value: fmt.Sprint(v)})
					}
				}
				old[numericID(a["id"])] = vv
			}
		}
	} else {
		take := func(raw any) {
			if attrs, ok := raw.([]any); ok {
				for _, item := range attrs {
					a, _ := item.(map[string]any)
					values := []ce.Value{}
					if vv, ok := a["values"].([]any); ok {
						for _, item := range vv {
							v, _ := item.(map[string]any)
							values = append(values, ce.Value{Value: fmt.Sprint(v["value"]), DictionaryID: numberID(v["dictionary_value_id"])})
						}
					}
					old[numericID(a["id"])] = values
				}
			}
		}
		take(card["attributes"])
		if groups, ok := card["complex_attributes"].([]any); ok {
			for _, group := range groups {
				g, _ := group.(map[string]any)
				take(g["attributes"])
			}
		}
	}
	configuredSchema := configuredCategory
	r.Schema = append(schema.Result, schema.Data...)
	if ch == "ozon" {
		// Category dictionaries can retire a field still populated on this card.
		// Preserve the provider's raw values, including their complex grouping.
		known := map[string]bool{}
		for _, field := range r.Schema {
			known[strconv.FormatInt(field.Key(), 10)] = true
		}
		unlisted := func(raw any) []map[string]any {
			var result []map[string]any
			entries, _ := raw.([]any)
			for _, entry := range entries {
				a, ok := entry.(map[string]any)
				if ok && numberID(a["id"]) > 0 && !known[numericID(a["id"])] {
					result = append(result, a)
				}
			}
			return result
		}
		r.OzonUnlistedAttributes = unlisted(card["attributes"])
		if raw := card["complex_attributes"]; raw != nil {
			data, err := json.Marshal(raw)
			if err != nil {
				return r, ids, err
			}
			if err := json.Unmarshal(data, &r.OzonOriginalGroups); err != nil {
				return r, ids, fmt.Errorf("Ozon вернул некорректные группы характеристик: %w", err)
			}
		}
	}
	for key, value := range r.Channel.Attributes {
		if ch == "ozon" && key == "4191" {
			// An editor snapshot of the old annotation is not a text override.
			continue
		}
		if len(ce.Values(value)) > 0 {
			old[key] = value
		}
	}
	r.Channel.Attributes = old
	r.Channel.Category = category
	r.Channel.Mode = "create"
	r.Channel.Enabled = true
	r.Marketplace.Article = ids.OfferID
	r.Channel.Article = &ids.OfferID
	r.Barcode = ids.Barcode
	if ch == "wb" {
		// Shared dictionary values describe Ozon. When a WB field was not
		// edited, resolve it from this card's own snapshot instead.
		r.Marketplace.Brand, _ = card["brand"].(string)
		r.Marketplace.TNVED = ""
	}
	for _, a := range r.Schema {
		values := ce.Values(old[strconv.FormatInt(a.Key(), 10)])
		if len(values) == 0 {
			if ch == "ozon" && a.DictionaryID > 0 {
				switch a.Role(ch) {
				case "brand":
					if r.Marketplace.BrandID <= 0 {
						r.Marketplace.Brand = ""
					}
				case "tnved":
					if r.Marketplace.TNVEDID <= 0 {
						r.Marketplace.TNVED = ""
					}
				}
			}
			continue
		}
		v := values[0]
		if ch == "ozon" && a.ID == 4191 && r.Description == "" && !r.ApplySiteDescription {
			r.Description = v.Value
		}
		switch a.Role(ch) {
		case "description":
			if r.Description == "" && !r.ApplySiteDescription {
				r.Description = v.Value
			}
		case "brand":
			if r.Marketplace.Brand == "" || ch == "ozon" && a.DictionaryID > 0 && r.Marketplace.BrandID <= 0 {
				r.Marketplace.Brand = v.Value
				r.Marketplace.BrandID = v.DictionaryID
			}
		case "tnved":
			if r.Marketplace.TNVED == "" || ch == "ozon" && a.DictionaryID > 0 && r.Marketplace.TNVEDID <= 0 {
				r.Marketplace.TNVED = v.Value
				r.Marketplace.TNVEDID = v.DictionaryID
			}
		case "model":
			if r.Marketplace.Model == "" {
				r.Marketplace.Model = v.Value
			}
		case "units":
			if !configuredSchema || r.Marketplace.Units <= 0 {
				r.Marketplace.Units, _ = strconv.Atoi(v.Value)
			}
		}
	}
	if r.Marketplace.Brand == "" {
		if brand, ok := card["brand"].(string); ok {
			r.Marketplace.Brand = brand
		}
	}
	if ch == "ozon" {
		r.Marketplace.Ozon.Category = category
	}
	pack := r.Packaging
	if pack.Length <= 0 || pack.Width <= 0 || pack.Height <= 0 || pack.Weight <= 0 {
		pack = cardPackaging(ch, card)
		pack.Season = r.Packaging.Season
		r.Packaging = pack
	}
	if (r.Action == "" || r.PackagingOnly) && len(r.Images) == 0 {
		r.Images = ids.Gallery.Photos
	}
	if ch == "ozon" {
		if _, err := catalogPrice(r.OzonPrice); err != nil {
			var prices struct {
				Items []struct {
					OfferID string `json:"offer_id"`
					Price   struct {
						Price marketplaceNumber `json:"price"`
					} `json:"price"`
				} `json:"items"`
			}
			if err = p.read(ctx, ch, "/v5/product/info/prices", map[string]any{"filter": map[string]any{"offer_id": []string{ids.OfferID}, "visibility": "ALL"}, "limit": 100}, &prices); err != nil {
				return r, ids, err
			}
			for _, item := range prices.Items {
				if item.OfferID == ids.OfferID {
					r.OzonPrice = strconv.FormatFloat(float64(item.Price.Price), 'f', 2, 64)
				}
			}
		}
	}
	r.Action = "updating"
	return r, ids, nil
}
func number(raw any) float64 {
	switch v := raw.(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case float64:
		return v
	case string:
		n, _ := strconv.ParseFloat(v, 64)
		return n
	}
	return 0
}
func numberID(raw any) int64 { return int64(number(raw)) }
func numericID(raw any) string {
	if v, ok := raw.(string); ok {
		return v
	}
	return strconv.FormatInt(numberID(raw), 10)
}

func (p *CatalogPublisher) wbEditorCard(ctx context.Context, card *wbCatalogCard) (ce.RemoteCard, error) {
	var fields map[string]any
	if err := json.Unmarshal(card.raw, &fields); err != nil {
		return ce.RemoteCard{}, err
	}
	r, ids, err := p.hydrateSnapshot(ctx, "wb", ce.Request{ExistingID: card.ids.ProductID}, card.ids, fields)
	if err != nil {
		return ce.RemoteCard{}, err
	}
	r.Channel.Brand = &r.Marketplace.Brand
	r.Channel.TNVED = &r.Marketplace.TNVED
	r.Channel.ExcludeDocuments = ids.WBExcludeDocuments
	// The editor read includes the current seller price. Content publishing
	// uses hydrateSnapshot directly and never needs the pricing API.
	priceCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	prices, priceErr := p.Executor.readWBProductPrices(priceCtx, ids.ProductID)
	if priceErr == nil && len(prices) > 0 {
		r.WBPrice = strconv.FormatFloat(prices[0], 'f', 2, 64)
	}
	return ce.RemoteCard{Card: r, ExternalIDs: ids, Gallery: completeEditorGallery(ids.Gallery)}, nil
}

// ReadEditorCard hydrates the editor using catalogue reads only. It has no
// publication side effect and does not change site-owned photos or stock.
func (e *MarketplaceExecutor) ReadEditorCard(ctx context.Context, channel, identifier string) (ce.RemoteCard, error) {
	return e.readEditorCard(ctx, channel, identifier, "", wbArticleOrID)
}

// The catalogue associates a WB variant with a specific nmID. Its seller
// article may locate the same card if WB omits the nmID from its search index.
func (e *MarketplaceExecutor) ReadLinkedEditorCard(ctx context.Context, channel, identifier, article string) (ce.RemoteCard, error) {
	match := wbArticleOrID
	if _, err := strconv.ParseUint(identifier, 10, 64); err == nil {
		match = wbExactID
	}
	return e.readEditorCard(ctx, channel, identifier, article, match)
}

func (e *MarketplaceExecutor) readEditorCard(ctx context.Context, channel, identifier, article string, match wbMatch) (ce.RemoteCard, error) {
	if !e.Configured(channel) {
		return ce.RemoteCard{}, errors.New("подключение площадки не настроено")
	}
	p := &CatalogPublisher{Executor: e}
	if channel != "wb" {
		r, ids, err := p.hydrateCatalogUpdate(ctx, channel, ce.Request{ExistingID: identifier})
		return ce.RemoteCard{Card: r, ExternalIDs: ids, Gallery: completeEditorGallery(ids.Gallery)}, err
	}
	if match == wbExactID && article != "" {
		card, err := p.findLinkedWBCard(ctx, identifier, article)
		if err != nil {
			return ce.RemoteCard{}, err
		}
		if card == nil {
			return ce.RemoteCard{StaleLink: &ce.StaleLink{Status: "missing", PreviousID: identifier, Article: article}}, nil
		}
		remote, err := p.wbEditorCard(ctx, card)
		if err == nil && card.ids.ProductID != identifier {
			remote.StaleLink = &ce.StaleLink{Status: "replaced", PreviousID: identifier, Article: article}
		}
		return remote, err
	}
	card, err := p.findWBCard(ctx, identifier, match)
	if err != nil {
		return ce.RemoteCard{}, err
	}
	if card == nil {
		return ce.RemoteCard{}, errors.New("связанная карточка не найдена на площадке")
	}
	return p.wbEditorCard(ctx, card)
}

func (p *CatalogPublisher) findLinkedWBCard(ctx context.Context, id, article string) (*wbCatalogCard, error) {
	card, err := p.findWBCard(ctx, id, wbExactID)
	if err != nil {
		return nil, err
	}
	if card != nil && card.ids.OfferID == article {
		return card, nil
	}
	// The old nmID can now belong to a different seller article. Route by the
	// saved article and never write to that unrelated card.
	card, err = p.findWBCard(ctx, article, wbExactArticle)
	if err != nil || card != nil {
		return card, err
	}
	// WB can omit a saved card from both filtered searches. Check its
	// main catalogue before treating the seller article as available again.
	return p.searchWBCard(ctx, "", article, wbExactArticle)
}

// ReadEditorCardByArticle matches seller identity exactly, including numeric articles.
func (e *MarketplaceExecutor) ReadEditorCardByArticle(ctx context.Context, channel, article string) (*ce.RemoteCard, error) {
	if !e.Configured(channel) {
		return nil, errors.New("Подключение площадки не настроено")
	}
	p := &CatalogPublisher{Executor: e}
	if channel == "wb" {
		found, err := p.findWBCard(ctx, article, wbExactArticle)
		if err != nil || found == nil {
			return nil, err
		}
		card, err := p.wbEditorCard(ctx, found)
		if err != nil {
			return nil, err
		}
		return &card, nil
	}
	ids, err := p.lookup(ctx, channel, article, true)
	if err != nil {
		return nil, err
	}
	if ids.ProductID == "" || ids.ProductID == "0" {
		return nil, nil
	}
	card, err := e.ReadEditorCard(ctx, channel, ids.OfferID)
	if err != nil {
		return nil, err
	}
	if card.ExternalIDs.ProductID != ids.ProductID || card.ExternalIDs.OfferID != article {
		return nil, errors.New("Связь карточки изменилась во время поиска")
	}
	return &card, nil
}

func cardPackaging(ch string, card map[string]any) (pack ce.Packaging) {
	if ch == "wb" {
		d, _ := card["dimensions"].(map[string]any)
		pack.Length = number(d["length"])
		pack.Width = number(d["width"])
		pack.Height = number(d["height"])
		pack.Weight = number(d["weightBrutto"]) * 1000
	} else {
		scale := .1
		if card["dimension_unit"] == "cm" {
			scale = 1
		}
		pack.Length = number(card["depth"]) * scale
		pack.Width = number(card["width"]) * scale
		pack.Height = number(card["height"]) * scale
		pack.Weight = number(card["weight"])
		if card["weight_unit"] == "kg" {
			pack.Weight *= 1000
		}
	}

	return pack
}

// Check dimensions without loading the category schema, photos or seller prices for publication.
func (p *CatalogPublisher) CheckSeasonPackaging(ctx context.Context, ch, id string, want ce.Packaging) (bool, error) {
	card, ids, err := p.readCatalogCard(ctx, ch, ce.Request{ExistingID: id})
	if err != nil {
		return false, err
	}
	if !seasonCardIdentity(ch, id, ids) {
		return false, errors.New("карточка не соответствует связи с сайтом")
	}
	return catalogPackagingMatches(cardPackaging(ch, card), want, ch), nil
}

func seasonCardIdentity(ch, id string, ids ce.RemoteIDs) bool {
	if id == "" || ids.ProductID == "" || ids.ProductID == "0" {
		return false
	}
	if ch == "ozon" {
		return ids.OfferID == id
	}
	if _, err := strconv.ParseInt(id, 10, 64); err == nil {
		return ids.ProductID == id
	}
	return ids.OfferID == id
}
