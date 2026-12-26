package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func marketFixture(t *testing.T, channel string, linked bool, target float64, missing bool) (*SabyClient, *[]string) {
	t.Helper()
	var writes []string
	kind := 20
	if channel == "wb" {
		kind = 24
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params map[string]any
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid rpc")
			return
		}
		var result any = true
		switch req.Method {
		case "Marketplace.PriceList":
			result = marketSet(sabyRecord(map[string]any{"Type": kind, "ConnectionId": "conn", "Id": 32}), false)
		case "NomenclatureMarketplace.List":
			h := sabyRecord(map[string]any{"NomenclatureId": target, "PriceList": 32})
			m := map[string]any{"MarketplaceId": kind, "LinkedNomenclature": linked, "Code": "pot", "SKU": "721", "MarketplaceExternalId": "721"}
			result = marketSet(sabyRecord(map[string]any{"Id": 89, "Marketplace": m, "PriceListHierarchy": h, "SearchResultCount": 1}), missing)
		case "NomenclatureMarketplace.LinkItem":
			if req.Params["PricePosition"] != float64(89) || req.Params["LinkedNomenclature"] != float64(45) {
				t.Error("wrong target")
			}
			writes = append(writes, "link")
			linked = true
		case "Marketplace.ExportStocks", "ExternalCatalog.ImportNomenclatures":
			if req.Params["ConnectionId"] != "conn" {
				t.Error("wrong shop")
			}
			writes = append(writes, req.Method)
		default:
			t.Errorf("unexpected %s", req.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{"result": result})
	}))
	t.Cleanup(srv.Close)
	return &SabyClient{token: "test", tokenUntil: time.Now().Add(time.Hour), serviceURL: srv.URL, client: srv.Client()}, &writes
}
func marketSet(row map[string]any, empty bool) map[string]any {
	rows := []any{row["d"]}
	if empty {
		rows = []any{}
	}
	return map[string]any{"_type": "recordset", "s": row["s"], "d": rows}
}
func TestSabyMarketReconciliation(t *testing.T) {
	for _, ch := range []string{"ozon", "wb"} {
		for _, tc := range []struct {
			name, state     string
			linked, missing bool
			target          float64
			want            string
			writes          []string
			conflict        bool
		}{
			{"legacy linked", "legacy", true, false, 45, "matched", nil, false},
			{"legacy absent", "legacy", false, true, 45, "attention", nil, true},
			{"legacy lost", "legacy", false, false, 45, "submitted", []string{"link", "Marketplace.ExportStocks"}, false},
			{"legacy occupied", "legacy", true, false, 91, "legacy", nil, true},
			{"repair", "repair", true, false, 45, "submitted", []string{"Marketplace.ExportStocks"}, false},
			{"new", "pending", false, false, 45, "submitted", []string{"link", "Marketplace.ExportStocks"}, false},
			{"recovered", "verify", true, false, 45, "submitted", []string{"Marketplace.ExportStocks"}, false},
			{"lost reply", "verify", false, false, 45, "verify", nil, false},
			{"occupied", "pending", true, false, 46, "pending", nil, true},
			{"wrong readback", "pending", false, false, 46, "verify", []string{"link"}, true},
			{"absent", "pending", false, true, 45, "importing", []string{"ExternalCatalog.ImportNomenclatures"}, false},
		} {
			t.Run(ch+"/"+tc.name, func(t *testing.T) {
				c, writes := marketFixture(t, ch, tc.linked, tc.target, tc.missing)
				j := marketJob{channel: ch, offer: "pot", product: "721", sku: "721", target: "45", state: tc.state, canImport: true}
				if ch == "ozon" {
					j.product = "909"
				}
				state, err := c.advanceMarket(t.Context(), j, func(string) bool { return true })
				if (err != nil) != tc.conflict || state != tc.want || !reflect.DeepEqual(*writes, tc.writes) {
					t.Fatalf("state=%s writes=%v err=%v", state, *writes, err)
				}
			})
		}
	}
}

func TestMarketPositionRejectsAmbiguity(t *testing.T) {
	j := marketJob{channel: "ozon", offer: "pot", sku: "123", target: "45"}
	list := marketList{id: 32, kind: 20}
	for _, tc := range []struct {
		sku       string
		count     float64
		duplicate bool
	}{
		{"456", 1, false}, {"123", 2, false}, {"123", 2, true},
	} {
		h := sabyRecord(map[string]any{"NomenclatureId": float64(45), "PriceList": float64(32)})
		m := map[string]any{"MarketplaceId": float64(20), "LinkedNomenclature": true, "Code": "pot", "SKU": tc.sku}
		r := sabyRecord(map[string]any{"Id": float64(89), "Marketplace": m, "PriceListHierarchy": h, "SearchResultCount": tc.count})
		rows := []map[string]any{r}
		if tc.duplicate {
			rows = append(rows, r)
		}
		if _, err := matchMarketPosition(rows, list, j); err != errMarketConflict {
			t.Fatal("accepted ambiguous listing")
		}
	}
}
