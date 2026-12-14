package integration

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"golang.org/x/image/draw"
)

func TestCatalogGalleryDeltaPreservesVendorPhotosAndMatchesRehostedFiles(t *testing.T) {
	ctx := context.Background()
	files := map[string][]byte{}
	for i, name := range []string{"remove-a", "remove-b", "remove-c", "keep-site", "manual", "new-one", "new-two", "new-three", "new-four"} {
		for _, size := range []int{80, 120} {
			img := image.NewRGBA(image.Rect(0, 0, size, size))
			for y := range size {
				for x := range size {
					img.SetRGBA(x, y, color.RGBA{
						R: byte(16 + i*24 + x*16/size),
						G: byte(30 + y*95/size),
						B: byte(120 + x*28/size),
						A: 255,
					})
				}
			}
			buf := new(bytes.Buffer)
			if err := jpeg.Encode(buf, img, &jpeg.Options{Quality: size/2 + 25}); err != nil {
				t.Fatal(err)
			}
			files[fmt.Sprintf("/%s-%d.jpg", name, size)] = buf.Bytes()
		}
	}
	client := &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		body, ok := files[r.URL.Path]
		if !ok {
			return nil, fmt.Errorf("unexpected image %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}, nil
	})}
	site := "https://shop.example.com/"
	cdn := "https://seller.example.com/"
	prior := []string{site + "remove-a-120.jpg", site + "remove-b-120.jpg", site + "remove-c-120.jpg", site + "keep-site-120.jpg"}
	before := []string{cdn + "manual-80.jpg", cdn + "remove-a-80.jpg", cdn + "keep-site-80.jpg", cdn + "remove-b-80.jpg", cdn + "remove-c-80.jpg"}
	added := []string{site + "new-one-120.jpg", site + "new-two-120.jpg", site + "new-three-120.jpg", site + "new-four-120.jpg"}
	after := append([]string{prior[3]}, added...)
	c, err := newCatalogPhotoMatcher(client).delta(ctx, before, &ce.SitePhotoBaseline{Before: prior}, after)
	want := append([]string{before[0], before[2]}, added...)
	if err != nil || !slices.Equal(c.apply(before), want) || !slices.Equal(c.Removed, []int{1, 3, 4}) {
		t.Fatalf("unexpected change: %+v, %v", c, err)
	}
	t.Run("a first save skips a rehosted photo below the platform limit", func(t *testing.T) {
		live := []string{cdn + "manual-80.jpg", cdn + "new-one-80.jpg"}
		changes, err := newCatalogPhotoMatcher(client).delta(ctx, live, nil, added[:2])
		if err != nil || !slices.Equal(changes.apply(live), []string{live[0], live[1], added[1]}) {
			t.Fatalf("duplicate or lost cover: %+v, %v", changes, err)
		}
	})
	t.Run("rehosted duplicates retain first photo and distinct frames", func(t *testing.T) {
		cover := cdn + "manual-80.jpg"
		detail := cdn + "keep-site-80.jpg"
		distinct := site + "new-one-120.jpg"
		photos := []string{cover, detail, site + "manual-120.jpg", cover, site + "keep-site-120.jpg", distinct}
		got, err := newCatalogPhotoMatcher(client).distinctInOrder(ctx, photos)
		if err != nil || !slices.Equal(got, []string{cover, detail, distinct}) {
			t.Fatalf("changed cover or removed a distinct photo: %v, %v", got, err)
		}
	})
	t.Run("ambiguous legacy matches are not deleted", func(t *testing.T) {
		ambiguous := append(slices.Clone(before), before[1])
		if _, err := newCatalogPhotoMatcher(client).delta(ctx, ambiguous, &ce.SitePhotoBaseline{Before: prior}, after); err == nil {
			t.Fatal("removal accepted two matching photos")
		}
	})
	t.Run("unmodified gallery and order do not upload photos", func(t *testing.T) {
		reordered := []string{prior[3], prior[0], prior[2], prior[1]}
		c, err = newCatalogPhotoMatcher(client).delta(ctx, before, &ce.SitePhotoBaseline{Before: prior}, reordered)
		if err != nil || !slices.Equal(c.apply(before), before) {
			t.Fatalf("non-photo edit changed gallery: %+v, %v", c, err)
		}
	})
}

func TestCatalogExistingCardsUseTheirGalleryPolicy(t *testing.T) {
	ctx := context.Background()
	site := "https://shop.example.com/"
	before := []string{site + "one.jpg", site + "two.jpg", site + "three.jpg"}
	after := []string{site + "new-one.jpg", site + "new-two.jpg", site + "new-three.jpg", site + "new-four.jpg"}
	manual := "https://seller.example.com/manual.jpg"
	for _, channel := range []string{"wb", "ozon", "flowwow"} {
		t.Run(channel, func(t *testing.T) {
			req := cardFixture(channel)
			advance := func(s ce.Progress, advance func(ce.Progress) (ce.Result, error)) ce.Progress {
				t.Helper()
				for i := 0; i < 16; i++ {
					out, err := advance(s)
					if err != nil {
						t.Fatal(err)
					}
					if out.Status == "created" || out.Status == "synced" {
						return out.Progress
					}
					if out.Status != "queued" {
						t.Fatalf("unexpected publication result: %+v", out)
					}
					s = out.Progress
				}
				t.Fatal("publication never finished")
				return ce.Progress{}
			}
			s := ce.Progress{}
			if channel == "flowwow" {
				c := NewMockFlowwowClient()
				req = flowwowFixtureRequest()
				run := func(s ce.Progress) (ce.Result, error) { return c.Advance(ctx, channel, req, s) }
				req.Images = before
				advance(s, run)
				m := c.client.Transport.(*flowwowMockTransport)
				card := m.cards[req.SKU]
				card.Images = append([]string{manual}, card.Images...)
				m.cards[req.SKU] = card
				req.Images, req.Action = after, "update"
				s.SitePhotos = &ce.SitePhotoBaseline{Before: before}
				advance(s, run)
				if !slices.Equal(m.cards[req.SKU].Images, append([]string{manual}, after...)) {
					t.Fatalf("Flowwow lost the seller cover or failed to update owned site photos: %v", m.cards[req.SKU].Images)
				}
				return
			}

			p := NewMockCatalog()
			req.Images = before
			run := func(s ce.Progress) (ce.Result, error) { return p.Advance(ctx, channel, req, s) }
			published := advance(s, run)
			m := p.Executor.client.Transport.(*catalogMockTransport)
			key := channel + ":" + req.SellerArticle(channel)
			card := m.cards[key]
			card.Images = append([]string{manual}, card.Images...)
			m.cards[key] = card
			req.Images, req.Action = after, "update"
			req.ExistingID = published.IDs.OfferID
			if channel == "wb" {
				req.ExistingID = published.IDs.ProductID
			}
			s.SitePhotos = &ce.SitePhotoBaseline{Before: before}
			advance(s, run)
			if !slices.Equal(m.cards[key].Images, append([]string{manual}, after...)) {
				t.Fatalf("%s lost seller's photo: %v", channel, m.cards[key].Images)
			}
			if channel == "wb" {
				// A pre-upgrade write already appended the new photos but kept
				// the old versions. The durable readback can safely resume.
				saved := m.cards[key]
				saved.Images = append(append([]string{manual}, before...), after...)
				m.cards[key] = saved
				hydrated, ids, err := p.hydrateCatalogUpdate(ctx, channel, req)
				if err != nil {
					t.Fatal(err)
				}
				count := len(saved.Images)
				oldProgress := ce.Progress{Stage: "price", UpdateRequest: &hydrated, IDs: ids,
					SitePhotos: s.SitePhotos, PhotoCount: &count, PhotoWrite: after}
				advance(oldProgress, run)
				if !slices.Equal(m.cards[key].Images, append([]string{manual}, after...)) {
					t.Fatalf("WB legacy receipt did not reconcile old photos: %v", m.cards[key].Images)
				}
			}
		})
	}
}

func TestOzonOverLimitRemovesDuplicatesBeforeImport(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(fmt.Sprint("distinct overflow=", overflow), func(t *testing.T) {
			ctx := t.Context()
			p := NewMockCatalog()
			req := cardFixture("ozon")
			req.Images = nil
			for i := range 13 {
				req.Images = append(req.Images, fmt.Sprintf("https://site.test/ozon-%d.jpg", i))
			}
			advance := func(state ce.Progress) ce.Result {
				t.Helper()
				for range 18 {
					out, err := p.Advance(ctx, "ozon", req, state)
					if err != nil {
						t.Fatal(err)
					}
					if out.Status != "queued" {
						return out
					}
					state = out.Progress
				}
				t.Fatal("publication never finished")
				return ce.Result{}
			}
			created := advance(ce.Progress{})
			if created.Status != "created" {
				t.Fatalf("fixture was not created: %+v", created)
			}
			mock := p.Executor.client.Transport.(*catalogMockTransport)
			key := "ozon:" + req.SellerArticle("ozon")
			card := mock.cards[key]
			original := slices.Clone(card.Images)
			card.Images = append(card.Images, original[2])
			mock.cards[key] = card
			req.Action, req.ExistingID = "update", created.Progress.IDs.OfferID
			req.Images = []string{"https://site.test/new-one.jpg", "https://site.test/new-two.jpg"}
			if overflow {
				req.Images = append(req.Images, "https://site.test/new-three.jpg")
			}
			result := advance(ce.Progress{})
			if overflow {
				selected := mock.cards[key].Images
				if result.Status != "synced" || result.Progress.OzonOmittedPhotos != 1 || !strings.Contains(result.Message, "лимита 15") || !slices.Equal(selected, append(slices.Clone(original), req.Images[:2]...)) {
					t.Fatalf("seller gallery not preserved: %+v / %v", result, selected)
				}
				return
			}
			if want := append(original, req.Images...); result.Status != "synced" || !slices.Equal(mock.cards[key].Images, want) {
				t.Fatalf("gallery order and distinct images were not preserved: %+v / %v", result, mock.cards[key].Images)
			}
		})
	}
}

func TestWildberriesMatchesLetterboxedSitePhotoAndDeduplicatesPreviousUpload(t *testing.T) {
	canvas := image.Rect(0, 0, 144, 160)
	snapshot := image.NewRGBA(canvas)
	source := image.NewRGBA(image.Rect(0, 0, 192, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 192; x++ {
			source.SetRGBA(x, y, color.RGBA{R: uint8(45 + x), G: uint8(110 + y), B: 90, A: 255})
		}
	}
	fullBlack := &image.Uniform{C: color.Black}
	draw.Draw(snapshot, canvas, fullBlack, image.Point{}, draw.Src)
	draw.BiLinear.Scale(snapshot, image.Rect(0, 32, 144, 128), source, source.Bounds(), draw.Src, nil)
	if got := wildberriesPhotoContentBounds(snapshot); got != image.Rect(0, 32, 144, 128) {
		t.Fatalf("incorrect source bounds: %v", got)
	}
	manual := image.NewRGBA(canvas)
	draw.Draw(manual, canvas, &image.Uniform{C: color.RGBA{R: 180, G: 45, B: 60, A: 255}}, image.Point{}, draw.Src)
	newPhoto := image.NewRGBA(canvas)
	draw.Draw(newPhoto, canvas, &image.Uniform{C: color.RGBA{R: 50, G: 75, B: 185, A: 255}}, image.Point{}, draw.Src)
	files := map[string]image.Image{"/site-old.jpg": source, "/wb-old.jpg": snapshot, "/manual.jpg": manual, "/site-new.jpg": newPhoto, "/wb-new.jpg": newPhoto}
	client := &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		buf := new(bytes.Buffer)
		if err := jpeg.Encode(buf, files[r.URL.Path], &jpeg.Options{Quality: 90}); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(buf.Bytes())), ContentLength: int64(buf.Len())}, nil
	})}
	const domain = "https://seller.example.com"
	files["/portrait.jpg"] = source.SubImage(image.Rect(48, 0, 144, 128))
	reader := newCatalogPhotoMatcher(client)
	reader.wildberries, reader.readPortrait = true, true
	probe := ce.Progress{CheckSitePhotos: []string{domain + "/site-old.jpg"}}
	result, e := compareCurrentPhotos(t.Context(), reader, probe, []string{domain + "/portrait.jpg"}, 30)
	if e != nil || result.Status != "synced" {
		t.Fatal(e, result.Message)
	}
	if hits, e := reader.matches(t.Context(), probe.CheckSitePhotos[0], []string{domain + "/portrait.jpg"}); e != nil || len(hits) != 0 {
		t.Fatal("crop available for deletion")
	}
	previous := &ce.SitePhotoBaseline{Before: []string{domain + "/site-old.jpg"}}
	after := []string{domain + "/site-new.jpg"}
	live := []string{domain + "/manual.jpg", domain + "/wb-old.jpg", domain + "/wb-new.jpg"}
	matcher := newCatalogPhotoMatcher(client)
	matcher.wildberries = true
	changes, err := matcher.delta(context.Background(), live, previous, after)
	if err != nil || !slices.Equal(changes.Removed, []int{1}) || len(changes.Added) > 0 {
		t.Fatalf("wrong recovery plan: %+v, %v", changes, err)
	}
	if want := []string{live[0], live[2]}; !slices.Equal(changes.apply(live), want) {
		t.Fatalf("manual image or converted upload was lost")
	}
}

func TestFlowwowReadbackRequiresSiteOrderIncludingCDNCrops(t *testing.T) {
	files := make(map[string][]byte)
	for i, name := range []string{"cover", "detail"} {
		img := image.NewRGBA(image.Rect(0, 0, 90, 120))
		for y := range 120 {
			for x := range 90 {
				img.SetRGBA(x, y, color.RGBA{R: uint8(x + i*130), G: uint8(y), B: uint8(110 - i*70), A: 255})
			}
		}
		for path, photo := range map[string]image.Image{
			"/" + name + ".jpg":        img,
			"/" + name + "-square.jpg": img.SubImage(image.Rect(0, 15, 90, 105)),
		} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, photo, &jpeg.Options{Quality: 94}); err != nil {
				t.Fatal(err)
			}
			files[path] = buf.Bytes()
		}
	}
	client := &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		data, found := files[r.URL.Path]
		if !found {
			return nil, fmt.Errorf("unexpected image %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	want := []string{"https://site.test/cover.jpg", "https://site.test/detail.jpg"}
	const cover = "https://flowwow.test/cover-square.jpg"
	const detail = "https://flowwow.test/detail-square.jpg"
	for name, fixture := range map[string]struct {
		actual []string
		issue  string
	}{
		"ordered CDN crops":          {[]string{cover, detail}, ""},
		"cover returned last":        {[]string{detail, cover}, "отличается фото №1"},
		"duplicate instead of cover": {[]string{detail, detail}, "отличается фото №1"},
		"exact URL order differs":    {[]string{want[1], want[0]}, "изменён порядок фото, начиная с №1"},
		"missing photo":              {[]string{cover}, "1 фото, ожидалось 2"},
		"CDN image unavailable":      {[]string{cover, "https://flowwow.test/unavailable.jpg"}, "Не удалось прочитать фото Flowwow №2"},
	} {
		t.Run(name, func(t *testing.T) {
			matcher := newCatalogPhotoMatcher(client)
			matcher.flowwow = true
			got := flowwowGalleryIssue(t.Context(), matcher, want, fixture.actual)
			if fixture.issue == "" && got != "" || !strings.Contains(got, fixture.issue) {
				t.Fatalf("issue=%q, want %q", got, fixture.issue)
			}
		})
	}
}

func TestOzonFillOnlyVacantSlots(t *testing.T) {
	m := &catalogPhotoMatcher{exactURLs: true}
	live := &ce.RemoteGallery{PrimaryPhoto: "cover", Photos: []string{"cover"}}
	for n := 1; n <= 15; n++ {
		original := slices.Clone(live.Photos)
		got, miss, err := m.fillOzonGallery(t.Context(), live, []string{"cover", "a", "a", "b"})
		count := min(2, 15-n)
		if err != nil || miss != 2-count || !slices.Equal(got, append(slices.Clone(original), []string{"a", "b"}[:count]...)) || !slices.Equal(live.Photos, original) {
			t.Fatalf("size %d: %v %d %v", n, got, miss, err)
		}
		live.Photos = append(live.Photos, fmt.Sprint(n))
	}
	for _, bad := range []*ce.RemoteGallery{live, {}, {PrimaryPhoto: "a", Photos: []string{"b", "a"}}, {Incomplete: true, PrimaryPhoto: "a", Photos: []string{"a"}}} {
		if _, _, err := m.fillOzonGallery(t.Context(), bad, nil); err == nil {
			t.Fatal("unconfirmed gallery accepted")
		}
	}
}

func TestWBContrastOnlyConfirmsPresence(t *testing.T) {
	a, b := image.NewRGBA(image.Rect(0, 0, 24, 24)), image.NewRGBA(image.Rect(0, 0, 24, 24))
	for i := range a.Pix {
		v := byte(30 + (i*19)%180)
		a.Pix[i] = v
		b.Pix[i] = byte(int(v)*11/10 - 25)
	}
	m := newCatalogPhotoMatcher(nil)
	m.wildberries = true
	m.cache["site"] = catalogPhotoSample{width: 900, height: 1200, pixels: a}
	m.cache["wb"] = catalogPhotoSample{width: 600, height: 800, pixels: b}
	ctx := t.Context()
	got, e := m.presence(ctx, "site", []string{"wb"})
	if e != nil || len(got) != 1 {
		t.Fatal(got, e)
	}
	if indices, e := m.removedIndices(ctx, []string{"wb"}, []string{"site"}); e != nil || len(indices) != 0 {
		t.Fatal("contrast match allowed deletion")
	}
	for i := 0; i < 200; i++ {
		b.Pix[i] = 0
	}
	if found, e := m.presence(ctx, "site", []string{"wb"}); e != nil || len(found) > 0 {
		t.Fatal("changed frame accepted")
	}
}
