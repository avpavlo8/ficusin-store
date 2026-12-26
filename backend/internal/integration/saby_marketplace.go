package integration

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

type marketJob struct {
	variant                                     int64
	channel, product, offer, sku, target, state string
	attempts                                    int
	canImport                                   bool
}
type marketList struct {
	id, kind   int64
	connection string
}
type marketPosition struct {
	id     int64
	linked bool
}

var errMarketConflict = errors.New("неоднозначная связь маркетплейса в СБИС")

func (c *SabyClient) marketRows(ctx context.Context, method string, filter map[string]any, fields []string) ([]map[string]any, error) {
	var rs map[string]any
	params := map[string]any{"Фильтр": filter, "Сортировка": nil, "Навигация": sabyRecord(map[string]any{"Страница": 0, "РазмерСтраницы": 100, "ЕстьЕще": true}), "ДопПоля": fields}
	if err := c.rpc(ctx, method, params, &rs); err != nil {
		return nil, err
	}
	rows, err := sabyEditorCategoryRows(rs)
	if err != nil || len(rows) >= 100 {
		return nil, errMarketConflict
	}
	return rows, nil
}

func (c *SabyClient) marketListFor(ctx context.Context, channel string) (marketList, error) {
	kind := map[string]int64{"ozon": 20, "wb": 24}[channel]
	rows, err := c.marketRows(ctx, "Marketplace.PriceList", sabyRecord(nil), []string{})
	if err != nil {
		return marketList{}, err
	}
	var list marketList
	for _, r := range rows {
		if kind == 0 || sabyRecordField(r, "Type") != float64(kind) {
			continue
		}
		id, _ := sabyRecordField(r, "Id").(float64)
		conn, _ := sabyRecordField(r, "ConnectionId").(string)
		if list.id != 0 || id <= 0 || float64(int64(id)) != id || conn == "" {
			return marketList{}, errMarketConflict
		}
		list = marketList{int64(id), kind, conn}
	}
	if list.id == 0 {
		return list, errMarketConflict
	}
	return list, nil
}

func (c *SabyClient) marketPositionFor(ctx context.Context, list marketList, j marketJob) (marketPosition, error) {
	f := sabyRecord(map[string]any{"ExpandSeveralLevel": true, "SearchString": j.offer, "GetPath": 0, "PriceListBasePrice": true})
	f["s"] = append(f["s"].([]any), map[string]any{"n": "PriceListHierarchy", "t": map[string]string{"n": "Массив", "t": "Число целое"}})
	f["d"] = append(f["d"].([]any), []int64{list.id})
	rows, err := c.marketRows(ctx, "NomenclatureMarketplace.List", f, []string{"Name", "Nomenclature", "Price", "Marketplace", "PriceList", "CharacteristicPartyCode", "BalanceObjectUI"})
	if err != nil {
		return marketPosition{}, err
	}
	return matchMarketPosition(rows, list, j)
}

// Protocol 6 may supply the hierarchy schema only on the first row with a given format.
func matchMarketPosition(rows []map[string]any, list marketList, j marketJob) (marketPosition, error) {
	var found marketPosition
	want := j.sku
	if j.channel == "wb" {
		want = j.product
	}
	if want == "" || want == "0" || strings.TrimSpace(j.offer) == "" {
		return found, errMarketConflict
	}
	schemas := map[float64][]any{}
	for _, r := range rows {
		h, _ := sabyRecordField(r, "PriceListHierarchy").(map[string]any)
		if format, ok := h["f"].(float64); ok {
			if fields, ok := h["s"].([]any); ok {
				schemas[format] = fields
			} else {
				h["s"] = schemas[format]
			}
		}
		m, _ := sabyRecordField(r, "Marketplace").(map[string]any)
		if m == nil || m["Code"] != j.offer && m["SKU"] != want {
			continue
		}
		if m["Code"] != j.offer || m["SKU"] != want || m["MarketplaceId"] != float64(list.kind) || found.id != 0 ||
			sabyRecordField(h, "PriceList") != float64(list.id) || sabyRecordField(r, "SearchResultCount") != float64(len(rows)) ||
			sabyRecordField(r, "IsFolder") != nil || sabyRecordField(r, "CharacteristicPartyCode") != nil {
			return marketPosition{}, errMarketConflict
		}
		if j.channel == "wb" && m["MarketplaceExternalId"] != want {
			return marketPosition{}, errMarketConflict
		}
		if !marketFieldsReady(m) {
			return marketPosition{}, errMarketConflict
		}
		linked, ok := m["LinkedNomenclature"].(bool)
		id, _ := sabyRecordField(r, "Id").(float64)
		target, err := strconv.ParseInt(j.target, 10, 64)
		if !ok || id <= 0 || float64(int64(id)) != id || err != nil || target <= 0 || linked && sabyRecordField(h, "NomenclatureId") != float64(target) {
			return marketPosition{}, errMarketConflict
		}
		found = marketPosition{int64(id), linked}
	}
	return found, nil
}

func (c *SabyClient) advanceMarket(ctx context.Context, j marketJob, valid func(string) bool) (string, error) {
	list, err := c.marketListFor(ctx, j.channel)
	if err != nil {
		return j.state, err
	}
	pos, err := c.marketPositionFor(ctx, list, j)
	if err != nil {
		return j.state, err
	}
	write := func(method string, args map[string]any) error {
		if !valid(method) {
			return errMarketConflict
		}
		return c.sabyEditorWriteRPCOnce(ctx, method, args, nil)
	}
	// Do not reimport or re-export a whole shop for each historical row.
	if j.state == "legacy" {
		if pos.id == 0 {
			return "attention", errMarketConflict
		}
		if pos.linked {
			return "matched", nil
		}
	}
	if pos.id == 0 {
		if !j.canImport || j.state == "verify" || j.state == "export" || j.attempts > 18 {
			return j.state, nil
		}
		return "importing", write("ExternalCatalog.ImportNomenclatures", map[string]any{"ConnectionId": list.connection, "Params": nil})
	}
	if !pos.linked {
		if j.state == "verify" || j.state == "export" {
			return j.state, nil
		}
		target, _ := strconv.ParseInt(j.target, 10, 64)
		err = write("NomenclatureMarketplace.LinkItem", map[string]any{"PricePosition": pos.id, "LinkedNomenclature": target, "Params": nil})
		if err != nil {
			return "verify", err
		}
		check, e := c.marketPositionFor(ctx, list, j)
		if e != nil || check != (marketPosition{pos.id, true}) {
			return "verify", e
		}
	}
	if err = write("Marketplace.ExportStocks", map[string]any{"ConnectionId": list.connection}); err != nil {
		return "export", err
	}
	return "submitted", nil
}

// A characteristic-specific link needs an explicit party selection in Saby.
func marketFieldsReady(m map[string]any) bool {
	matches, _ := m["CharacteristicMatch"].([]any)
	for _, item := range matches {
		field, ok := item.(map[string]any)
		if !ok || field["required"] == true && field["unlinked"] == true {
			return false
		}
	}
	return true
}
