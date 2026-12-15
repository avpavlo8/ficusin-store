package integration

import (
	"encoding/json"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestSabyArchiveStopsCardAndPriceBeforeAnyRPC(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	card := f.publisher()
	price := &EditorPricePublisher{Saby: card.Client}
	r := sabyEditorRequestFixture()
	r.VariantID, r.SabyID, r.ExistingID, r.Action = 11078, "2350", "2350", "update"
	r.SabyUUID = "94606350-38ba-4153-a8c0-dc63bf709175"
	ids := ce.RemoteIDs{ProductID: r.SabyID, OfferID: "X2642321", UUID: r.SabyUUID}
	for _, stage := range []string{"", "create", "hydrate", "media", "save", "send-save", "verify", "saby-check-media"} {
		s := ce.Progress{Stage: stage, IDs: ids, Native: json.RawMessage(`{"created":true}`), CreateAttempted: true}
		got, err := card.Advance(t.Context(), "saby", r, s)
		if err != nil || got.Status != "cancelled" || got.Message != ce.SabyArchiveMessage || got.Progress.Stage != stage || string(got.Progress.Native) != string(s.Native) {
			t.Fatalf("card %s %#v %v", stage, got, err)
		}
	}
	r.Action = "price"
	r.Price = &ce.PriceRequest{TargetID: ids.OfferID, PriceMinor: r.PriceMinor}
	for _, stage := range []string{"", "price-native-send", "price-verify"} {
		s := ce.Progress{Stage: stage, IDs: ids}
		got, err := price.Advance(t.Context(), "saby", r, s)
		if err != nil || got.Status != "superseded" || got.Message != ce.SabyArchiveMessage || got.Progress.Stage != stage {
			t.Fatalf("price %s %#v %v", stage, got, err)
		}
	}
	if f.reads+f.creates+f.uploads+f.updates != 0 {
		t.Fatal("archived card reached Saby")
	}
	if reason, err := ce.PriceSnapshotCurrent(t.Context(), nil, r, "saby", "live", "explicit"); err != nil || reason != ce.SabyArchiveMessage {
		t.Fatalf("price approval allowed %q %v", reason, err)
	}
	for _, ch := range []string{"wb", "ozon", "flowwow", "avito"} {
		if ce.SabyArchivePaused(ch, r.VariantID) {
			t.Fatalf("other channel %s paused", ch)
		}
	}
	if ce.SabyArchivePaused("saby", r.VariantID+1) {
		t.Fatal("different size paused")
	}
}
