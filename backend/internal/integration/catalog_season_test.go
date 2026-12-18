package integration

import (
	"context"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"reflect"
	"testing"
)

func TestExistingCardsReceiveOnlySeasonPackaging(t *testing.T) {
	for _, ch := range []string{"wb", "ozon"} {
		t.Run(ch, func(t *testing.T) {
			p := NewMockCatalog()
			r := cardFixture(ch)
			run := func(req ce.Request) ce.Progress {
				t.Helper()
				s := ce.Progress{}
				for range 16 {
					x, e := p.Advance(context.Background(), ch, req, s)
					if e != nil {
						t.Fatal(s.Stage, e)
					}
					s = x.Progress
					if x.Status == "created" || x.Status == "synced" {
						return s
					}
					if x.Status != "queued" {
						t.Fatal(x)
					}
				}
				t.Fatal("did not verify packaging")
				return s
			}
			initial := run(r)
			existing := initial.IDs.OfferID
			if ch == "wb" {
				existing = initial.IDs.ProductID
			}
			before, _, err := p.hydrateCatalogUpdate(context.Background(), ch, ce.Request{ExistingID: existing})
			if err != nil {
				t.Fatal(err)
			}
			desired := ce.Packaging{Season: "winter", Length: 31, Width: 21, Height: 41, Weight: 1250}
			req := ce.Request{ProductID: r.ProductID, VariantID: r.VariantID, Action: "update", PackagingOnly: true, ExistingID: existing, Packaging: desired}
			end := run(req)
			if end.IDs.ProductID != initial.IDs.ProductID {
				t.Fatal("identity changed")
			}
			got, _, e := p.hydrateCatalogUpdate(context.Background(), ch, ce.Request{ExistingID: existing})
			if e != nil || !catalogPackagingMatches(got.Packaging, desired, ch) {
				t.Fatal(got.Packaging, e)
			}
			match, err := p.CheckSeasonPackaging(t.Context(), ch, existing, desired)
			if err != nil || !match {
				t.Fatal(match, err)
			}
			same, err := p.Advance(t.Context(), ch, req, ce.Progress{})
			if err != nil || same.Status != "synced" || same.Progress.UpdateRequest != nil {
				t.Fatal(same, err)
			}
			changed := desired
			changed.Height++
			if match, err = p.CheckSeasonPackaging(t.Context(), ch, existing, changed); err != nil || match {
				t.Fatal(match, err)
			}
			before.Packaging = got.Packaging
			if !reflect.DeepEqual(before, got) {
				t.Fatalf("non-packaging content changed: before=%+v after=%+v", before, got)
			}
		})
	}
}
