package integration

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestFlowwowSeasonalPackagingPreservesExistingCard(t *testing.T) {
	ctx := t.Context()
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	mock.postal = true
	original := FlowwowProduct{
		OfferID: "seasonal-card", ProductID: 982, Type: 1, SubCategoryID: 101,
		Name: "Название в магазине Flowwow", Description: "Описание", Price: "2990.50", Discount: "12",
		IsPostDelivery: true, Stock: 4, Images: []string{"https://images.example.test/plant.jpg"},
		Properties: map[string]any{"height": map[string]any{"val": 45, "measure": 3}},
	}
	mock.cards[original.OfferID] = original
	request := ce.Request{
		Action: "update", ExistingID: original.OfferID, PackagingOnly: true,
		Packaging: ce.Packaging{Season: "winter", Length: 40, Width: 20, Height: 50, Weight: 1750},
	}
	progress := ce.Progress{}
	advance := func() ce.Result {
		t.Helper()
		result, err := client.Advance(ctx, "flowwow", request, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = result.Progress
		return result
	}
	if result := advance(); result.Progress.Stage != "update" {
		t.Fatalf("initial stage = %+v", result)
	}
	if result := advance(); result.Progress.Stage != "verify" {
		t.Fatalf("update stage = %+v", result)
	}
	// Simulate recovery from a lost write receipt.
	progress.Native = nil
	if result := advance(); result.Status != "synced" {
		t.Fatalf("readback = %+v", result)
	}
	saved := mock.cards[original.OfferID]
	if saved.ProductID != original.ProductID || saved.Name != original.Name || saved.Description != original.Description ||
		saved.Price != original.Price || saved.Discount != original.Discount || saved.Stock != original.Stock ||
		len(saved.Images) != 1 || saved.Images[0] != original.Images[0] {
		t.Fatalf("packaging changed seller content: %+v", saved)
	}
	got, _ := json.Marshal(saved.Properties["postWeight"])
	if string(got) != `{"measure":2,"val":1750}` {
		t.Fatalf("postWeight = %s", got)
	}
	got, _ = json.Marshal(saved.Properties["height"])
	if string(got) != `{"measure":3,"val":45}` {
		t.Fatalf("plant height = %s", got)
	}

	saved.IsPostDelivery = false
	mock.cards[original.OfferID] = saved
	progress = ce.Progress{}
	advance()
	if result := advance(); result.Status != "synced" || result.Progress.Stage != "done" {
		t.Fatalf("postal delivery off = %+v", result)
	}
}
