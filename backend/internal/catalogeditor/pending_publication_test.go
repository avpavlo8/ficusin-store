package catalogeditor

import "testing"

func TestPendingPublicationDoesNotDiscardUnknownCreation(t *testing.T) {
	before := Request{ProductID: 11, VariantID: 12, Action: "create", Barcode: "2000000000015", Marketplace: Marketplace{Article: "same"}, Channel: Channel{Mode: "create"}}
	next := before
	next.Marketplace.TNVED = "0601109000"
	for _, scenario := range []struct {
		name, channel, status string
		progress              Progress
		want                  bool
	}{
		{"WB preflight rejected", "wb", "failed", Progress{Stage: "check"}, true},
		{"WB accepted upload unknown", "wb", "failed", Progress{Stage: "reconcile", CreateAttempted: true}, false},
		{"WB ambiguous", "wb", "failed", Progress{Stage: "reconcile", CreateAttempted: true, Ambiguous: true}, false},
		{"still processing", "wb", "queued", Progress{}, false},
		{"Ozon rejected draft", "ozon", "failed", Progress{Stage: "ozon-poll", CreateAttempted: true, TaskID: 123}, true},
		{"Ozon lost create response", "ozon", "failed", Progress{Stage: "reconcile", CreateAttempted: true, Ambiguous: true}, true},
		{"Ozon lost corrected import response", "ozon", "failed", Progress{Stage: "ozon-reapply-unknown", CreateAttempted: true, ReapplyPayload: true, Ambiguous: true, IDs: RemoteIDs{ProductID: "known"}}, false},
		{"Ozon interrupted corrected import", "ozon", "failed", Progress{Stage: "update", CreateAttempted: true, ReapplyPayload: true, Ambiguous: true, IDs: RemoteIDs{ProductID: "known"}}, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			got, ok := PendingPublicationProgress(scenario.channel, scenario.status, before, next, scenario.progress)
			if ok != scenario.want {
				t.Fatalf("promotion=%t want %t", ok, scenario.want)
			}
			if ok && scenario.channel == "ozon" && (!got.CreateAttempted || !got.ReapplyPayload || got.Stage != "reconcile") {
				t.Fatal("pending Ozon revision lost read-before-update receipt")
			}
		})
	}
	other := next
	other.VariantID++
	if _, ok := PendingPublicationProgress("wb", "failed", before, other, Progress{}); ok {
		t.Fatal("pending revision moved to another variant")
	}
	native := Request{ProductID: 11, VariantID: 12}
	if _, ok := PendingPublicationProgress("saby", "synced", native, native, Progress{}); !ok {
		t.Fatal("native Saby revision incorrectly required a marketplace article")
	}
}

func TestPendingWBGalleryRevisionRequiresNewSelectionOnSameCard(t *testing.T) {
	oldPhotos, newPhotos := []string{"old-slot"}, []string{"source"}
	old := Request{ProductID: 11, VariantID: 12, Action: "update", ExistingID: "321", Barcode: "2000000000015", Marketplace: Marketplace{Article: "seller"}, Channel: Channel{Gallery: &oldPhotos, GalleryBase: &GalleryBaseline{ProductID: "321", OfferID: "seller", Photos: oldPhotos}}}
	verified := old
	verified.Action = "updating"
	for _, tc := range []struct {
		name   string
		modify func(*Request, *Progress)
		ok     bool
	}{
		{"fresh selection", nil, true},
		{"same choice after rereading changed WB slot", func(r *Request, p *Progress) {
			r.Channel.Gallery = &oldPhotos
			r.Images = oldPhotos
			base := *r.Channel.GalleryBase
			base.PhotoSources = []string{"refreshed-immutable-copy"}
			r.Channel.GalleryBase = &base
		}, true},
		{"same selection", func(r *Request, p *Progress) { r.Channel.Gallery = &oldPhotos; r.Images = oldPhotos }, false},
		{"unrelated identity", func(r *Request, p *Progress) { r.ExistingID = "322" }, false},
		{"uncertain receipt", func(r *Request, p *Progress) { p.Ambiguous = true }, false},
		{"creation", func(r *Request, p *Progress) { r.Action = "create" }, false},
		{"unverified projection", func(r *Request, p *Progress) { r.Images = oldPhotos }, false},
		{"preserve only", func(r *Request, p *Progress) { r.PreserveChannelGallery = true }, false},
		{"other attention", func(r *Request, p *Progress) { p.Stage = "verify" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := old
			next.Channel.Gallery = &newPhotos
			next.Images = newPhotos
			p := Progress{Stage: GalleryConflictStage, UpdateRequest: &verified, IDs: RemoteIDs{ProductID: "321", OfferID: "seller"}}
			if tc.modify != nil {
				tc.modify(&next, &p)
			}
			got, ok := PendingPublicationProgress("wb", "needs_attention", old, next, p)
			if ok != tc.ok || got.Stage != "" || got.UpdateRequest != nil {
				t.Fatalf("promotion=%t receipt=%+v", ok, got)
			}
		})
	}
}

func TestPendingOzonGalleryCanFollowSkippedUpdateOnSameCard(t *testing.T) {
	oldPhotos, newPhotos := []string{"old-photo"}, []string{"new-photo"}
	old := Request{ProductID: 11, VariantID: 12, Action: "update", ExistingID: "seller", Barcode: "2000000000015", Marketplace: Marketplace{Article: "seller"}, Channel: Channel{Gallery: &oldPhotos}}
	receipt := Progress{Stage: OzonImportSkipped, IDs: RemoteIDs{ProductID: "321", OfferID: "seller"}}
	next := old
	next.Images = newPhotos
	next.Channel.Gallery = &newPhotos
	next.Channel.GalleryBase = &GalleryBaseline{ProductID: "321", OfferID: "seller", Photos: oldPhotos}
	if _, ok := PendingPublicationProgress("ozon", "needs_attention", old, next, receipt); !ok {
		t.Fatal("terminal skipped update blocked an explicit newer gallery for the same card")
	}
	poll := receipt
	poll.Stage = "ozon-poll"
	if _, ok := PendingPublicationProgress("ozon", "needs_attention", old, next, poll); ok {
		t.Fatal("unknown import result released the pending gallery")
	}
	next.Channel.GalleryBase.ProductID = "322"
	if _, ok := PendingPublicationProgress("ozon", "needs_attention", old, next, receipt); ok {
		t.Fatal("pending gallery targeted a different card")
	}
}
