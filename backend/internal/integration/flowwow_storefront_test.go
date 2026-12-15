package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestFlowwowStorefrontGalleryPublicEvidence(t *testing.T) {
	const home = "https://flowwow.com/plants-flowers/test-slug/"
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg"
	const detail = "https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg"
	const head = `<html><head><link rel="canonical" href="` + home + `"><meta property="og:url" content="` + home + `"><meta property="og:title" content="Аглаонема Сильвер Бей — купить в Рязани"><meta property="og:image" content="` + cover + `">`
	const linked = `<script type="application/ld+json">{"@graph":[{"@type":"Product","name":"Аглаонема Сильвер Бей","url":"` + home + `","image":["` + cover + `",{"@type":"ImageObject","url":"` + detail + `"}]}]}</script>`
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"social preview", head + "</head>", []string{cover}},
		{"identified product", head + linked + "</head>", []string{cover, detail}},
		{"structured only", "<html><head>" + linked + "</head>", []string{cover, detail}},
		{"wrong canonical", strings.Replace(head, "test-slug", "other-item", 1) + "</head>", nil},
		{"wrong product name", strings.Replace(head, "Аглаонема", "Кактус", 1) + "</head>", nil},
		{"outside CDN", strings.Replace(head, "content2.flowwow-images.com", "images.example.com", 1) + "</head>", nil},
		{"contradictory structured cover", head + strings.Replace(linked, cover, "https://content2.flowwow-images.com/data/flowers/1000x1000/19/other.jpg", 1) + "</head>", nil},
		{"challenge", head + "<title>Just a moment...</title></head>", nil},
		{"challenge form", head + `</head><body><form action="/captcha/check"></form></body>`, nil},
		{"unfinished metadata", head, nil},
		{"wrong page type", head + `<meta property="og:type" content="article"></head>`, nil},
		{"conflicting names", head + `<meta property="og:title" content="Другой товар"></head>`, nil},
		{"unidentified gallery", `<html><head><meta property="og:image" content="` + cover + `"></head></html>`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewFlowwowClient("private-token", "123")
			count := 0
			c.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				count++
				if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" || req.URL.RawQuery != "" || req.Method != "GET" {
					t.Fatalf("unexpected public request: %v %v", req.URL, req.Header)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			got := c.storefrontGallery(t.Context(), &FlowwowProduct{Name: "Аглаонема Сильвер Бей", URL: home})
			if count != 1 || !slices.Equal(got, tc.want) {
				t.Fatalf("requests=%d, got=%v want=%v", count, got, tc.want)
			}
		})
	}
}

func TestFlowwowStorefrontRestrictedTransport(t *testing.T) {
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/11/test.jpg"
	const final = "https://flowwow.com/plants-flowers/test-slug/"
	const body = `<html><head><link rel=canonical href="` + final + `"><meta property="og:title" content="Тест"><meta property="og:image" content="` + cover + `"></head></html>`
	for _, tc := range []struct {
		name, start, next string
		status, requests  int
		want              string
	}{
		{"bare slug and canonical redirect", "test-slug", final, 200, 2, cover},
		{"direct relative path", "/plants-flowers/test-slug/", "", 200, 1, cover},
		{"third party redirect", "test-slug", "https://evil.example/plants-flowers/test-slug/", 200, 1, ""},
		{"other product redirect", "test-slug", "https://flowwow.com/plants-flowers/other-item/", 200, 1, ""},
		{"challenge redirect", "test-slug", "https://flowwow.com/captcha/test-slug/", 200, 1, ""},
		{"loop", "test-slug", "https://flowwow.com/flowers/test-slug/", 200, 3, ""},
		{"403", final, "", 403, 1, ""},
		{"foreign host", "https://example.com/flowers/test-slug/", "", 200, 0, ""},
		{"protocol relative", "//example.com/test-slug", "", 200, 0, ""},
		{"credentials", "https://u@flowwow.com/flowers/test-slug/", "", 200, 0, ""},
		{"oversize", final, "", 200, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewFlowwowClient("private", "7")
			requests := 0
			c.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.Host != "flowwow.com" {
					t.Fatal(req.URL)
				}
				resp := &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}
				if tc.next != "" && (requests == 1 || tc.name == "loop") {
					resp.StatusCode = 302
					resp.Header.Set("Location", tc.next)
				}
				if tc.name == "oversize" {
					resp.ContentLength = flowwowPageLimit + 1
				}
				return resp, nil
			})}
			var got string
			if images := c.storefrontGallery(t.Context(), &FlowwowProduct{Name: "Тест", URL: tc.start}); len(images) > 0 {
				got = images[0]
			}
			if got != tc.want || requests != tc.requests {
				t.Fatalf("got=%q requests=%d", got, requests)
			}
		})
	}
}

func TestFlowwowPreservesPublicCoverWhenSellerListsItLast(t *testing.T) {
	const home = "https://flowwow.com/plants-flowers/test-slug/"
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg"
	const detail = "https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg"
	store := NewFlowwowClient("private", "7")
	const name = "Аглаонема"
	card := &FlowwowProduct{Name: name, URL: home, Images: []string{detail, cover}}
	for _, tc := range []struct {
		name, og string
		known    bool
	}{{"public preview", strings.Replace(cover, "1000x1000", "600x600", 1), true}, {"unknown cover", detail + "-other", false}} {
		t.Run(tc.name, func(t *testing.T) {
			store.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				body := `<html><head><link rel="canonical" href="` + home + `"><meta property="og:title" content="` + name + `"><meta property="og:image" content="` + tc.og + `"></head></html>`
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			list, known := store.editorGallery(t.Context(), card)
			if list == nil || known != tc.known || known && !slices.Equal(*list, []string{cover, detail}) || !known && !slices.Equal(*list, card.Images) {
				t.Fatalf("cover evidence: %v %+v", known, list)
			}
		})
	}
}

func TestFlowwowUnconfirmedCoverRequiresExplicitGallery(t *testing.T) {
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	r := flowwowFixtureRequest()
	r.Action = "update"
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg"
	const detail = "https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg"
	initial := []string{detail, cover}
	mock.cards[r.SKU] = FlowwowProduct{ProductID: 123, OfferID: r.SKU, Images: initial, Name: "Прежнее название", Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Stock: 5}
	before, err := client.Advance(t.Context(), "flowwow", r, ce.Progress{})
	if err != nil || before.Progress.Stage != "update" {
		t.Fatal(before, err)
	}
	stopped, err := client.Advance(t.Context(), "flowwow", r, before.Progress)
	if err != nil || stopped.Progress.Stage != ce.GalleryConflictStage || stopped.Status != "needs_attention" || mock.cards[r.SKU].Name == r.Name {
		t.Fatalf("unconfirmed cover was submitted: %+v %v", stopped, err)
	}
	desired := []string{cover, detail}
	r.Images, r.Channel.Gallery = desired, &desired
	r.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: "123", OfferID: r.SKU, Photos: initial}
	out, err := client.Advance(t.Context(), "flowwow", r, before.Progress)
	if err != nil || out.Progress.Stage != "verify" || !slices.Equal(mock.cards[r.SKU].Images, desired) {
		t.Fatalf("explicit cover not applied: %+v %v", out, err)
	}
}

func TestFlowwowMatchingContentDoesNotRequireCoverReadForPreservedGallery(t *testing.T) {
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	r := flowwowFixtureRequest()
	r.Action = "update"
	live := []string{
		"https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg",
		"https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg",
	}
	card := FlowwowProduct{ProductID: 123, OfferID: r.SKU, Images: live, Name: r.Name, Description: r.Description,
		Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Stock: 5,
		Properties: map[string]any{"height": r.Channel.Attributes["height"]}}
	mock.cards[r.SKU] = card
	progress := ce.Progress{Stage: "update", IDs: ce.RemoteIDs{ProductID: "123", OfferID: r.SKU}}
	out, err := client.Advance(t.Context(), "flowwow", r, progress)
	if err != nil || out.Status != "synced" || out.Progress.PhotoCount != nil || !slices.Equal(mock.cards[r.SKU].Images, live) {
		t.Fatalf("matching card should need no write: %+v %v", out, err)
	}

	compare := progress
	compare.Stage = "flowwow-compare"
	r.ExistingID = r.SKU
	out, err = client.Advance(t.Context(), "flowwow", r, compare)
	if err != nil || out.Status != "synced" {
		t.Fatalf("read-only comparison: %+v %v", out, err)
	}
	t.Run("seller gallery above the current upload limit", func(t *testing.T) {
		original := mock.cards[r.SKU]
		defer func() { mock.cards[r.SKU] = original }()
		long := original
		long.Images = append(slices.Clone(live), "3.jpg", "4.jpg", "5.jpg", "6.jpg", "7.jpg")
		mock.cards[r.SKU] = long
		for _, step := range []ce.Progress{progress, compare} {
			out, err := client.Advance(t.Context(), "flowwow", r, step)
			if err != nil || out.Status != "synced" || out.Progress.PhotoCount != nil || !slices.Equal(mock.cards[r.SKU].Images, long.Images) {
				t.Fatalf("read-only %s: %+v %v", step.Stage, out, err)
			}
		}
	})
	changedPhotos := progress
	changedPhotos.SitePhotos = &ce.SitePhotoBaseline{Before: []string{"https://site.test/old.jpg"}}
	out, err = client.Advance(t.Context(), "flowwow", r, changedPhotos)
	if err != nil || out.Status != "needs_attention" || out.Message != ce.FlowwowUnknownCover {
		t.Fatalf("an unconfirmed gallery edit must remain blocked: %+v %v", out, err)
	}

	r.Name += " с изменением"
	r.ApplySiteName = true
	out, err = client.Advance(t.Context(), "flowwow", r, compare)
	if err != nil || out.Status != "needs_attention" || mock.cards[r.SKU].Name != card.Name {
		t.Fatalf("unexpected write: %+v %v", out, err)
	}
	out, err = client.Advance(t.Context(), "flowwow", r, progress)
	if err != nil || out.Status != "needs_attention" || out.Message != ce.FlowwowUnknownCover ||
		mock.cards[r.SKU].Name != card.Name || !slices.Equal(mock.cards[r.SKU].Images, live) {
		t.Fatalf("unknown cover must still block a full update: %+v %v", out, err)
	}
}

func TestFlowwowReplaysContentUsingObservedSellerGallery(t *testing.T) {
	const prefix = "https://content2.flowwow-images.com/data/flowers/"
	live := []string{prefix + "1000x1000/17/detail.jpg", prefix + "1000x1000/55/cover.jpg"}
	observed := []string{prefix + "524x524/55/cover.jpg", prefix + "524x524/17/detail.jpg"}
	for _, scenario := range []string{"preserve", "changed", "fresh", "locked", "next-save", "different-id"} {
		changedSinceObservation := scenario == "changed"
		client := NewMockFlowwowClient()
		mock := client.client.Transport.(*flowwowMockTransport)
		r := flowwowFixtureRequest()
		r.Action, r.ExistingID, r.ApplySiteName = "update", r.SKU, true
		r.Channel.Attributes["stock"] = 147
		card := FlowwowProduct{ProductID: 123, OfferID: r.SKU, Images: slices.Clone(live), Name: "Прежнее название",
			Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Stock: 5}
		expected := card.Stock
		if scenario == "fresh" {
			card.Stock = 0
			r.FreshFlowwowStock = 3
			expected = 3
		}
		if changedSinceObservation {
			card.Images[0] = prefix + "1000x1000/17/different.jpg"
		}
		mock.cards[r.SKU] = card
		n := len(observed)
		progress := ce.Progress{Stage: ce.FlowwowRetryObservedGallery, IDs: ce.RemoteIDs{ProductID: "123", OfferID: r.SKU},
			FlowwowObservedOrder: observed, PhotoCount: &n, PhotoWrite: observed}
		if scenario == "next-save" || scenario == "different-id" {
			delete(r.Channel.Attributes, "stock") // The service strips cached stock before ordinary saves.
			r.ProductID, r.VariantID = 5, 9
			progress.PhotoWrite = []string{live[1], live[0]}
			baseline := ce.CarrySitePhotos("flowwow", "synced", r, r, progress)
			if scenario == "different-id" {
				baseline.FlowwowProductID = "999"
			}
			progress = ce.Progress{Stage: "update", IDs: progress.IDs, SitePhotos: baseline}
			if scenario == "different-id" {
				out, err := client.Advance(t.Context(), "flowwow", r, progress)
				if err != nil || out.Status != "needs_attention" || mock.cards[r.SKU].Name != card.Name {
					t.Fatalf("transferred seller cover: %v %v", out.Message, err)
				}
				continue
			}
		}
		if scenario == "locked" {
			client.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "categories/subCategoryProperties") {
					return &http.Response{StatusCode: 423, Header: http.Header{"Retry-After": {"200"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				}
				if strings.HasSuffix(req.URL.Path, "products/update") {
					t.Fatal("unexpected write")
				}
				return mock.RoundTrip(req)
			})
			for attempt, want := range []string{"queued", "queued", "failed"} {
				out, err := client.Advance(t.Context(), "flowwow", r, progress)
				if err != nil || out.Status != want || out.Progress.Stage != ce.FlowwowRetryObservedGallery || out.Progress.LockedReads != attempt+1 || out.RetryAfter != 200*time.Second || !slices.Equal(out.Progress.FlowwowObservedOrder, observed) {
					t.Fatalf("locked read: %+v %v", out, err)
				}
				progress = out.Progress
			}
			continue
		}
		out, err := client.Advance(t.Context(), "flowwow", r, progress)
		if err != nil {
			t.Fatal(err)
		}
		got := mock.cards[r.SKU]
		if changedSinceObservation {
			if out.Status != "needs_attention" || out.Message != ce.FlowwowObservedGalleryMismatch ||
				out.Progress.PhotoCount != nil || got.Name != card.Name || !slices.Equal(got.Images, card.Images) {
				t.Fatalf("changed image set reached a write: %+v", out)
			}
			continue
		}
		if out.Progress.Stage != "verify" || got.Name != r.Name || got.Stock != expected ||
			!slices.Equal(got.Images, []string{live[1], live[0]}) {
			t.Fatalf("saved cover and remaining photo were not preserved: %+v, %v", out, got.Images)
		}
	}
}

func TestFlowwowUpdateRetainsSavedOrderWithUnconfirmedPublicCover(t *testing.T) {
	const remoteCover = "https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg"
	const remoteDetail = "https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg"
	want := []string{"https://site.test/cover.png", "https://site.test/detail.png"}
	photo := func(value color.Gray) []byte {
		frame := image.NewGray(image.Rect(0, 0, 8, 8))
		for i := range frame.Pix {
			frame.Pix[i] = value.Y
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, frame); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	first, second := photo(color.Gray{Y: 41}), photo(color.Gray{Y: 172})
	for _, scenario := range []string{"saved order", "manual update", "already matches", "changed frame", "replacement", "stale baseline", "different mapping", "edited selection"} {
		t.Run(scenario, func(t *testing.T) {
			client := NewMockFlowwowClient()
			mock := client.client.Transport.(*flowwowMockTransport)
			r := flowwowFixtureRequest()
			r.Action, r.PreserveChannelGallery, r.Images, r.Channel.Gallery = "update", true, slices.Clone(want), &want
			r.ExistingID = r.SKU
			live := []string{remoteDetail, remoteCover}
			mock.cards[r.SKU] = FlowwowProduct{ProductID: 123, OfferID: r.SKU, Images: slices.Clone(live), Name: "Прежнее название", Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Stock: 5}
			r.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: "123", OfferID: r.SKU, Photos: slices.Clone(live)}
			files := wbPhotoFiles{want[0]: first, want[1]: second, remoteCover: first, remoteDetail: second}
			switch scenario {
			case "changed frame", "replacement", "stale baseline":
				files[remoteDetail] = first
				if scenario == "stale baseline" {
					r.Channel.GalleryBase.Photos[0] = "https://site.test/stale.png"
				}
			case "different mapping":
				r.Channel.GalleryBase.ProductID = "124"
			case "edited selection":
				r.Images[0] = r.Images[1]
			}
			client.imageClient = files.client()
			progress := ce.Progress{Stage: "update", IDs: ce.RemoteIDs{ProductID: "123", OfferID: r.SKU}}
			if scenario == "manual update" || scenario == "already matches" || scenario == "replacement" || scenario == "stale baseline" {
				progress.Stage = ce.FlowwowRetrySavedGallery
			}
			if scenario == "already matches" {
				card := mock.cards[r.SKU]
				card.Properties = map[string]any{"height": r.Channel.Attributes["height"]}
				card.URL = "https://flowwow.com/plants-flowers/test-slug/"
				mock.cards[r.SKU] = card
				client.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
					body := `<html><head><link rel="canonical" href="` + card.URL + `"><meta property="og:title" content="` + card.Name + `"><meta property="og:image" content="` + remoteCover + `"></head></html>`
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
			}
			out, err := client.Advance(t.Context(), "flowwow", r, progress)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "already matches" {
				if out.Status != "synced" || !slices.Equal(mock.cards[r.SKU].Images, live) {
					t.Fatalf("unnecessary update: %+v", out)
				}
				return
			}
			if scenario == "replacement" {
				if out.Progress.Stage != "verify" || !slices.Equal(mock.cards[r.SKU].Images, want) {
					t.Fatalf("confirmed replacement was not applied: %+v", out)
				}
				return
			}
			if scenario != "saved order" && scenario != "manual update" {
				if out.Progress.Stage != ce.GalleryConflictStage || !slices.Equal(mock.cards[r.SKU].Images, live) {
					t.Fatalf("unverified gallery modified: %+v", out)
				}
				return
			}
			if out.Progress.Stage != "verify" || !slices.Equal(mock.cards[r.SKU].Images, []string{remoteCover, remoteDetail}) {
				t.Fatalf("saved cover lost: %+v", out)
			}
			if scenario == "manual update" {
				verified, err := client.Advance(t.Context(), "flowwow", r, out.Progress)
				if err != nil || verified.Status != "synced" || verified.Message != flowwowFramesConfirmed {
					t.Fatalf("unavailable storefront readback: %+v, %v", verified, err)
				}
			}
		})
	}
}

func TestFlowwowAddAfterReadOnlyCheck(t *testing.T) {
	client := NewMockFlowwowClient()
	baseline := &ce.SitePhotoBaseline{Before: []string{"old"}, Unmanaged: []string{"old"}}
	live := []string{"cover", "old", "3", "4", "5"}
	request := ce.Request{Images: []string{"new", "old", "new", "overflow"}}
	got, err := client.defaultUpdateGallery(t.Context(), request, baseline, live)
	if err != nil || !slices.Equal(got, []string{"cover", "old", "3", "4", "5", "new"}) {
		t.Fatalf("append: %v %v", got, err)
	}
	again, err := client.defaultUpdateGallery(t.Context(), request, baseline, got)
	if err != nil || !slices.Equal(got, again) {
		t.Fatalf("repeat: %v %v", again, err)
	}
	m := newCatalogPhotoMatcher(nil)
	m.flowwow = true
	frame := catalogPhotoSample{width: 3, height: 3, pixels: image.NewRGBA(image.Rect(0, 0, 3, 3))}
	m.cache["live"] = frame
	m.cache["site"] = catalogPhotoSample{width: 3, height: 4, pixels: frame.pixels, square: &frame}
	got, err = m.appendFlowwowPhotos(t.Context(), []string{"live"}, []string{"site"})
	if err != nil || !slices.Equal(got, []string{"live"}) {
		t.Fatalf("duplicate square: %v %v", got, err)
	}
}
