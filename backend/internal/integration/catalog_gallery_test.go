package integration

import (
	"bytes"
	"context"
	"encoding/json"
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
	for i, name := range []string{"remove-a", "remove-b", "remove-c", "keep-site", "manual"} {
		for _, size := range []int{80, 120} {
			img := image.NewRGBA(image.Rect(0, 0, size, size))
			for y := range size {
				for x := range size {
					img.SetRGBA(x, y, color.RGBA{
						R: byte(30 + i*45 + x*16/size),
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
	added := []string{site + "new-one.jpg", site + "new-two.jpg", site + "new-three.jpg", site + "new-four.jpg"}
	after := append([]string{prior[3]}, added...)
	c, err := catalogGalleryDelta(ctx, client, before, &ce.SitePhotoBaseline{Before: prior}, after)
	want := append([]string{before[0], before[2]}, added...)
	if err != nil || !slices.Equal(c.apply(before), want) || !slices.Equal(c.Removed, []int{1, 3, 4}) {
		t.Fatalf("unexpected change: %+v, %v", c, err)
	}
	t.Run("two additions keep all remote photos", func(t *testing.T) {
		change, err := catalogGalleryDelta(ctx, client, before, &ce.SitePhotoBaseline{Before: prior}, append(slices.Clone(prior), added[:2]...))
		if err != nil || len(change.Removed) != 0 || !slices.Equal(change.Added, added[:2]) || !slices.Equal(change.apply(before), append(slices.Clone(before), added[:2]...)) {
			t.Fatalf("two added photos: %+v %v", change, err)
		}
	})
	t.Run("one removal and one addition keep the manual cover", func(t *testing.T) {
		change, err := catalogGalleryDelta(ctx, client, before, &ce.SitePhotoBaseline{Before: prior}, append(slices.Clone(prior[1:]), added[0]))
		want := append([]string{before[0]}, before[2:]...)
		want = append(want, added[0])
		if err != nil || !slices.Equal(change.Removed, []int{1}) || !slices.Equal(change.Added, added[:1]) || !slices.Equal(change.apply(before), want) {
			t.Fatalf("replacement: %+v %v", change, err)
		}
	})
	t.Run("an Ozon copy of a newly added URL is not uploaded again", func(t *testing.T) {
		matcher := newCatalogPhotoMatcher(client)
		matcher.deduplicateAdditions = true
		copyOfManual := site + "manual-120.jpg"
		changes, err := matcher.delta(ctx, before, &ce.SitePhotoBaseline{Before: prior}, append(slices.Clone(prior), copyOfManual), nil)
		if err != nil || len(changes.Added) != 0 || !slices.Equal(changes.AlreadyPresent, []string{copyOfManual}) || !slices.Equal(changes.apply(before), before) {
			t.Fatalf("rehosted Ozon photo was duplicated: %+v, %v", changes, err)
		}
	})
	t.Run("a replacement URL with the same pixels keeps the remote file", func(t *testing.T) {
		matcher := newCatalogPhotoMatcher(client)
		matcher.deduplicateAdditions = true
		after := append(slices.Clone(prior[1:]), site+"remove-a-80.jpg")
		changes, err := matcher.delta(ctx, before, &ce.SitePhotoBaseline{Before: prior}, after, nil)
		if err != nil || len(changes.Added) != 0 || len(changes.Removed) != 0 || !slices.Equal(changes.apply(before), before) {
			t.Fatalf("unchanged pixels were removed or resent: %+v, %v", changes, err)
		}
	})
	t.Run("two new aliases upload once and the remaining alias keeps ownership", func(t *testing.T) {
		matcher := newCatalogPhotoMatcher(client)
		matcher.deduplicateAdditions = true
		photo, alias := site+"remove-a-120.jpg", site+"remove-a-80.jpg"
		saved := []string{photo, alias}
		changes, err := matcher.delta(ctx, before[:1], &ce.SitePhotoBaseline{}, saved, nil)
		if err != nil || !slices.Equal(changes.Added, []string{photo}) || !slices.Equal(changes.AlreadyPresent, []string{alias}) {
			t.Fatalf("same-save aliases were both scheduled: %+v, %v", changes, err)
		}
		now := before[:2]
		changes, err = matcher.delta(ctx, now, &ce.SitePhotoBaseline{Before: saved, Unmanaged: []string{alias}}, []string{alias}, nil)
		if err != nil || !slices.Equal(changes.AdoptedAliases, []string{alias}) || !slices.Equal(changes.apply(now), now) {
			t.Fatalf("only remote copy was lost before the last alias was removed: %+v, %v", changes, err)
		}
	})
	t.Run("ambiguous legacy matches are not deleted", func(t *testing.T) {
		ambiguous := append(slices.Clone(before), before[1])
		if _, err := catalogGalleryDelta(ctx, client, ambiguous, &ce.SitePhotoBaseline{Before: prior}, after); err == nil {
			t.Fatal("removal accepted two matching photos")
		}
	})
	t.Run("unmodified gallery and order do not upload photos", func(t *testing.T) {
		reordered := []string{prior[3], prior[0], prior[2], prior[1]}
		c, err = catalogGalleryDelta(ctx, client, before, &ce.SitePhotoBaseline{Before: prior}, reordered)
		if err != nil || !slices.Equal(c.apply(before), before) {
			t.Fatalf("non-photo edit changed gallery: %+v, %v", c, err)
		}
	})
}

func TestCatalogExistingCardsApplyOnlySitePhotoChanges(t *testing.T) {
	ctx := context.Background()
	site := "https://shop.example.com/"
	before := []string{site + "one.jpg", site + "two.jpg", site + "three.jpg"}
	after := []string{site + "new-one.jpg", site + "new-two.jpg", site + "new-three.jpg", site + "new-four.jpg"}
	manual := "https://seller.example.com/manual.jpg"
	for _, channel := range []string{"wb", "ozon"} {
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

func TestOzonPhotoLimitReportsActualDeltaWithoutUpdatingRemoteCard(t *testing.T) {
	pub := NewMockCatalog()
	r := cardFixture("ozon")
	r.Images = nil
	for i := range 13 {
		r.Images = append(r.Images, fmt.Sprintf("https://example.test/ozon-%d.jpg", i))
	}
	var progress ce.Progress
	for range 15 {
		out, err := pub.Advance(t.Context(), "ozon", r, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = out.Progress
		if out.Status == "created" {
			break
		}
	}
	if progress.IDs.OfferID == "" {
		t.Fatal("an existing Ozon card is required")
	}
	r.ExistingID, r.Action = progress.IDs.OfferID, "update"
	r.SavedContent = true
	prior := slices.Clone(r.Images)
	r.Images = append(r.Images, "https://example.test/new-a.jpg", "https://example.test/new-b.jpg", "https://example.test/new-c.jpg")
	out, err := pub.Advance(t.Context(), "ozon", r, ce.Progress{SitePhotos: &ce.SitePhotoBaseline{Before: prior}})
	if err != nil {
		t.Fatal(err)
	}
	out, err = pub.Advance(t.Context(), "ozon", r, out.Progress)
	if err == nil || !strings.Contains(err.Error(), "13 фото, добавляем 3, удаляем 0. Получится 16 при лимите 15") || out.Progress.TaskID != 0 {
		t.Fatalf("overflow was not rejected before import: %+v, %v", out, err)
	}
	mock := pub.Executor.client.Transport.(*catalogMockTransport)
	if got := mock.cards["ozon:"+r.ExistingID].Images; !slices.Equal(got, prior) {
		t.Fatalf("existing remote gallery changed: %v", got)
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
	previous := &ce.SitePhotoBaseline{Before: []string{domain + "/site-old.jpg"}}
	after := []string{domain + "/site-new.jpg"}
	live := []string{domain + "/manual.jpg", domain + "/wb-old.jpg", domain + "/wb-new.jpg"}
	matcher := newCatalogPhotoMatcher(client)
	matcher.wildberries = true
	changes, err := matcher.delta(context.Background(), live, previous, after, after)
	if err != nil || !slices.Equal(changes.Removed, []int{1}) || len(changes.Added) > 0 {
		t.Fatalf("wrong recovery plan: %+v, %v", changes, err)
	}
	if want := []string{live[0], live[2]}; !slices.Equal(changes.apply(live), want) {
		t.Fatalf("manual image or converted upload was lost")
	}
}

func TestWildberriesReadbackAcceptsProcessedCopyWithoutRelaxingDeletion(t *testing.T) {
	matcher := newCatalogPhotoMatcher(nil)
	matcher.wildberries = true
	for index, name := range []string{"sent", "converted", "other", "second"} {
		pixels := image.NewRGBA(image.Rect(0, 0, catalogPhotoSampleSize, catalogPhotoSampleSize))
		for y := range catalogPhotoSampleSize {
			for x := range catalogPhotoSampleSize {
				tone := 40 + 4*y + 2*x
				switch index {
				case 1:
					tone += 7 + 5*((x+y)%2)
				case 2:
					tone = 170 - 2*y
				case 3:
					tone++
				}
				pixels.SetRGBA(x, y, color.RGBA{R: uint8(tone), G: uint8(tone + 20), B: uint8(tone - 5), A: 255})
			}
		}
		matcher.cache[name] = catalogPhotoSample{width: 900, height: 1200, pixels: pixels}
	}
	actual := []string{"converted", "other"}
	progress := ce.Progress{PhotoCount: new(2), PhotoWrite: []string{"sent"}}
	confirmed, err := matcher.confirms(context.Background(), actual, progress)
	if err != nil || !confirmed {
		t.Fatalf("converted image was not confirmed: %t, %v", confirmed, err)
	}
	changes, err := matcher.delta(context.Background(), actual, &ce.SitePhotoBaseline{Before: []string{"sent"}}, nil, nil)
	if err != nil || len(changes.Removed) != 0 {
		t.Fatalf("readback tolerance selected a file for removal: %+v, %v", changes, err)
	}
	progress.PhotoWrite = append(progress.PhotoWrite, "second")
	confirmed, err = matcher.confirms(context.Background(), actual, progress)
	if err != nil || confirmed {
		t.Fatalf("one gallery entry confirmed two photos: %t, %v", confirmed, err)
	}
}

func TestFlowwowReadbackMatchesDistinctCroppedAndReorderedPhotos(t *testing.T) {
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
		match  bool
	}{
		"cover returned last":        {[]string{detail, cover}, true},
		"duplicate instead of cover": {[]string{detail, detail}, false},
		"missing photo":              {[]string{cover}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := confirmFlowwowGallery(t.Context(), client, want, fixture.actual)
			if err != nil || got != fixture.match {
				t.Fatalf("match=%t, want=%t, error=%v", got, fixture.match, err)
			}
		})
	}
}

func TestWBReadbackChecksFrozenIdentityWhenArticleSearchIsEmpty(t *testing.T) {
	for _, test := range []struct{ name, reply, status string }{
		{"same", `{"cards":[{"nmID":155,"vendorCode":"fixture-13","photos":[]}]}`, "synced"},
		{"missing", `{"cards":[]}`, "needs_attention"},
		{"changed", `{"cards":[{"nmID":155,"vendorCode":"other","photos":[]}]}`, "needs_attention"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := NewMockCatalog()
			var searched []string
			p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				var q struct {
					Settings struct{ Filter struct{ TextSearch string } }
				}
				if req.URL.Path != "/content/v2/get/cards/list" {
					t.Fatalf("unexpected request %s", req.URL.Path)
				}
				if err := json.NewDecoder(req.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				key := q.Settings.Filter.TextSearch
				searched = append(searched, key)
				reply := `{"cards":[]}`
				if key == "" {
					reply = test.reply
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			r := cardFixture("wb")
			r.Action = "updating"
			result, err := p.Advance(t.Context(), "wb", r, ce.Progress{Stage: "price", IDs: ce.RemoteIDs{ProductID: "155"}})
			if err != nil || result.Status != test.status || !slices.Equal(searched, []string{"fixture-13", "155", ""}) {
				t.Fatalf("result %s, error %v, requests %v", result.Status, err, searched)
			}
		})
	}
}
