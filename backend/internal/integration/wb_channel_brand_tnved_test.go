package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestWBSpecificBrandAndTNVED(t *testing.T) {
	r := cardFixture("wb")
	shared := r.Marketplace
	brand, code := "Бренд WB", "0604204000"
	r.Channel.Brand, r.Channel.TNVED = &brand, &code
	r.SKU, r.VariantID, r.ProductID = "sku", 12, 4
	p := NewMockCatalog()
	transport := p.Executor.client.Transport
	first := true
	p.Executor.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if first && req.URL.Path == "/content/v2/cards/upload" {
			first = false
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":true,"errorText":"Поле Бренд не заполнено"}`)), Request: req}, nil
		}
		return transport.RoundTrip(req)
	})
	var state ce.Progress
	for !state.CreateAttempted {
		result, err := p.Advance(t.Context(), "wb", r, state)
		if err != nil {
			if result.Progress.CreateAttempted || result.Progress.Ambiguous || !strings.Contains(err.Error(), "Бренд") {
				t.Fatalf("definitive rejection: %+v %v", result, err)
			}
			previous := r
			previousBrand := brand
			previous.Channel.Brand = &previousBrand
			brand = "Исправленный бренд WB"
			r.Channel.Brand = &brand
			var ok bool
			state, ok = ce.PendingPublicationProgress("wb", "failed", previous, r, result.Progress)
			if !ok {
				t.Fatal("corrected revision not eligible after definitive rejection")
			}
			break
		}
		state = result.Progress
	}
	for i := 0; i < 20; i++ {
		result, err := p.Advance(t.Context(), "wb", r, state)
		if err != nil {
			t.Fatal(err)
		}
		state = result.Progress
		if result.Status == "created" {
			break
		}
		if result.Status != "queued" || i == 19 {
			t.Fatalf("creation: %+v", result)
		}
	}
	read := func() ce.Request {
		t.Helper()
		card, err := p.Executor.ReadEditorCardByArticle(t.Context(), "wb", r.SellerArticle("wb"))
		if err != nil || card == nil {
			t.Fatalf("lookup: %v", err)
		}
		return card.Card
	}
	initial := read()
	if initial.Channel.Brand == nil || *initial.Channel.Brand != brand || initial.Channel.TNVED == nil || *initial.Channel.TNVED != code {
		t.Fatalf("lookup after create: %+v", initial.Channel)
	}
	r.Action, r.ExistingID = "update", state.IDs.ProductID
	brand, code = "Другое название", "0601109000"
	state = ce.Progress{}
	for i := 0; i < 20; i++ {
		result, err := p.Advance(t.Context(), "wb", r, state)
		if err != nil {
			t.Fatal(err)
		}
		state = result.Progress
		if result.Status == "synced" {
			break
		}
		if result.Status != "queued" || i == 19 {
			t.Fatalf("update: %+v", result)
		}
	}
	updated := read()
	if *updated.Channel.Brand != brand || *updated.Channel.TNVED != code || r.Marketplace.Brand != shared.Brand || r.Marketplace.TNVED != shared.TNVED {
		t.Fatalf("update: %+v", updated.Channel)
	}
}

func TestWBUnbrandedAndOptionalTNVED(t *testing.T) {
	r := cardFixture("wb")
	empty := ""
	r.Channel.Brand, r.Channel.TNVED = &empty, &empty
	if _, err := BuildWBCard(r, false); err == nil {
		t.Fatal("required TN VED was dropped")
	}
	for i, a := range r.Schema {
		if a.Role("wb") == "tnved" {
			r.Schema[i].Required = false
		}
	}
	body, err := BuildWBCard(r, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body[0]["variants"].([]any)[0].(map[string]any)["brand"]; ok {
		t.Fatal("unbranded creation supplied a brand")
	}
	r.Action = "updating"
	body, err = BuildWBCard(r, false)
	if err != nil {
		t.Fatal(err)
	}
	update, err := buildWBUpdate(json.RawMessage(`{"brand":"старый","characteristics":[{"id":15000003,"value":["0602909900"]},{"id":11,"value":["оставить"]}]}`), body, false, wbClearedTNVED(r)...)
	if err != nil || update[0]["brand"] != "" {
		t.Fatalf("unbranded update: %+v err=%v", update, err)
	}
	seen := false
	for _, a := range update[0]["characteristics"].([]map[string]any) {
		switch numberID(a["id"]) {
		case 15000003:
			t.Fatal("optional TN VED not removed")
		case 11:
			seen = true
		}
	}
	if !seen {
		t.Fatal("unrelated field removed")
	}
}

func TestWBDedicatedFieldsNeverReachOzon(t *testing.T) {
	r := cardFixture("ozon")
	before, err := BuildOzonCard(r, false)
	if err != nil {
		t.Fatal(err)
	}
	brand, code := "Только WB", "0604204000"
	r.Marketplace.WB.Brand, r.Marketplace.WB.TNVED = &brand, &code
	after, err := BuildOzonCard(r, false)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("WB overrides leaked into Ozon: %v", err)
	}
}
