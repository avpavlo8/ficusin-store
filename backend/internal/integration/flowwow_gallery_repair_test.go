package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestFlowwowExplicitGalleryRepair(t *testing.T) {
	for _, scenario := range []string{"matching copies", "repair", "already correct", "published cover last", "public unavailable", "wrong public cover", "wrong public detail", "duplicate uploaded frame", "missing", "ambiguous", "wrong text", "wrong target", "changed stock", "rejected", "HTTP rejection", "mistaken receipt", "lost reply", "declared positive VAT", "undeclared positive VAT", "changed VAT after write", "changed stock after write", "changed price after write", "resume VAT rejection", "changed item after VAT rejection"} {
		t.Run(scenario, func(t *testing.T) {
			c := NewFlowwowClient("mock-token", "42")
			wanted := []string{}
			cdn := []string{}
			images := map[string][]byte{}
			for i := range 5 {
				want := fmt.Sprintf("https://site.test/photo-%d.jpg", i)
				remote := fmt.Sprintf("https://content2.flowwow-images.com/data/flowers/1000x1000/91/%d_76543210.jpg", 1796456053+i)
				wanted = append(wanted, want)
				cdn = append(cdn, remote)
				photo := image.NewRGBA(image.Rect(0, 0, 20, 20))
				for y := 0; y < 20; y++ {
					for x := 0; x < 20; x++ {
						photo.Set(x, y, color.RGBA{R: uint8(i * 43), G: uint8(200 - i*30), B: 13, A: 255})
					}
				}
				var buf bytes.Buffer
				_ = png.Encode(&buf, photo)
				images[want] = buf.Bytes()
				images[remote] = buf.Bytes()
			}
			got := append(slices.Clone(cdn[1:]), cdn[0])
			if scenario == "already correct" {
				got = slices.Clone(cdn)
			}
			if scenario == "matching copies" {
				images[cdn[2]] = images[cdn[0]]
				images[wanted[2]] = images[wanted[0]]
				got = slices.Clone(cdn)
			}
			if scenario == "ambiguous" || scenario == "duplicate uploaded frame" {
				images[cdn[2]] = images[cdn[0]]
			}
			if scenario == "missing" {
				got = got[1:]
			}
			jsonResponse := func(v any) *http.Response {
				b, _ := json.Marshal(v)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}}
			}
			c.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				display := got
				if scenario == "published cover last" {
					display = cdn
				}
				if scenario == "wrong public detail" {
					display = slices.Clone(cdn)
					display[1], display[2] = display[2], display[1]
				}
				// The seller returns a permutation. The independently read public cover
				// signals whether correcting it is necessary.
				if len(display) == 0 || scenario == "public unavailable" {
					return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
				}
				page := fmt.Sprintf(`<html><head><link rel="canonical" href="https://flowwow.com/plants-flowers/test-plant/"><meta property="og:type" content="product"><meta property="og:title" content="Silver plant"><meta property="og:image" content="%s"></head><body><h1>Silver plant</h1></body></html>`, display[0])
				if scenario == "wrong public detail" || scenario == "published cover last" {
					structured, err := json.Marshal(map[string]any{"@type": "Product", "url": req.URL.String(), "name": "Silver plant", "image": display})
					if err != nil {
						t.Fatal(err)
					}
					page = strings.Replace(page, "</head>", `<script type="application/ld+json">`+string(structured)+"</script></head>", 1)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(page))}, nil
			})}
			c.imageClient = &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				data := images[r.URL.String()]
				if len(data) == 0 {
					t.Fatal("unexpected image " + r.URL.String())
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{"Content-Type": []string{"image/png"}}}, nil
			})}
			reads, writes := 0, 0
			c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/apiseller/products":
					reads++
					stock := 7
					if (scenario == "changed stock" && reads > 1) || (scenario == "changed stock after write" && writes > 0) {
						stock = 8
					}
					id := 35
					if scenario == "wrong target" {
						id = 99
					}
					name := "Silver plant"
					if scenario == "wrong text" {
						name = "Other"
					}
					price := "1995.00"
					if scenario == "changed price after write" && writes > 0 {
						price = "1996.00"
					}
					vat := "0"
					if scenario == "undeclared positive VAT" || scenario == "declared positive VAT" || (scenario == "changed VAT after write" && writes > 0) {
						vat = "20"
					}
					return jsonResponse(map[string]any{"items": []any{map[string]any{"url": "https://flowwow.com/plants-flowers/test-plant/", "offerId": "sku", "productId": id, "type": 1, "name": name, "description": "ABC", "price": price, "discount": "5", "vat": vat, "minOrder": 1, "stock": stock, "images": got, "isActive": true, "isArchived": false, "subCategoryId": 14, "properties": map[string]any{"height": 42, "minOrderCount": "1"}}}, "total": 1}), nil
				case "/apiseller/categories/subCategoryProperties":
					schema := []FlowwowField{{Field: "height", Type: "decimal"}, {Field: "minOrderCount", Type: "decimal"}}
					if scenario == "declared positive VAT" {
						schema = append(schema, FlowwowField{Field: "vat", Type: "text"})
					}
					return jsonResponse(map[string]any{"data": schema}), nil
				case "/apiseller/products/update":
					writes++
					var b struct {
						Products []map[string]any `json:"products"`
					}
					if err := json.NewDecoder(req.Body).Decode(&b); err != nil || len(b.Products) != 1 {
						t.Fatalf("invalid update: %+v %v", b, err)
					}
					item := b.Products[0]
					order, err := wireImages(item["images"])
					if err != nil || !slices.Equal(order, cdn) || item["price"] != "1995.00" || item["discount"] != "5" || item["stock"] != float64(7) || item["height"] != float64(42) || item["minOrderCount"] != float64(1) || item["offerId"] != "sku" {
						t.Fatalf("unsafe update: %+v", item)
					}
					vat, sent := item["vat"]
					if scenario == "declared positive VAT" && vat != "20" || scenario != "declared positive VAT" && sent {
						t.Fatalf("incorrect outgoing VAT: %+v", item)
					}
					if scenario == "rejected" {
						return jsonResponse(map[string]any{"errors": []any{map[string]any{"message": "недопустимый images"}}}), nil
					}
					if scenario == "HTTP rejection" {
						resp := jsonResponse(map[string]any{"message": "недопустимый images"})
						resp.StatusCode = 422
						return resp, nil
					}
					if scenario == "mistaken receipt" {
						return jsonResponse(map[string]any{"data": []any{map[string]any{"productId": 55, "offerId": "sku"}}}), nil
					}
					if scenario == "lost reply" {
						return nil, io.ErrUnexpectedEOF
					}
					return jsonResponse(map[string]any{"data": []any{map[string]any{"productId": 35, "offerId": "sku"}}}), nil
				}
				t.Fatalf("unexpected request %s", req.URL)
				return nil, nil
			})
			r := ce.Request{Action: "update", ExistingID: "sku", SKU: "sku", Name: "Silver plant", Description: "ABC", Images: wanted}
			n := len(wanted)
			p := ce.Progress{Stage: ce.FlowwowRestorePhotoOrder, IDs: ce.RemoteIDs{ProductID: "35", OfferID: "sku"}, PhotoWrite: wanted, PhotoCount: &n}
			advance := func() ce.Result {
				out, err := c.Advance(t.Context(), "flowwow", r, p)
				if err != nil {
					t.Fatal(err)
				}
				p = out.Progress
				return out
			}
			if scenario == "matching copies" {
				p.Stage = "verify"
				if out := advance(); out.Status != "synced" || writes != 0 || len(out.Progress.FlowwowConfirmedOrder) != 0 {
					t.Fatal(out)
				}
				p.Stage = ce.FlowwowRestorePhotoOrder
				if out := advance(); out.Status != "needs_attention" || writes != 0 {
					t.Fatal(out)
				}
				return
			}
			if scenario == "wrong public cover" || scenario == "wrong public detail" || scenario == "duplicate uploaded frame" {
				p.Stage = "verify"
				reason := map[string]string{"wrong public cover": "фото №1", "wrong public detail": "фото №2", "duplicate uploaded frame": "однозначно"}[scenario]
				if out := advance(); out.Status != "queued" || writes != 0 || !strings.Contains(out.Message, reason) {
					t.Fatalf("unconfirmed gallery accepted: %+v", out)
				}
				return
			}
			out := advance()
			switch scenario {
			case "already correct", "published cover last", "public unavailable":
				if writes != 0 || p.Stage != "verify" {
					t.Fatalf("%+v", out)
				}
				if out = advance(); out.Status != "synced" || writes != 0 {
					t.Fatalf("published gallery not verified read-only: %+v", out)
				}
				if scenario == "public unavailable" && out.Message != flowwowFramesConfirmed {
					t.Fatalf("claimed storefront confirmation: %+v", out)
				}
				return
			case "ambiguous", "missing", "wrong target", "wrong text", "undeclared positive VAT":
				if writes != 0 || out.Status != "needs_attention" {
					t.Fatalf("%+v", out)
				}
				return
			}
			if p.Stage != ce.FlowwowSendPhotoOrder || !p.PhotoOrderRepairUsed || writes != 0 {
				t.Fatalf("invalid preparation %+v", out)
			}
			if scenario == "resume VAT rejection" || scenario == "changed item after VAT rejection" {
				// This is the prior release’s durable rejected request, checked by
				// the admin endpoint before enabling this one-shot correction.
				var old flowwowOrderSnapshot
				if err := json.Unmarshal(p.PhotoOrderSnapshot, &old); err != nil {
					t.Fatal(err)
				}
				old.VAT = nil
				old.Item["vat"] = "0"
				if scenario == "changed item after VAT rejection" {
					old.Item["price"] = "1845.00"
				}
				p.PhotoOrderSnapshot, _ = json.Marshal(old)
				p.PhotoOrderVATRetry = true
			}
			out = advance()
			if scenario == "changed stock" || scenario == "changed item after VAT rejection" {
				if writes != 0 || out.Status != "needs_attention" {
					t.Fatalf("%+v", out)
				}
				return
			}
			if scenario == "rejected" || scenario == "HTTP rejection" {
				if writes != 1 || out.Status != "needs_attention" || !strings.Contains(out.Message, "недопустимый images") || p.Ambiguous || !p.PhotoOrderRepairUsed {
					t.Fatalf("rejection was lost: %+v", out)
				}
				return
			}
			if writes != 1 || p.Stage != "verify" || p.Ambiguous != (scenario == "lost reply" || scenario == "mistaken receipt") {
				t.Fatalf("unverified write: %+v", out)
			}
			// Simulate the gallery remaining permuted after update. No more writes may follow.
			// Fake invalid source domains stop photo decoding in the ordinary verifier.
			got = nil
			out = advance()
			if reason := map[string]string{"changed VAT after write": "НДС", "changed price after write": "Цена", "changed stock after write": "Остаток"}[scenario]; reason != "" {
				if out.Status != "needs_attention" || !strings.Contains(out.Message, reason) || writes != 1 {
					t.Fatalf("unchecked VAT: %+v", out)
				}
				return
			}
			if out.Status != "queued" || writes != 1 || p.Stage != "verify" || !strings.Contains(out.Message, "0 фото") {
				t.Fatalf("replayed write: %+v", out)
			}
		})
	}
}

func TestFlowwowCroppedCopyReadbackDoesNotChooseOrder(t *testing.T) {
	matcher := newCatalogPhotoMatcher(nil)
	a := "https://content.flowwow-images.com/data/flowers/524x524/01/a.jpg"
	b := "https://content.flowwow-images.com/data/flowers/524x524/02/b.jpg"
	square := catalogPhotoSample{width: 64, height: 64, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	portrait := catalogPhotoSample{width: 64, height: 96, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8)), square: &square}
	matcher.cache[a], matcher.cache[b] = square, square
	matcher.cache["square"], matcher.cache["portrait"] = square, portrait
	want, live := []string{"square", "portrait"}, []string{a, b}
	if !matcher.flowwowFrameSetConfirmed(t.Context(), want, live) {
		t.Fatal("unconfirmed square copy")
	}
	if _, err := matcher.flowwowPhotoPermutation(t.Context(), want, live); err == nil {
		t.Fatal("ambiguous order used for write")
	}
	missing := catalogPhotoSample{width: 64, height: 64, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	for i := range missing.pixels.Pix {
		missing.pixels.Pix[i] = 255
	}
	matcher.cache[b] = missing
	if matcher.flowwowFrameSetConfirmed(t.Context(), want, live) {
		t.Fatal("one seller image used twice")
	}
}
