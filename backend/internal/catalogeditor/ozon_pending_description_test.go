package catalogeditor

import (
	"encoding/json"
	"testing"
)

func TestOzonSharedDescriptionWhileSavePending(t *testing.T) {
	r := Request{Action: "update", ExistingID: "offer", VariantID: 3, ProductID: 1, Marketplace: Marketplace{Article: "offer"}, Description: "old"}
	next := r
	next.Description = "site"
	check := func(expected bool) {
		t.Helper()
		raw, _ := json.Marshal(next)
		if allowsOzonSharedDescription(r, "site", raw) != expected {
			t.Fatalf("unexpected result %+v", next)
		}
	}
	check(true)
	next.Channel.Description = &next.Description
	check(false)
	next.Channel.Description = nil
	next.Marketplace.Description = "other"
	check(false)
	next.Marketplace.Description = ""
	next.ExistingID = "other"
	check(false)
}
