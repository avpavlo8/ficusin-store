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

func TestWBCheckCurrentUsesLinkedBarcodeAndCurrentPhotos(t *testing.T) {
	article := "филодендрон оранж."
	ids := ce.RemoteIDs{ProductID: "788219208", OfferID: article, Barcode: "2048625253058"}
	n := 10
	r := ce.Request{Action: "update", ProductID: 223, VariantID: 223, ExistingID: ids.ProductID, Barcode: "2000000000978", Channel: ce.Channel{Article: &article}}
	oldPhotos := []string{"https://example.test/old.jpg"}
	r.Channel.Gallery = &oldPhotos
	h := r
	h.Action, h.Barcode = "updating", ids.Barcode
	p := ce.Progress{Stage: ce.WBLinkedGalleryReadback, PhotoCount: &n, IDs: ids, UpdateRequest: &h, Ambiguous: true}
	raw, _ := json.Marshal(r)
	check := func() (*ce.Request, bool) {
		return wbCurrentUpdate(223, 223, "needs_attention", "В карточке 8 фото, ожидалось 10. Проверьте галерею в кабинете Wildberries.", ids.ProductID, article, raw, nil, "", p)
	}
	if got, ok := check(); !ok || got.Channel.Gallery != nil || got.Barcode != r.Barcode || h.Channel.Gallery == nil {
		t.Fatalf("old selection replay: %+v", got)
	}
	r.Channel.Article = nil
	r.Marketplace.Article = "shared-ozon"
	raw, _ = json.Marshal(r)
	if got, ok := check(); !ok || got.SellerArticle("wb") != article {
		t.Fatal("shared Ozon identifier used as WB article")
	}
	h.Barcode = "wrong"
	if _, ok := check(); ok {
		t.Fatal("different seller barcode")
	}
	h.Barcode = ids.Barcode
	r.ExistingID = "another"
	raw, _ = json.Marshal(r)
	if _, ok := check(); ok {
		t.Fatal("different destination")
	}
}

func TestWBCheckPriceRelinkIdentity(t *testing.T) {
	article, old := "самшит 25", "старый артикул"
	ids := ce.RemoteIDs{ProductID: "900701130", OfferID: article, Barcode: "2049809422178"}
	r := ce.Request{Action: "update", ProductID: 81, VariantID: 81, ExistingID: ids.ProductID, Barcode: "2000000001142", Channel: ce.Channel{Article: &article}}
	h := r
	h.Action, h.Barcode, h.Channel.Article = "updating", ids.Barcode, &old
	p := ce.Progress{Stage: "price", IDs: ids, UpdateRequest: &h}
	check := func() bool {
		raw, _ := json.Marshal(r)
		_, ok := wbCurrentUpdate(81, 81, "needs_attention", "Связь WB изменилась. Цена не отправлялась", ids.ProductID, article, raw, nil, "", p)
		return ok
	}
	if !check() {
		t.Fatal("same nmID and barcode, latest explicit seller article")
	}
	p.Stage, p.CheckWBUpdate = ce.CurrentGalleryCheck, &r
	if !check() {
		t.Fatal("read-only retry blocked after a temporary read failure")
	}
	p.Stage, p.CheckWBUpdate = "price", nil
	h.Barcode = "wrong"
	if check() {
		t.Fatal("another seller barcode")
	}
	h.Barcode = ids.Barcode
	h.ExistingID = "other"
	if check() {
		t.Fatal("another nmID")
	}
	h.ExistingID = ids.ProductID
	r.Channel.Article = &old
	if check() {
		t.Fatal("stale article")
	}
}
