package integration

import (
	"context"
	"encoding/json"
	"errors"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func cardFixture(ch string) ce.Request {
	r := ce.Request{SiteAttributes: map[string]any{"pot_diameter_cm": float64(13)}, Name: "Нолина", Description: "Описание растения", Barcode: "2000000000015", Images: []string{"https://images.example.test/cover.jpg", "https://images.example.test/variant.jpg"}, Packaging: ce.Packaging{Season: "winter", Length: 30.5, Width: 20, Height: 45, Weight: 1250}, Marketplace: ce.Marketplace{Name: "Название площадки", Description: "Описание площадки", Article: "fixture-13", Brand: "Фикусин", BrandID: 900101, TNVED: "0602909900", TNVEDID: 900102, Model: "Нолина", Units: 1}, OzonPrice: "5000.25", WBPrice: "4000.10"}
	r.Channel = ce.Channel{Mode: "create", Enabled: true, Category: ce.Category{ID: "900001", TypeID: 900002}, Attributes: map[string]any{"90002": []ce.Value{{Value: "Россия", DictionaryID: 900103}}}}
	r.Marketplace.Ozon = r.Channel
	r.Schema = []ce.Attribute{{ID: 85, Name: "Бренд", DictionaryID: 85, IsRequired: true}, {ID: 22232, Name: "Код ТН ВЭД", DictionaryID: 22232, IsRequired: true}, {ID: 8229, Name: "Тип", DictionaryID: 8229, IsRequired: true}, {ID: 9048, Name: "Название модели", IsRequired: true}, {ID: 4191, Name: "Аннотация", IsRequired: true}, {ID: 90001, Name: "Единиц в одном товаре", Type: "Integer", IsRequired: true}, {ID: 90002, Name: "Страна производства", DictionaryID: 90002, IsRequired: true}}
	if ch == "wb" {
		r.Channel.Category = ce.Category{ID: "900003"}
		r.Channel.Attributes = map[string]any{"15000001": "Россия", "15000002": "99"}
		r.Schema = []ce.Attribute{{CharcID: 15000001, Name: "Страна производства", Required: true, CharcType: 1, MaxCount: 1}, {CharcID: 15000002, Name: "Диаметр горшка", Required: true, CharcType: 4, MaxCount: 1}, {CharcID: 15000003, Name: "Код ТН ВЭД", Required: true, CharcType: 1, MaxCount: 1}}
	}
	return r
}
func TestCatalogPayloadUsesSharedContentAndFrozenPackaging(t *testing.T) {
	o, e := BuildOzonCard(cardFixture("ozon"), false)
	if e != nil {
		t.Fatal(e)
	}
	item := o["items"].([]any)[0].(map[string]any)
	if item["name"] != "Название площадки" || item["depth"] != int64(305) || item["weight"] != int64(1250) || item["price"] != "5000.25" || item["vat"] != "0" {
		t.Fatalf("incorrect Ozon payload: %#v", item)
	}
	attrs := item["attributes"].([]map[string]any)
	found := false
	for _, a := range attrs {
		if a["id"] == int64(90002) {
			found = true
			values := a["values"].([]map[string]any)
			if values[0]["dictionary_value_id"] != int64(900103) {
				t.Fatal("dictionary ID lost")
			}
		}
	}
	if !found {
		t.Fatal("required country missing")
	}
	w, e := BuildWBCard(cardFixture("wb"), false)
	if e != nil {
		t.Fatal(e)
	}
	v := w[0]["variants"].([]any)[0].(map[string]any)
	dims := v["dimensions"].(map[string]any)
	if dims["length"] != int64(31) || dims["weightBrutto"] != 1.25 {
		t.Fatalf("WB units incorrect: %#v", dims)
	}
	for _, a := range v["characteristics"].([]map[string]any) {
		if a["id"] == int64(15000002) && a["value"] != float64(13) {
			t.Fatal("WB numeric characteristic became text")
		}
	}
}
func TestCatalogCreationWithoutDescription(t *testing.T) {
	wb := cardFixture("wb")
	wb.Description, wb.Marketplace.Description = "", ""
	cards, err := BuildWBCard(wb, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cards[0]["variants"].([]any)[0].(map[string]any)["description"]; ok {
		t.Fatal("empty WB description sent")
	}
	ozon := cardFixture("ozon")
	ozon.Description, ozon.Marketplace.Description = "", ""
	if _, err := BuildOzonCard(ozon, false); err == nil || !strings.Contains(err.Error(), "Аннотация") {
		t.Fatalf("missing required annotation: %v", err)
	}
	for i := range ozon.Schema {
		if ozon.Schema[i].ID == 4191 {
			ozon.Schema[i].IsRequired = false
		}
	}
	if _, err := BuildOzonCard(ozon, false); err != nil {
		t.Fatal(err)
	}
}

func TestOzonTransportWeightPreservesCanonicalGrams(t *testing.T) {
	for _, grams := range []float64{1, 1000, 1250} {
		r := cardFixture("ozon")
		r.Packaging.Weight = grams
		body, err := BuildOzonCard(r, false)
		if err != nil {
			t.Fatal(err)
		}
		item := body["items"].([]any)[0].(map[string]any)
		if item["weight"] != int64(grams) || item["weight_unit"] != "g" {
			t.Fatalf("canonical grams converted twice: %#v", item)
		}
	}
}

func TestCatalogRejectsInvalidDictionaryAndPrivateImages(t *testing.T) {
	r := cardFixture("ozon")
	r.Channel.Attributes["90002"] = "Россия"
	if _, e := BuildOzonCard(r, false); e == nil {
		t.Fatal("dictionary text accepted without ID")
	}
	r = cardFixture("ozon")
	r.Images = []string{"http://127.0.0.1:8092/a.jpg"}
	if _, e := BuildOzonCard(r, false); e == nil {
		t.Fatal("local image accepted for live API")
	}
	if _, e := BuildOzonCard(r, true); e != nil {
		t.Fatal(e)
	}
}

func TestWBUpdatedGalleryReportsCountBeforeCompleting(t *testing.T) {
	publisher := NewMockCatalog()
	mock := publisher.Executor.client.Transport.(*catalogMockTransport)
	request := cardFixture("wb")
	request.Action = "updating"
	article := request.SellerArticle("wb")
	card := mockCard{ID: 42, Offer: article, Images: request.Images[:1]}
	mock.cards["wb:"+article] = card
	count := len(request.Images)
	progress := ce.Progress{Stage: "price", IDs: ce.RemoteIDs{ProductID: "42", OfferID: article}, PhotoCount: &count, PhotoWrite: request.Images, WBPhotoMatching: true}
	result, err := publisher.Advance(t.Context(), "wb", request, progress)
	if err != nil || result.Status != "queued" || !strings.Contains(result.Message, "1 фото, ожидалось 2") || !strings.Contains(result.Message, "Цена и скидка не менялись") {
		t.Fatalf("WB gallery count mismatch hidden: %+v, %v", result, err)
	}
	progress.Checks = 90
	result, err = publisher.Advance(t.Context(), "wb", request, progress)
	if err != nil || result.Status != "needs_attention" || !strings.Contains(result.Message, "1 фото, ожидалось 2") {
		t.Fatalf("terminal WB photo mismatch hidden: %+v, %v", result, err)
	}
	card.Images = request.Images
	mock.cards["wb:"+article] = card
	result, err = publisher.Advance(t.Context(), "wb", request, progress)
	if err != nil || result.Status != "synced" {
		t.Fatalf("fully verified WB photos did not finish: %+v, %v", result, err)
	}
}

func TestCatalogPublicationReadyForNextStep(t *testing.T) {
	for _, channel := range []string{"ozon", "wb"} {
		t.Run(channel, func(t *testing.T) {
			publisher := NewMockCatalog()
			request := cardFixture(channel)
			pollStage := "ozon-poll"
			if channel == "wb" {
				pollStage = "reconcile"
			}
			advance := func(previous ce.Progress, wantStage string, wantReady bool) ce.Progress {
				t.Helper()
				result, err := publisher.Advance(t.Context(), channel, request, previous)
				if err != nil || result.Status != "queued" || result.Progress.Stage != wantStage || result.ReadyForNextStep != wantReady {
					t.Fatalf("%q -> %q: want queued, stage %q, ready %t; got %+v, error %v", previous.Stage, result.Progress.Stage, wantStage, wantReady, result, err)
				}
				return result.Progress
			}

			// A receipt whose article/import task is not visible yet must keep its polling delay.
			pending := ce.Progress{Stage: pollStage, CreateAttempted: true, TaskID: 123}
			advance(pending, pollStage, false)
			prepared := advance(ce.Progress{}, "create", true)
			submitted := advance(prepared, pollStage, false)
			if channel == "ozon" {
				advance(submitted, "ozon-readback", true)
			} else {
				advance(submitted, "media", true)
			}
		})
	}
}

func TestCatalogMockRunsFullVendorProtocolsAndLinksWithoutCreating(t *testing.T) {
	for _, channel := range []string{"ozon", "wb"} {
		t.Run(channel, func(t *testing.T) {
			p := NewMockCatalog()
			r := cardFixture(channel)
			s := ce.Progress{}
			writes := 0
			for i := 0; i < 12; i++ {
				result, e := p.Advance(context.Background(), channel, r, s)
				if e != nil {
					t.Fatal(e)
				}
				if s.Stage == "create" {
					writes++
				}
				s = result.Progress
				if result.Status == "created" {
					break
				}
			}
			if s.IDs.ProductID == "" || writes != 1 {
				t.Fatalf("protocol did not finish exactly once: %+v writes=%d", s, writes)
			}
			_, e := p.Advance(context.Background(), channel, r, ce.Progress{})
			if e == nil || !strings.Contains(e.Error(), "уже существует") {
				t.Fatalf("duplicate article was not blocked: %v", e)
			}
			r.Channel.Mode = "link"
			r.Channel.ExistingID = r.Marketplace.Article
			r.Schema = nil
			r.Images = nil
			result, e := p.Advance(context.Background(), channel, r, ce.Progress{})
			if e != nil || result.Status != "linked" || result.Progress.IDs.ProductID != s.IDs.ProductID {
				t.Fatalf("link failed: %+v %v", result, e)
			}
			// A restarted worker must reconcile a submitted request, not create again.
			r = cardFixture(channel)
			result, e = p.Advance(context.Background(), channel, r, ce.Progress{Stage: "reconcile", CreateAttempted: true})
			if e != nil || result.Progress.IDs.ProductID != s.IDs.ProductID {
				t.Fatalf("recovery failed: %v", e)
			}
		})
	}
}

type rejectCatalogNetwork struct{}

func (rejectCatalogNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("test lost response")
}
func TestCatalogLostCreateResponseNeverResends(t *testing.T) {
	for _, ch := range []string{"ozon", "wb"} {
		p := NewMockCatalog()
		transport := p.Executor.client.Transport
		p.Executor.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/v3/product/import" || req.URL.Path == "/content/v2/cards/upload" {
				return rejectCatalogNetwork{}.RoundTrip(req)
			}
			return transport.RoundTrip(req)
		})}
		result, e := p.Advance(context.Background(), ch, cardFixture(ch), ce.Progress{Stage: "create"})
		if e != nil || result.Progress.Stage != "reconcile" || !result.Progress.CreateAttempted {
			t.Fatalf("unsafe recovery: %+v %v", result, e)
		}
	}
}
func TestCatalogOzonHTTP200WithAttributeErrorsIsFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"items": []any{map[string]any{"offer_id": "fixture-13", "product_id": 123, "status": "imported", "errors": []any{map[string]any{"code": "required", "message": "Нет страны", "level": "error"}}}}}})
	}))
	defer server.Close()
	p := NewMockCatalog()
	p.Executor.ozonBase = server.URL
	p.Executor.client = server.Client()
	_, e := p.Advance(context.Background(), "ozon", cardFixture("ozon"), ce.Progress{Stage: "ozon-poll", TaskID: 123})
	if e == nil || !strings.Contains(e.Error(), "Нет страны") {
		t.Fatalf("API error was treated as success: %v", e)
	}
}
func TestCatalogMockTransportCannotReachSeller(t *testing.T) {
	p := NewMockCatalog()
	p.Executor.ozonBase = defaultOzonBase
	if _, e := p.Executor.LookupEditorCard(context.Background(), "ozon", "fixture"); e == nil {
		t.Fatal("mock allowed external endpoint")
	}
}

func TestCatalogWBCurrentBatchErrorsAreNotIgnored(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"items":[{"errors":{"fixture-13":["Неверный ТН ВЭД"]}}],"cursor":{"next":false}},"error":false}`))
	}))
	defer server.Close()
	p := NewMockCatalog()
	p.Executor.wbContentBase = server.URL
	p.Executor.client = server.Client()
	if e := p.wbCardErrors(context.Background(), "fixture-13"); e == nil || !strings.Contains(e.Error(), "Неверный ТН ВЭД") {
		t.Fatalf("batch errors ignored: %v", e)
	}
}
func TestWBCreationIgnoresEarlierAndDifferentSubjectErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"items":[
			{"updatedAt":"2026-12-10T17:00:00Z","subjects":{"nobilis":{"id":6015}},"errors":{"nobilis":["Старый отказ"]}},
			{"updatedAt":"2026-12-10T17:02:00Z","subjects":{"nobilis":{"id":6483}},"errors":{"nobilis":["Другая категория"]}},
			{"updatedAt":"2026-12-10T17:02:01Z","subjects":{"nobilis":{"id":6015}},"errors":{"nobilis":["Текущий отказ"]}}
		],"cursor":{"next":false}},"error":false}`))
	}))
	defer server.Close()
	p := NewMockCatalog()
	p.Executor.wbContentBase = server.URL
	p.Executor.client = server.Client()
	sent := time.Date(2026, 12, 10, 17, 1, 0, 0, time.UTC)
	if err := p.wbCardErrorsSince(t.Context(), "nobilis", 6015, &sent); err == nil || !strings.Contains(err.Error(), "Текущий отказ") {
		t.Fatalf("expected the current rejection only, got %v", err)
	}
	if err := p.wbCardErrorsSince(t.Context(), "nobilis", 7295, &sent); err != nil {
		t.Fatalf("unrelated rejection stopped a new upload: %v", err)
	}
}

func TestCatalogDefiniteRejectionDoesNotBecomeEndlessReconciliation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"message":"Неверный атрибут"}`))
	}))
	defer server.Close()
	p := NewMockCatalog()
	p.Executor.ozonBase = server.URL
	p.Executor.client = server.Client()
	result, e := p.Advance(context.Background(), "ozon", cardFixture("ozon"), ce.Progress{Stage: "create", CreateAttempted: true})
	if e == nil || result.Progress.CreateAttempted || result.Progress.Stage != "check" {
		t.Fatalf("definite failure cannot be corrected: %+v %v", result, e)
	}
}

func TestEditorReadsExistingCardWithoutCreatingOrChangingIt(t *testing.T) {
	for _, channel := range []string{"wb", "ozon"} {
		t.Run(channel, func(t *testing.T) {
			p := NewMockCatalog()
			request := cardFixture(channel)
			progress := ce.Progress{}
			for i := 0; i < 14; i++ {
				result, err := p.Advance(context.Background(), channel, request, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = result.Progress
				if result.Status == "created" {
					break
				}
			}
			transport := p.Executor.client.Transport.(*catalogMockTransport)
			serial := transport.serial
			card, err := p.Executor.ReadEditorCard(context.Background(), channel, request.Marketplace.Article)
			if err != nil {
				t.Fatal(err)
			}
			if card.ExternalIDs.ProductID != progress.IDs.ProductID || card.Card.Name != "Название площадки" || card.Card.Marketplace.Article != request.Marketplace.Article || len(card.Card.Channel.Attributes) == 0 || card.Card.Channel.Category.ID == "" {
				t.Fatalf("existing card fields were not loaded: %+v", card)
			}
			// Tabs opened before the article-based editor use this response shape.
			raw, err := p.Executor.ReadEditorReference(t.Context(), channel, "existing", 0, 0, 0, request.Marketplace.Article)
			if err != nil {
				t.Fatal(err)
			}
			var legacy struct {
				Card   ce.RemoteIDs  `json:"card"`
				Editor ce.RemoteCard `json:"editor"`
			}
			if err := json.Unmarshal(raw, &legacy); err != nil || legacy.Card.ProductID != card.ExternalIDs.ProductID ||
				legacy.Editor.ExternalIDs.OfferID != request.Marketplace.Article || legacy.Editor.Card.Channel.Category.ID == "" {
				t.Fatalf("incomplete existing-card lookup for an open tab: %s (%v)", raw, err)
			}
			if transport.serial != serial {
				t.Fatal("reading a card created another product")
			}
			if channel == "ozon" && (card.Card.Marketplace.BrandID != 900101 || card.Card.Marketplace.Model != "Нолина") {
				t.Fatal("dictionary or model lost")
			}
		})
	}
}

func TestExistingRemoteEmptyDescriptionDoesNotRestoreOldSiteContent(t *testing.T) {
	r := cardFixture("wb")
	r.Action = "updating"
	r.Marketplace.ContentFromMarketplace = true
	r.Marketplace.Description = ""
	r.Description = "Описание старой карточки сайта"
	body, err := BuildWBCard(r, true)
	if err != nil {
		t.Fatal(err)
	}
	variant := body[0]["variants"].([]any)[0].(map[string]any)
	if variant["description"] != "" {
		t.Fatal("old site description was restored", variant["description"])
	}
}

func TestManualWBPhotoReadbackNeverPublishesMediaOrPrices(t *testing.T) {
	publisher := NewMockCatalog()
	transport := publisher.Executor.client.Transport
	mock := transport.(*catalogMockTransport)
	request := cardFixture("wb")
	request.Action = "updating"
	request.ExistingID = "42"
	article := request.SellerArticle("wb")
	count := len(request.Images)
	progress := ce.Progress{Stage: ce.WBLinkedGalleryReadback, IDs: ce.RemoteIDs{ProductID: "42", OfferID: article}, UpdateRequest: &request, PhotoCount: &count, PhotoWrite: request.Images, WBPhotoMatching: true}
	publisher.Executor.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/content/v2/get/cards/list" {
			t.Fatalf("unexpected marketplace request %s", r.URL.Path)
		}
		return transport.RoundTrip(r)
	})
	mock.cards["wb:"+article] = mockCard{ID: 42, Offer: article, Images: request.Images}
	protected := progress
	protected.RequireWBVideo = true
	if got, err := publisher.Advance(t.Context(), "wb", request, protected); err != nil || got.Status != "needs_attention" || got.Message != "Wildberries не подтвердил наличие видео. Галерея не изменялась." {
		t.Fatalf("missing video %+v %v", got, err)
	}
	implicit := request
	implicit.Channel.Gallery = nil
	implicit.PreserveChannelGallery = false
	protected.UpdateRequest = &implicit
	for _, n := range []int{1, count} {
		mock.cards["wb:"+article] = mockCard{ID: 42, Offer: article, Images: append([]string{"https://example.org/cover.jpg"}, request.Images[:n]...), Document: map[string]any{"video": "https://example.org/player.m3u8"}}
		got, err := publisher.Advance(t.Context(), "wb", implicit, protected)
		if err != nil || (got.Status == "synced") != (n == count) || n < count && got.Status != "needs_attention" {
			t.Fatalf("protected %d: %+v %v", n, got, err)
		}
	}
	for _, images := range [][]string{request.Images[:1], request.Images} {
		mock.cards["wb:"+article] = mockCard{ID: 42, Offer: article, Images: images}
		result, err := publisher.Advance(t.Context(), "wb", request, progress)
		if err != nil {
			t.Fatal(err)
		}
		if len(images) < count {
			if result.Status != "needs_attention" || result.Progress.Stage != ce.WBLinkedGalleryReadback {
				t.Fatalf("incomplete %+v", result)
			}
		} else if result.Status != "synced" || result.Progress.Stage != "done" {
			t.Fatalf("confirmed %+v", result)
		}
	}
}

func TestAppendAvailablePreservesCoverAndLimit(t *testing.T) {
	m := &catalogPhotoMatcher{exactURLs: true}
	for _, limit := range []int{6, 15, 30} {
		live := []string{"cover"}
		for len(live) < limit-1 {
			live = append(live, live[len(live)-1]+"x")
		}
		filled, left, err := m.appendAvailable(t.Context(), live, []string{"cover", "new", "new", "other"}, limit)
		if err != nil || left != 1 || len(filled) != limit || filled[limit-1] != "new" || strings.Join(filled[:limit-1], " ") != strings.Join(live, " ") {
			t.Fatalf("%v %v %v", filled, left, err)
		}
	}
}
