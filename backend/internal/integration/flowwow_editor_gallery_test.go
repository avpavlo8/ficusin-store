package integration

import (
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"slices"
	"testing"
)

func TestFlowwowPublishesOnlyFirstSixAndVerifiesOrderWithoutResending(t *testing.T) {
	client := NewMockFlowwowClient()
	store := client.client.Transport.(*flowwowMockTransport)
	writes := 0
	client.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/apiseller/products/create", "/apiseller/products/update":
			writes++
		}
		return store.RoundTrip(r)
	})
	r := flowwowFixtureRequest()
	for i := 1; i <= 7; i++ {
		r.Images = append(r.Images, fmt.Sprintf("https://images.example.test/photo-%d.jpg", i))
	}
	r.Action = "create"
	advance := func(p ce.Progress) ce.Result {
		t.Helper()
		out, e := client.Advance(t.Context(), "flowwow", r, p)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	for _, action := range []string{"create", "update"} {
		r.Action = action
		var initial ce.Progress
		if action == "update" {
			initial.SitePhotos = &ce.SitePhotoBaseline{Before: slices.Clone(r.Images)}
			// Drop the former cover, reverse two photos, and pull the seventh into view.
			r.Images = append([]string{r.Images[2], r.Images[1]}, r.Images[3:]...)
			r.Images = append(r.Images, "https://images.example.test/outside-six.jpg")
		}
		p := advance(initial).Progress
		p = advance(p).Progress
		card := store.cards[r.SKU]
		if p.Stage != "verify" || !slices.Equal(card.Images, r.Images[:6]) {
			t.Fatalf("%s wrote %v, progress %+v", action, card.Images, p)
		}
		before := writes
		card.Images = slices.Clone(card.Images)
		card.Images[0], card.Images[1] = card.Images[1], card.Images[0]
		store.cards[r.SKU] = card
		pending := advance(p)
		if pending.Status != "queued" || pending.Progress.Stage != "verify" {
			t.Fatalf("confirmed wrong order: %+v", pending)
		}
		card.Images = slices.Clone(r.Images[:6])
		store.cards[r.SKU] = card
		out := advance(pending.Progress)
		if out.Status != "synced" || writes != before || before == 0 {
			t.Fatalf("%s readback status=%s writes=%d before=%d", action, out.Status, writes, before)
		}
	}
}
