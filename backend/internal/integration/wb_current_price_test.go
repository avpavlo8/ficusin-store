package integration

import (
	"net/http"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestCurrentWBReadOnlyPrice(t *testing.T) {
	p := NewMockCatalog()
	mock := p.Executor.client.Transport.(*catalogMockTransport)
	reads := 0
	p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/content/v2/get/cards/list":
		case "/api/v2/list/goods/filter":
			if req.Method != "GET" || req.URL.Query().Get("filterNmID") != "900701130" {
				t.Fatal(req.URL)
			}
			reads++
		default:
			t.Fatal("unexpected write", req.URL)
		}
		return mock.RoundTrip(req)
	})
	r := cardFixture("wb")
	r.Action, r.ExistingID = "updating", "900701130"
	article := r.SellerArticle("wb")
	ids := ce.RemoteIDs{ProductID: r.ExistingID, OfferID: article, Barcode: "2049809422178"}
	s := ce.Progress{Stage: ce.CurrentGalleryCheck, CheckSitePhotos: r.Images, IDs: ids, UpdateRequest: &r, CheckWBPrice: &ce.WBInitialPrice{BaseRubles: 8335}}
	for _, tc := range []struct {
		barcode      string
		base, price  float64
		want, status string
	}{
		{"wrong", 8335, 8335, "штрихкод", "needs_attention"},
		{ids.Barcode, 8335, 7603, "полную цену", "needs_attention"},
		{ids.Barcode, 7603, 7603, "7603.00", "synced"},
		{ids.Barcode, 8335, 8335, "скидки WB сверены", "synced"},
	} {
		mock.cards["wb:"+article] = mockCard{ID: 900701130, Offer: article, Images: r.Images, Barcode: tc.barcode, BasePrice: tc.base, Price: tc.price}
		got, err := p.Advance(t.Context(), "wb", r, s)
		if err != nil || got.Status != tc.status || !strings.Contains(got.Message, tc.want) {
			t.Fatalf("read-only: %+v %v", got, err)
		}
	}
	if reads != 3 {
		t.Fatalf("price reads %d", reads)
	}
}
