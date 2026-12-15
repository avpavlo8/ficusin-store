package catalogeditor

import "testing"

func TestSabySiteOrderAcceptsOnlyPermutationsOnTheSameCard(t *testing.T) {
	r := Request{Action: "update", ProductID: 21, VariantID: 22, ExistingID: "123", Images: []string{"one", "two", "three"}}
	ids := RemoteIDs{ProductID: "123", OfferID: "X123", UUID: "uuid"}
	order := []string{"three", "one", "two"}
	if !SabySiteOrder(r, ids, order) {
		t.Fatal("current permutation rejected")
	}
	for _, photos := range [][]string{{"one", "one", "two"}, {"one", "two", "other"}, {"one", "two"}, nil, r.Images} {
		if SabySiteOrder(r, ids, photos) {
			t.Fatalf("unexpected order accepted: %v", photos)
		}
	}
	r.SabyID = "987"
	if SabySiteOrder(r, ids, order) {
		t.Fatal("different card accepted")
	}
}
