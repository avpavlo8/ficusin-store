package integration

import (
	"context"
	"net/http"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestEditorSaveReadbackConfirmsMatchingWBAndOzonWithoutWritingAgain(t *testing.T) {
	for _, ch := range []string{"wb", "ozon"} {
		t.Run(ch, func(t *testing.T) {
			ctx := context.Background()
			p := NewMockCatalog()
			r := cardFixture(ch)
			var s ce.Progress
			for range 20 {
				result, err := p.Advance(ctx, ch, r, s)
				if err != nil {
					t.Fatal(err)
				}
				s = result.Progress
				if result.Status == "created" {
					break
				}
			}
			if s.IDs.ProductID == "" {
				t.Fatal("missing test card")
			}
			r.Action = "update"
			r.ExistingID = s.IDs.OfferID
			if ch == "wb" {
				r.ExistingID = s.IDs.ProductID
			}
			// Read a canonical snapshot. Also exercise the platform's read of the
			// exact seller offer and internal product identity on each Save.
			current, ids, err := p.hydrateCatalogUpdate(ctx, ch, ce.Request{ExistingID: r.ExistingID})
			if err != nil {
				t.Fatal(err)
			}
			r.Images = ids.Gallery.Photos
			s = ce.Progress{Stage: "verify-gallery-on-save", Ambiguous: true, IDs: ids, UpdateRequest: &current}
			result, err := p.Advance(ctx, ch, r, s)
			if err != nil || result.Status != "synced" || result.Progress.Ambiguous {
				t.Fatalf("matching card not confirmed: %+v %v", result, err)
			}
			s.IDs.ProductID = "unrelated"
			result, err = p.Advance(ctx, ch, r, s)
			if err != nil || result.Status != "needs_attention" {
				t.Fatalf("wrong card confirmed: %+v %v", result, err)
			}
			s.IDs = ids
			if ch == "ozon" {
				current.Description = "description from a different import"
				result, err = p.Advance(ctx, ch, r, s)
				if err != nil || result.Status != "needs_attention" {
					t.Fatalf("partial import marked complete: %+v %v", result, err)
				}
			}
		})
	}
}

func TestLostWBContentReplyNeverRepeatsWrite(t *testing.T) {
	ctx := context.Background()
	p := NewMockCatalog()
	r := cardFixture("wb")
	var state ce.Progress
	for range 20 {
		result, err := p.Advance(ctx, "wb", r, state)
		if err != nil {
			t.Fatal(err)
		}
		state = result.Progress
		if result.Status == "created" {
			break
		}
	}
	r.Action, r.ExistingID = "update", state.IDs.ProductID
	initial, err := p.Advance(ctx, "wb", r, ce.Progress{})
	if err != nil {
		t.Fatal(err)
	}
	transport := p.Executor.client.Transport
	writes := 0
	p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/content/v2/cards/update" {
			writes++
			return nil, context.DeadlineExceeded
		}
		return transport.RoundTrip(req)
	})
	next, err := p.Advance(ctx, "wb", r, initial.Progress)
	if err != nil || next.Progress.Stage != "wb-content-readback" {
		t.Fatalf("timeout: %+v %v", next, err)
	}
	for range 2 {
		res, err := p.Advance(ctx, "wb", r, next.Progress)
		if err != nil || res.Progress.Stage == "update" {
			t.Fatalf("readback: %+v %v", res, err)
		}
	}
	if writes != 1 {
		t.Fatalf("card writes = %d, want 1", writes)
	}
}
