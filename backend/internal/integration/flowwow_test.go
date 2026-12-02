package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type flowwowRoundTrip func(*http.Request) (*http.Response, error)

func (f flowwowRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func flowwowFixtureRequest() ce.Request {
	return ce.Request{SKU: "SITE-1", Name: "Фикус с сайта", Description: "Описание сайта", PriceMinor: 123456, Images: []string{"https://images.example.test/plant.jpg"}, Channel: ce.Channel{Category: ce.Category{ID: "101"}, Attributes: map[string]any{"height": map[string]any{"val": 30, "measure": 3}, "stock": 5}}}
}
func TestFlowwowCreateUpdateAndInventory(t *testing.T) {
	ctx := context.Background()
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	p := ce.Progress{}
	for i := 0; i < 3; i++ {
		out, e := c.Advance(ctx, "flowwow", r, p)
		if e != nil {
			t.Fatal(e)
		}
		p = out.Progress
		if i == 0 && p.Stage != "create" {
			t.Fatalf("stage %s", p.Stage)
		}
		if i == 2 && out.Status != "synced" {
			t.Fatalf("result %+v", out)
		}
	}
	remote, e := c.find(ctx, "SITE-1", "")
	if e != nil || remote == nil || remote.Name != r.Name || remote.Stock != 5 {
		t.Fatalf("remote %+v %v", remote, e)
	}
	id := remote.ProductID
	// Shape observed in the real Seller API: retain the existing exemption.
	mock := c.client.Transport.(*flowwowMockTransport)
	card := mock.cards["SITE-1"]
	card.Properties["complianceDocuments"] = []any{map[string]any{"type": 4, "link": nil}}
	card.Properties["isFlowering"] = 0
	mock.cards["SITE-1"] = card
	r.Name = "Новое название"
	r.Description = "Новое описание"
	r.PriceMinor = 223344
	r.Action = "update"
	p = ce.Progress{}
	for i := 0; i < 3; i++ {
		out, e := c.Advance(ctx, "flowwow", r, p)
		if e != nil {
			t.Fatal(e)
		}
		p = out.Progress
	}
	remote, _ = c.find(ctx, "SITE-1", "")
	if remote.ProductID != id || remote.Name != r.Name || remote.Price != "1234.56" {
		t.Fatalf("update %+v", remote)
	}
	documents, _ := json.Marshal(remote.Properties["complianceDocuments"])
	if string(documents) != `[{"link":null,"type":4}]` {
		t.Fatalf("lost compliance documents: %s", documents)
	}
	if flowering, ok := remote.Properties["isFlowering"].(bool); !ok || flowering {
		t.Fatalf("numeric false was not normalized: %#v", remote.Properties["isFlowering"])
	}
	card = mock.cards["SITE-1"]
	card.Discount = "7"
	mock.cards["SITE-1"] = card
	price := ce.Request{Action: "price", ExistingID: "SITE-1", Price: &ce.PriceRequest{TargetID: fmt.Sprint(id), PriceMinor: 340099}}
	p = ce.Progress{}
	for i := 0; i < 3; i++ {
		out, err := c.Advance(ctx, "flowwow", price, p)
		if err != nil {
			t.Fatal(err)
		}
		p = out.Progress
		if i == 2 && out.Status != "synced" {
			t.Fatalf("price: %+v", out)
		}
	}
	if e = c.SyncStock(ctx, "SITE-1", fmt.Sprint(id), 0); e != nil {
		t.Fatal(e)
	}
	remote, _ = c.find(ctx, "SITE-1", "")
	if remote.Price != "3400.99" || remote.Discount != "7" || remote.Stock != 0 {
		t.Fatalf("inventory or approved price %+v", remote)
	}
}
func TestFlowwowRetriesLockedUpdateOfSameCard(t *testing.T) {
	ctx := t.Context()
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	var progress ce.Progress
	for range 3 {
		result, err := client.Advance(ctx, "flowwow", request, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = result.Progress
	}
	ids := progress.IDs
	request.Action = "update"
	request.Images = []string{"https://images.example.test/new-cover.jpg"}
	transport := client.client.Transport
	locked := true
	updates := 0
	client.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/apiseller/products/create":
			t.Fatal("retry attempted to create a new Flowwow card")
		case "/apiseller/products/update":
			updates++
			if locked {
				return &http.Response{StatusCode: http.StatusLocked, Header: http.Header{"Retry-After": {"120"}},
					Body: io.NopCloser(strings.NewReader(`{"message":"Editing locked"}`))}, nil
			}
		}
		return transport.RoundTrip(r)
	})

	prepared, err := client.Advance(ctx, "flowwow", request, ce.Progress{})
	if err != nil || prepared.Progress.Stage != "update" || prepared.Progress.IDs != ids {
		t.Fatalf("prepare linked card: %+v, %v", prepared, err)
	}
	waiting, err := client.Advance(ctx, "flowwow", request, prepared.Progress)
	if err != nil || waiting.Status != "queued" || waiting.RetryAfter != 2*time.Minute ||
		waiting.Progress.Stage != "update" || waiting.Progress.IDs != ids || waiting.Progress.FlowwowLockedSince == nil {
		t.Fatalf("first lock: %+v, %v", waiting, err)
	}

	since := time.Now().Add(-14 * time.Minute)
	expiring := waiting.Progress
	expiring.FlowwowLockedSince = &since
	failure, err := client.Advance(ctx, "flowwow", request, expiring)
	if err != nil || failure.Status != "failed" || failure.RetryAfter != 0 ||
		!strings.Contains(failure.Message, "HTTP 423") || !strings.Contains(failure.Message, "Editing locked") {
		t.Fatalf("persistent lock: %+v, %v", failure, err)
	}

	locked = false
	expiredAt := time.Now().Add(-16 * time.Minute)
	expired := waiting.Progress
	expired.FlowwowLockedSince = &expiredAt
	result, err := client.Advance(ctx, "flowwow", request, expired)
	if err != nil || result.Status != "failed" || result.Progress.FlowwowLockedSince != nil || updates != 2 {
		t.Fatalf("expired retry contacted the card: %+v, %v, %d writes", result, err, updates)
	}
	sent, err := client.Advance(ctx, "flowwow", request, waiting.Progress)
	if err != nil || sent.Status != "queued" || sent.Progress.Stage != "verify" ||
		sent.Progress.FlowwowLockedSince != nil || sent.Progress.IDs != ids {
		t.Fatalf("resume linked update: %+v, %v", sent, err)
	}
	verified, err := client.Advance(ctx, "flowwow", request, sent.Progress)
	if err != nil || verified.Status != "synced" || verified.Progress.IDs != ids || updates != 3 {
		t.Fatalf("verify linked update: %+v, %v, %d writes", verified, err, updates)
	}
}

func TestFlowwowExistingLookupAppliesMarketplaceContentAndPreservesPrice(t *testing.T) {
	ctx := t.Context()
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	request.Action = "create"
	request.Channel.PriceMinor = 208033
	run := func() string {
		t.Helper()
		p := ce.Progress{}
		status := ""
		for range 3 {
			result, err := client.Advance(ctx, "flowwow", request, p)
			if err != nil {
				t.Fatal(err)
			}
			p, status = result.Progress, result.Status
		}
		return status
	}
	if status := run(); status != "synced" {
		t.Fatal(status)
	}
	raw, err := client.Reference(ctx, "existing", request.SKU)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Card FlowwowProduct `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || response.Card.ProductID <= 0 || response.Card.Price != "2080.33" {
		t.Fatalf("lookup: %+v %v", response, err)
	}
	request.Action = "link"
	request.Channel.ExistingID = fmt.Sprint(response.Card.ProductID)
	request.Channel.Content = &ce.ChannelContent{Name: "Название площадки", Description: "Описание площадки"}
	request.Channel.PriceMinor = 300000
	if status := run(); status != "synced" {
		t.Fatal(status)
	}
	card, err := client.find(ctx, request.SKU, "")
	if err != nil || card == nil || card.ProductID != response.Card.ProductID ||
		card.Name != request.Channel.Content.Name || card.Description != request.Channel.Content.Description ||
		card.Price != response.Card.Price {
		t.Fatalf("updated card: %+v %v", card, err)
	}
}

func TestFlowwowLostCreateIsNeverReplayed(t *testing.T) {
	c := NewMockFlowwowClient()
	transport := c.client.Transport
	creates := 0
	c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/create") {
			creates++
			_, e := transport.RoundTrip(r)
			if e != nil {
				t.Fatal(e)
			}
			return nil, errors.New("lost response")
		}
		return transport.RoundTrip(r)
	})
	req := flowwowFixtureRequest()
	out, e := c.Advance(context.Background(), "flowwow", req, ce.Progress{})
	if e != nil {
		t.Fatal(e)
	}
	p := out.Progress
	p.CreateAttempted = true
	_, e = c.Advance(context.Background(), "flowwow", req, p)
	if e == nil {
		t.Fatal("expected lost response")
	}
	p.Stage = "reconcile"
	out, e = c.Advance(context.Background(), "flowwow", req, p)
	if e != nil || out.Progress.Stage != "update" || creates != 1 {
		t.Fatalf("%+v %v creates=%d", out, e, creates)
	}
	p = ce.Progress{Stage: "reconcile", CreateAttempted: true}
	req.SKU = "MISSING"
	out, e = c.Advance(context.Background(), "flowwow", req, p)
	if e != nil || out.Status != "needs_attention" || creates != 1 {
		t.Fatalf("missing %+v %v creates=%d", out, e, creates)
	}
}
func TestFlowwowBatchErrorAndIdentityValidation(t *testing.T) {
	for _, response := range []string{`{"data":[],"errors":[{"offerId":"SITE-1","message":"invalid field"}]}`, `{"data":[{"offerId":"OTHER","productId":1}]}`, `{}`, `not json`} {
		c := NewFlowwowClient("secret", "10")
		c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer secret" || r.URL.Query().Get("shopId") != "10" {
				t.Fatal("wrong authorization/scope")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})
		_, e := c.batch(context.Background(), "PUT", "prices/put", "offers", map[string]any{"offerId": "SITE-1", "price": "100.00"})
		if e == nil {
			t.Fatal("accepted failed/unconfirmed batch", response)
		}
	}
}
func TestFlowwowSchemaAndImageValidation(t *testing.T) {
	var fields []FlowwowField
	if e := json.Unmarshal([]byte(`[{"field":"stock","name":"Остаток","type":"decimal","required":true,"minValue":1,"dependsOn":["productionTime"]},{"field":"productionTime","name":"Срок","type":"measure","required":true,"dependsOn":["stock"],"measure":[{"id":7}]}]`), &fields); e != nil {
		t.Fatal(e)
	}
	if e := ValidateFlowwowFields(fields, map[string]any{"stock": 2}); e != nil {
		t.Fatal(e)
	}
	for _, values := range []map[string]any{{}, {"stock": 0}, {"stock": 2, "productionTime": map[string]any{"val": 30, "measure": 7}}, {"productionTime": map[string]any{"val": 30, "measure": 99}}} {
		if e := ValidateFlowwowFields(fields, values); e == nil {
			t.Fatal("accepted invalid fields", values)
		}
	}
	for _, s := range []string{"http://example.com/a.jpg", "https://localhost/a.jpg", "https://127.0.0.1/a.jpg", "https://10.0.0.1/a.jpg", "https://[::1]/a.jpg", "https://169.254.169.254/a.jpg", "https://a:b@example.com/a.jpg"} {
		if publicFlowwowImage(s) {
			t.Fatal("accepted private image", s)
		}
	}
}

func TestFlowwowComplianceDocumentsValidation(t *testing.T) {
	var fields []FlowwowField
	if err := json.Unmarshal([]byte(`[{"field":"complianceDocuments","name":"Документ соответствия","type":"compliance_documents","maxItems":1,"values":[{"id":4}]}]`), &fields); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFlowwowFields(fields, map[string]any{"complianceDocuments": []any{map[string]any{"type": 4, "link": nil}}}); err != nil {
		t.Fatal(err)
	}
	for _, docs := range []any{"invalid", []any{map[string]any{"type": 999}}, []any{map[string]any{"type": 4, "link": 23}}, []any{map[string]any{"type": 4}, map[string]any{"type": 4}}} {
		if err := ValidateFlowwowFields(fields, map[string]any{"complianceDocuments": docs}); err == nil {
			t.Fatalf("accepted invalid documents: %#v", docs)
		}
	}
}

func TestFlowwowValidationDiagnosticsRedactCredentials(t *testing.T) {
	c := NewFlowwowClient("secret-value", "1")
	c.client.Transport = flowwowRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"message":"Invalid product secret-value","fields":[{"path":"products.0.width","messages":["required"]}],"trace":{"private":"hidden"}}`))}, nil
	})
	_, _, err := c.Products(context.Background(), map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "products.0.width: required") || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "hidden") {
		t.Fatal(err)
	}
}

func TestFlowwowSixPhotosAndAllowedUpdateFields(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	r.Images = nil
	for i := 0; i < 8; i++ {
		r.Images = append(r.Images, fmt.Sprintf("https://images.example.test/photo-%d.jpg", i))
	}
	advance := func() {
		t.Helper()
		p := ce.Progress{}
		for i := 0; i < 3; i++ {
			out, err := c.Advance(context.Background(), "flowwow", r, p)
			if err != nil {
				t.Fatal(err)
			}
			p = out.Progress
			if i == 2 && out.Status != "synced" {
				t.Fatal(out)
			}
		}
	}
	advance()
	m := c.client.Transport.(*flowwowMockTransport)
	card := m.cards[r.SKU]
	card.VAT = "0"
	card.Images = append([]string{"https://seller.example.com/manual.jpg"}, card.Images...)
	m.cards[r.SKU] = card
	previous := &ce.SitePhotoBaseline{Before: append([]string(nil), r.Images...)}
	r.Images[0] = "https://images.example.test/new-cover.jpg"
	r.Images[1] = "https://images.example.test/new-side.jpg"
	base := c.client.Transport
	c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/update") {
			raw, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(strings.NewReader(string(raw)))
			var b struct {
				Products []map[string]any `json:"products"`
			}
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			item := b.Products[0]
			if _, ok := item["vat"]; ok {
				t.Fatal("undeclared VAT sent")
			}
			if _, ok := item["isPostDelivery"]; ok {
				t.Fatal("undeclared delivery flag sent")
			}
			if len(item["images"].([]any)) != 6 {
				t.Fatal("vendor photo limit ignored")
			}
		}
		return base.RoundTrip(req)
	})
	r.Action = "update"
	r.SavedContent = true
	p := ce.Progress{SitePhotos: previous}
	// All seller photos are replaced even if the previous baseline was
	// captured before the site's change and the remote gallery is over limit.
	for i := 0; i < 3; i++ {
		out, err := c.Advance(context.Background(), "flowwow", r, p)
		if err != nil || i == 2 && out.Status != "synced" {
			t.Fatalf("replacement failed at %s: %+v, %v", p.Stage, out, err)
		}
		p = out.Progress
	}
	remote, err := c.find(context.Background(), r.SKU, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(remote.Images) != 6 {
		t.Fatal(remote.Images)
	}
	for i, url := range remote.Images {
		if url != r.Images[i] {
			t.Fatal("photo order changed")
		}
	}
	remote.Images[0], remote.Images[1] = remote.Images[1], remote.Images[0]
	confirmed, err := confirmFlowwowGallery(context.Background(), nil, r.Images[:6], remote.Images)
	if err != nil || !confirmed {
		t.Fatalf("equivalent Flowwow readback order was not accepted: %t, %v", confirmed, err)
	}
}

func TestFlowwowStructuredBatchError(t *testing.T) {
	c := NewFlowwowClient("secret-value", "1")
	c.client.Transport = flowwowRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"errors":[{"message":{"images":"too many secret-value"}}]}`))}, nil
	})
	_, err := c.batch(context.Background(), "POST", "products/update", "products", map[string]any{"offerId": "210"})
	var invalid *FlowwowValidationError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "images") || strings.Contains(err.Error(), "secret-value") {
		t.Fatal(err)
	}
}
func TestFlowwowUpdateCannotMoveCategoryOrCreateMissingLinkedCard(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	r.Action = "update"
	out, e := c.Advance(context.Background(), "flowwow", r, ce.Progress{})
	if e != nil || out.Status != "failed" || out.Progress.Stage == "create" {
		t.Fatalf("%+v %v", out, e)
	}
	_, e = c.productPayload(context.Background(), r, "SITE-1", &FlowwowProduct{Type: 1, SubCategoryID: 999})
	if e == nil {
		t.Fatal("allowed category change")
	}
}

func TestFlowwowRespectsRetryAfterWithoutResending(t *testing.T) {
	c := NewFlowwowClient("secret", "1")
	calls := 0
	c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"120"}}, Body: io.NopCloser(strings.NewReader(`{"message":"slow down"}`))}, nil
	})
	for i := 0; i < 2; i++ {
		_, _, err := c.Products(context.Background(), map[string]any{})
		var remote *FlowwowError
		if !errors.As(err, &remote) || remote.Status != 429 {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("ignored Retry-After", calls)
	}
}

func TestFlowwowDefinitiveCreateRejectionCanBeCorrected(t *testing.T) {
	for _, status := range []int{200, 400, 429} {
		c := NewMockFlowwowClient()
		req := flowwowFixtureRequest()
		prepared, e := c.Advance(context.Background(), "flowwow", req, ce.Progress{})
		if e != nil {
			t.Fatal(e)
		}
		c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"1"}}, Body: io.NopCloser(strings.NewReader(`{"errors":[{"offerId":"SITE-1","message":"invalid field"}]}`))}, nil
		})
		p := prepared.Progress
		p.CreateAttempted = true
		out, e := c.Advance(context.Background(), "flowwow", req, p)
		if e != nil || out.Progress.CreateAttempted {
			t.Fatalf("status=%d result=%+v err=%v", status, out, e)
		}
		if status == 429 {
			if out.Status != "queued" || out.Progress.Stage != "create" {
				t.Fatal(out)
			}
		} else if out.Status != "failed" || out.Progress.Stage != "" {
			t.Fatal(out)
		}
	}
}

func TestFlowwowSeasonalPackagingPreservesExistingCard(t *testing.T) {
	ctx := t.Context()
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	mock.postal = true
	original := FlowwowProduct{
		OfferID: "seasonal-card", ProductID: 982, Type: 1, SubCategoryID: 101,
		Name: "Название в магазине Flowwow", Description: "Описание", Price: "2990.50", Discount: "12",
		IsPostDelivery: true, Stock: 4, Images: []string{"https://images.example.test/plant.jpg"},
		Properties: map[string]any{"height": map[string]any{"val": 45, "measure": 3}},
	}
	mock.cards[original.OfferID] = original
	request := ce.Request{
		Action: "update", ExistingID: original.OfferID, PackagingOnly: true,
		Packaging: ce.Packaging{Season: "winter", Length: 40, Width: 20, Height: 50, Weight: 1750},
	}
	progress := ce.Progress{}
	advance := func() ce.Result {
		t.Helper()
		result, err := client.Advance(ctx, "flowwow", request, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = result.Progress
		return result
	}
	if result := advance(); result.Progress.Stage != "update" {
		t.Fatalf("initial stage = %+v", result)
	}
	if result := advance(); result.Progress.Stage != "verify" {
		t.Fatalf("update stage = %+v", result)
	}
	// Simulate recovery from a lost write receipt.
	progress.Native = nil
	if result := advance(); result.Status != "synced" {
		t.Fatalf("readback = %+v", result)
	}
	saved := mock.cards[original.OfferID]
	if saved.ProductID != original.ProductID || saved.Name != original.Name || saved.Description != original.Description ||
		saved.Price != original.Price || saved.Discount != original.Discount || saved.Stock != original.Stock ||
		len(saved.Images) != 1 || saved.Images[0] != original.Images[0] {
		t.Fatalf("packaging changed seller content: %+v", saved)
	}
	got, _ := json.Marshal(saved.Properties["postWeight"])
	if string(got) != `{"measure":2,"val":1750}` {
		t.Fatalf("postWeight = %s", got)
	}
	got, _ = json.Marshal(saved.Properties["height"])
	if string(got) != `{"measure":3,"val":45}` {
		t.Fatalf("plant height = %s", got)
	}

	saved.IsPostDelivery = false
	mock.cards[original.OfferID] = saved
	progress = ce.Progress{}
	advance()
	if result := advance(); result.Status != "failed" {
		t.Fatalf("postal delivery off = %+v", result)
	}
}

func TestFlowwowHeightUsesDocumentedCentimetreIDWithoutLabel(t *testing.T) {
	var field FlowwowField
	if err := json.Unmarshal([]byte(`{"name":"Высота","field":"height","type":"measure","measure":[{"id":6},{"id":3}]}`), &field); err != nil {
		t.Fatal(err)
	}
	code, value := flowwowPlantMeasurement(field, map[string]any{"height_cm": 30})
	wire, _ := json.Marshal(value)
	if code != "height_cm" || string(wire) != `{"measure":3,"val":30}` {
		t.Fatalf("height %s: %s", code, wire)
	}
	field.Measure = field.Measure[:1]
	if code, _ := flowwowPlantMeasurement(field, map[string]any{"height_cm": 30}); code != "" {
		t.Fatal("centimetres sent as inches")
	}
}
