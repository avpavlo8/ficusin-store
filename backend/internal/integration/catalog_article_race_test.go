package integration

import (
	"context"
	"net/http"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestEditorArticleRechecksBeforeLinkAndCreate(t *testing.T) {
	for _, ch := range []string{"ozon", "wb"} {
		t.Run(ch, func(t *testing.T) {
			p := NewMockCatalog()
			transport := p.Executor.client.Transport.(*catalogMockTransport)
			uncertain := false
			writes := 0
			p.Executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/v3/product/import" || r.URL.Path == "/content/v2/cards/upload" || r.URL.Path == "/content/v2/cards/update" {
					writes++
				}
				if uncertain {
					return nil, context.DeadlineExceeded
				}
				return transport.RoundTrip(r)
			})
			r := cardFixture(ch)
			want := "selected-article"
			r.Channel.Article = &want
			r.Channel.Mode = "link"
			r.Action = "link"
			r.Channel.ExistingID = "701"
			if ch == "ozon" {
				r.Channel.ExistingID = "id:701"
			}
			checkLink := func(ok bool) {
				t.Helper()
				got, err := p.Advance(t.Context(), ch, r, ce.Progress{})
				if ok {
					if err != nil || got.Status != "linked" || got.Progress.IDs.ProductID != "701" || got.Progress.IDs.OfferID != want {
						t.Fatalf("incorrect link: %+v, %v", got, err)
					}
				} else if err == nil || got.Progress.IDs.ProductID != "" {
					t.Fatalf("stale link accepted: %+v, %v", got, err)
				}
				if writes != 0 {
					t.Fatal("attempt to write while connecting an existing card")
				}
			}
			checkLink(false)
			uncertain = true
			checkLink(false)
			uncertain = false
			transport.cards[ch+":other"] = mockCard{ID: 701, Offer: "other"}
			checkLink(false)
			delete(transport.cards, ch+":other")
			transport.cards[ch+":"+want] = mockCard{ID: 702, Offer: want}
			checkLink(false)
			transport.cards[ch+":"+want] = mockCard{ID: 701, Offer: want}
			checkLink(true)
			delete(transport.cards, ch+":"+want)
			r.Channel.Mode = "create"
			r.Action = "create"
			checked, err := p.Advance(t.Context(), ch, r, ce.Progress{})
			if err != nil || checked.Progress.Stage != "create" {
				t.Fatalf("initial absence not confirmed: %+v, %v", checked, err)
			}
			uncertain = true
			ambiguous, err := p.Advance(t.Context(), ch, r, checked.Progress)
			if err == nil || ambiguous.Progress.Stage != "check" || ambiguous.Progress.CreateAttempted || writes != 0 {
				t.Fatalf("failed final read turned into a create: %+v %v", ambiguous, err)
			}
			uncertain = false
			transport.cards[ch+":"+want] = mockCard{ID: 703, Offer: want, Barcode: "different", Price: 735}
			raced, err := p.Advance(t.Context(), ch, r, checked.Progress)
			if err != nil || raced.Status != "failed" || writes != 0 || transport.cards[ch+":"+want].Price != 735 {
				t.Fatalf("raced create overwrote existing card: %+v writes=%d err=%v", raced, writes, err)
			}
		})
	}
}
