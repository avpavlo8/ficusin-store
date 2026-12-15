package admin

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestOzonInitialLookupLegacySharedSKU(t *testing.T) {
	r := ce.Request{Action: "update", ExistingID: "offer", ProductID: 2, VariantID: 3, SKU: "155", Marketplace: ce.Marketplace{Article: "155"}}
	check := func(expected bool) {
		t.Helper()
		raw, _ := json.Marshal(r)
		if retryInitialLookup(2, 3, "ozon", "offer", raw, ce.Progress{}) != expected {
			t.Fatalf("unexpected result %+v", r)
		}
	}
	check(true)
	r.Channel.Article = &r.SKU
	check(false)
	r.Channel.Article = nil
	r.Marketplace.Article = "new"
	check(false)
	r.Marketplace.Article = ""
	r.ExistingID = ""
	check(false)
}
