package admin

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestWBReadOnlyReceipt(t *testing.T) {
	n := 10
	a := "seller"
	r := ce.Request{ProductID: 1, VariantID: 2, Barcode: "123", Action: "updating", ExistingID: "55"}
	r.Channel.Article = &a
	raw, _ := json.Marshal(r)
	p := ce.Progress{PhotoCount: &n, Stage: ce.WBLinkedGalleryReadback, Ambiguous: true, UpdateRequest: &r, IDs: ce.RemoteIDs{ProductID: "55", OfferID: a, Barcode: "123"}}
	check := func() bool { return currentGalleryCheck(1, 2, "wb", "needs_attention", "", "55", a, raw, p) }
	if !check() {
		t.Fatal("matching receipt blocked")
	}
	p.Stage = "price"
	if check() {
		t.Fatal("ambiguous price")
	}
	p.Stage = ce.WBLinkedGalleryReadback
	p.IDs.Barcode = "456"
	if check() {
		t.Fatal("different barcode")
	}
}
