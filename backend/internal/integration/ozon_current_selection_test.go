package integration

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestOzonModeratedGalleryUsesCurrentSelectionWithoutWriting(t *testing.T) {
	p, m, id := ozonSellerFixture(t)
	card := m.cards["ozon:"+id]
	for len(card.Images) < 12 {
		card.Images = append(card.Images, fmt.Sprintf("https://images.example.test/%d.jpg", len(card.Images)))
	}
	m.cards["ozon:"+id] = card
	r := ce.Request{Action: "update", ExistingID: id, ProductID: 2, VariantID: 3}
	h, ids, err := p.hydrateCatalogUpdate(t.Context(), "ozon", r)
	if err != nil {
		t.Fatal(err)
	}
	old := append(slices.Clone(card.Images), "extra1", "extra2", "extra3")
	h.Images = old
	count := len(old)
	s := ce.Progress{Stage: ce.OzonModerationReadback, IDs: ids, UpdateRequest: &h, TaskID: 123, PhotoCount: &count,
		OzonSelectPhotos: true, PhotoWrite: old, CheckSitePhotos: slices.Clone(card.Images[1:9])}
	slices.Reverse(s.CheckSitePhotos)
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
			res.Body = io.NopCloser(strings.NewReader(strings.Replace(raw, `"statuses":`, `"errors":[],"statuses":`, 1)))
		}
		return res, err
	})
	check := func(expected string) {
		t.Helper()
		res, err := p.Advance(t.Context(), "ozon", r, s)
		if err != nil || res.Status != expected || *res.Progress.PhotoCount != 15 || !slices.Equal(res.Progress.PhotoWrite, old) {
			t.Fatalf("expected %s, got %+v %v", expected, res, err)
		}
	}
	check("synced")
	s.CheckSitePhotos[0] = "https://images.example.test/not-present.jpg"
	check("needs_attention")
	s.CheckSitePhotos = slices.Clone(card.Images[1:9])
	card.Images[0], card.Images[1] = card.Images[1], card.Images[0]
	check("needs_attention")
	card.Images[0], card.Images[1] = card.Images[1], card.Images[0]
	h.Packaging.Width++
	check("needs_attention")
	h.Packaging.Width--
	s.CheckSitePhotos = nil
	check("needs_attention")
}
