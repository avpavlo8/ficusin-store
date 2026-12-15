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

func TestPendingWBGalleryReadOnly(t *testing.T) {
	article := "seller"
	req := ce.Request{ProductID: 1, VariantID: 2, ExistingID: "55", Action: "update", Barcode: "site"}
	req.Channel.Article = &article
	h := req
	h.Action = "updating"
	h.Barcode = "wb"
	p := ce.Progress{Stage: ce.WBLinkedGalleryReadback, UpdateRequest: &h, IDs: ce.RemoteIDs{ProductID: "55", OfferID: article, Barcode: "wb"}}
	raw, _ := json.Marshal(req)
	test := func(next ce.Request, valid bool) {
		t.Helper()
		buf, _ := json.Marshal(next)
		got, ok := wbCurrentUpdate(1, 2, "needs_attention", "", "55", article, raw, buf, editorPublicationFingerprint("wb", buf), p)
		if ok != valid || ok && got.Description != next.Description {
			t.Fatal("unexpected pending check", ok)
		}
	}
	req.Description = "latest"
	test(req, true)
	other := req
	other.ExistingID = "56"
	test(other, false)
	other = req
	other.Action = "create"
	test(other, false)
	other = req
	other.Price = &ce.PriceRequest{}
	test(other, false)
	other = req
	other.Channel.ReplaceLink = true
	test(other, false)
	other = req
	other.Channel.Gallery = &[]string{"x"}
	test(other, false)
	h.Barcode = "different"
	test(req, false)
}
