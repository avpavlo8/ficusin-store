package integration

import (
	"encoding/json"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func ozonSellerFixture(t *testing.T) (*CatalogPublisher, *catalogMockTransport, string) {
	t.Helper()
	p := NewMockCatalog()
	r := cardFixture("ozon")
	var s ce.Progress
	for range 20 {
		result, err := p.Advance(t.Context(), "ozon", r, s)
		if err != nil {
			t.Fatal(err)
		}
		s = result.Progress
		if result.Status == "created" {
			return p, p.Executor.client.Transport.(*catalogMockTransport), s.IDs.OfferID
		}
	}
	t.Fatal("missing card")
	return nil, nil, ""
}
func TestOzonOverfullSellerGalleryNoWrite(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	card := m.cards["ozon:"+id]
	for len(card.Images) < 17 {
		card.Images = append(card.Images, fmt.Sprintf("https://images.example.test/%d.jpg", len(card.Images)))
	}
	m.cards["ozon:"+id] = card
	serial := m.serial
	r := ce.Request{Action: "update", ExistingID: id, Images: []string{"https://images.example.test/new.jpg"}}
	for _, expected := range []string{"synced", "needs_attention"} {
		result, err := p.Advance(t.Context(), "ozon", r, ce.Progress{})
		if err != nil || result.Status != "queued" {
			t.Fatal(err, result)
		}
		result, err = p.Advance(t.Context(), "ozon", r, result.Progress)
		if err != nil || result.Status != expected || m.serial != serial {
			t.Fatalf("expected %s, got %+v %v", expected, result, err)
		}
		name := "Изменённое название"
		r.Channel.Name = &name
	}
}
func TestOzonAnnotationLineEndings(t *testing.T) {
	values := func(s string) []map[string]any { return []map[string]any{{"value": s}} }
	if !sameOzonAnnotation(values("a\r\nb"), values("a\nb")) || !sameOzonAnnotation(values("a b"), values("a\nb")) || sameOzonAnnotation(values("ab"), values("a\nb")) {
		t.Fatal("annotation mismatch")
	}
}
func TestOzonModerationReadback(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	r := ce.Request{Action: "update", ExistingID: id, ProductID: 2, VariantID: 3}
	h, ids, err := p.hydrateCatalogUpdate(t.Context(), "ozon", r)
	if err != nil {
		t.Fatal(err)
	}
	h.Images = ids.Gallery.Photos
	s := ce.Progress{Stage: ce.OzonModerationReadback, IDs: ids, UpdateRequest: &h, TaskID: 123}
	var reported string
	p.Executor.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v3/product/import" {
			t.Fatal("replayed rejection")
		}
		res, err := m.RoundTrip(req)
		if err == nil && req.URL.Path == "/v3/product/info/list" {
			data, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			raw := strings.Replace(string(data), "Локальный тест", "Продаётся", 1)
			res.Body = io.NopCloser(strings.NewReader(strings.Replace(raw, `"statuses":`, reported+`"statuses":`, 1)))
		}
		return res, err
	})
	for _, test := range []struct{ data, status string }{
		{"", "needs_attention"}, {`"errors":[{"code":"DESCRIPTION_DECLINE"}],`, "needs_attention"}, {`"errors":[],`, "synced"},
	} {
		reported = test.data
		res, err := p.Advance(t.Context(), "ozon", r, s)
		if err != nil || res.Status != test.status {
			t.Fatalf("expected %s, got %+v %v", test.status, res, err)
		}
	}
	// Seller removed exactly the prohibited slide. Original receipt stays intact.
	h.Images = append(slices.Clone(h.Images), "https://s3.twcstorage.ru/ficusin-photos/products/c8b64259dfa17db4-large.jpg")
	h.Channel.Gallery = &h.Images
	count := len(h.Images)
	s.PhotoWrite, s.PhotoCount = h.Images, &count
	verified, verifyErr := p.Advance(t.Context(), "ozon", r, s)
	if verifyErr != nil || verified.Status != "synced" || len(verified.Progress.PhotoWrite) != count || *verified.Progress.PhotoCount != count {
		t.Fatal("failed to reconcile approved gallery", verified, verifyErr)
	}
	h.Images[0], h.Images[1] = h.Images[1], h.Images[0]
	verified, verifyErr = p.Advance(t.Context(), "ozon", r, s)
	if verifyErr != nil || verified.Status != "needs_attention" {
		t.Fatal("accepted a different seller cover", verified, verifyErr)
	}
	h.Images[0], h.Images[1] = h.Images[1], h.Images[0]
	h.Packaging.Height++
	res, err := p.Advance(t.Context(), "ozon", r, s)
	if err != nil || res.Status != "needs_attention" {
		t.Fatal("masked packaging mismatch", res, err)
	}
}

func TestOzonFullGalleryKeepsCoverAndAllPhotos(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	key := "ozon:" + id
	card := m.cards[key]
	for len(card.Images) < ozonCatalogPhotoLimit {
		card.Images = append(card.Images, fmt.Sprintf("https://images.example.test/%d.jpg", len(card.Images)))
	}
	video := []any{map[string]any{"attributes": []any{map[string]any{
		"id": float64(999666), "complex_id": float64(10002), "values": []any{map[string]any{"value": "https://images.example.test/video.mp4"}},
	}}}}
	card.Document["complex_attributes"] = video
	m.cards[key] = card
	serial := m.serial
	// The old first site photo is now the seller cover. A replacement must
	// not evict it, even when removing it would free a slot for the new photo.
	r := ce.Request{Action: "update", ExistingID: id, Images: []string{"https://images.example.test/new.jpg"}}
	for _, want := range []int64{serial, serial + 1} {
		s := ce.Progress{Stage: "check", SitePhotos: &ce.SitePhotoBaseline{Before: card.Images[:1]}}
		var res ce.Result
		var err error
		for range 12 {
			res, err = p.Advance(t.Context(), "ozon", r, s)
			if err != nil || res.Status != "queued" {
				break
			}
			raw, marshalErr := json.Marshal(res.Progress)
			s = ce.Progress{}
			if marshalErr != nil || json.Unmarshal(raw, &s) != nil {
				t.Fatal("failed to restore receipt")
			}
		}
		if err != nil || res.Status != "synced" || m.serial != want || !slices.Equal(card.Images, m.cards[key].Images) || !reflect.DeepEqual(video, m.cards[key].Document["complex_attributes"]) {
			t.Fatalf("unexpected import, lost cover or exceeded limit: %+v %v", res, err)
		}
		name := "Изменённое название"
		r.Channel.Name = &name
	}
}
func TestOzonSkippedDescriptionAfterTaskExpired(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	r := ce.Request{Action: "update", ExistingID: id}
	h, ids, err := p.hydrateCatalogUpdate(t.Context(), "ozon", r)
	if err != nil {
		t.Fatal(err)
	}
	_, current := h.CatalogContent()
	h.Images = ids.Gallery.Photos
	h.Description = "old"
	s := ce.Progress{Stage: ce.OzonImportSkipped, IDs: ids, UpdateRequest: &h, TaskID: 123, CurrentOzonDescription: current}
	p.Executor.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/product/import/info" {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"code":5,"message":"task not found id: 123"}`))}, nil
		}
		if req.URL.Path == "/v3/product/import" {
			t.Fatal("replayed import")
		}
		return m.RoundTrip(req)
	})
	result, err := p.Advance(t.Context(), "ozon", r, s)
	if err != nil || result.Status != "synced" || result.Progress.Stage != ce.OzonImportSkipped {
		t.Fatal(result, err)
	}
	h.Channel.Description = &h.Description
	result, err = p.Advance(t.Context(), "ozon", r, s)
	if err != nil || result.Status != "needs_attention" {
		t.Fatal("ignored explicit copy", result, err)
	}
}
func TestOzonQueuedSlidesOnlyRetainSellerCover(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	key := "ozon:" + id
	images := slices.Clone(m.cards[key].Images)
	slides := []string{"https://s3.twcstorage.ru/ficusin-photos/products/aeef859a70403ddf-large.jpg", "https://s3.twcstorage.ru/ficusin-photos/products/c8b64259dfa17db4-card.jpg"}
	r := ce.Request{Action: "update", ExistingID: id, Images: slides, Channel: ce.Channel{Gallery: &slides}}
	var s ce.Progress
	for range 12 {
		result, err := p.Advance(t.Context(), "ozon", r, s)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == "synced" && slices.Equal(images, m.cards[key].Images) && len(slides) == 2 {
			return
		}
		s = result.Progress
	}
	t.Fatal("seller cover or photos changed")
}
