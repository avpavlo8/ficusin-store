package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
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
	card.Properties["composition"] = ""
	card.Properties["canAdditional"] = false
	card.Properties["flowerSize"] = 2
	delete(card.Properties, "stock")
	card.Stock = 0
	card.Discount = "12"
	mock.cards["SITE-1"] = card
	r.Name = "Новое название"
	r.Channel.Name = &r.Name
	r.Description = "Новое описание"
	// Values in a previously hydrated editor plan can lag behind seller edits.
	r.Channel.Attributes["isFlowering"] = true
	r.Channel.Attributes["complianceDocuments"] = []any{map[string]any{"type": 4, "link": "https://old.example/doc"}}
	r.PriceMinor = 223344
	r.Action = "update"
	delete(r.Channel.Attributes, "stock")
	waiting, err := c.Advance(ctx, "flowwow", r, ce.Progress{Stage: "update", IDs: p.IDs})
	if err != nil || !waiting.Progress.WaitingStock || waiting.Status != "queued" || waiting.RetryAfter <= 0 || mock.cards[r.SKU].Name == r.Name {
		t.Fatalf("zero stock must suspend only the update: %+v %v", waiting, err)
	}
	r.Channel.Attributes["stock"] = 5
	p = ce.Progress{}
	for i := 0; i < 3; i++ {
		out, e := c.Advance(ctx, "flowwow", r, p)
		if e != nil {
			t.Fatal(e)
		}
		p = out.Progress
	}
	remote, _ = c.find(ctx, "SITE-1", "")
	if remote.ProductID != id || remote.Name != r.Name || remote.Description != "Описание сайта" || p.Stage != "done" || remote.Price != "1234.56" || remote.Discount != "12" || remote.Stock != 5 {
		t.Fatalf("update %+v", remote)
	}
	documents, _ := json.Marshal(remote.Properties["complianceDocuments"])
	if string(documents) != `[{"link":null,"type":4}]` {
		t.Fatalf("lost compliance documents: %s", documents)
	}
	if flowering, ok := remote.Properties["isFlowering"].(bool); !ok || flowering {
		t.Fatalf("numeric false was not normalized: %#v", remote.Properties["isFlowering"])
	}
	transport := c.client.Transport
	c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/apiseller/products", "/apiseller/stocks/put", "/apiseller/products/hide", "/apiseller/products/unhide":
			return transport.RoundTrip(req)
		default:
			t.Fatalf("unexpected stock/visibility request %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	})
	if _, err := c.HideOutOfStock(ctx, "SITE-1", fmt.Sprint(id), nil); err != nil {
		t.Fatal(err)
	}
	if e = c.SyncStock(ctx, "SITE-1", fmt.Sprint(id), 0); e != nil {
		t.Fatal(e)
	}
	remote, _ = c.find(ctx, "SITE-1", "")
	if remote.Price != "1234.56" || remote.Discount != "12" || remote.Stock != 0 {
		t.Fatalf("inventory %+v", remote)
	}
}

func TestFlowwowUpdateKeepsGuardForMeaningfulUnsupportedProperties(t *testing.T) {
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	for field, value := range map[string]any{"composition": "Земля и кора", "unknownFlag": false, "unknownNumber": 0} {
		t.Run(field, func(t *testing.T) {
			remote := &FlowwowProduct{
				Type: 1, SubCategoryID: 101, Price: "1250", Discount: "0",
				Properties: map[string]any{field: value},
			}
			_, err := client.productPayload(context.Background(), request, request.SKU, remote)
			if err == nil || !strings.Contains(err.Error(), field) {
				t.Fatalf("unsupported populated field %s was not protected: %v", field, err)
			}
		})
	}
}

func TestFlowwowReadbackReportsSpecificFieldsBeforeCheckingFiles(t *testing.T) {
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	request.Action = "update"
	mock := client.client.Transport.(*flowwowMockTransport)
	progress := ce.Progress{Stage: "verify", IDs: ce.RemoteIDs{ProductID: "42", OfferID: request.SKU}}
	card := FlowwowProduct{ProductID: 42, OfferID: request.SKU, Type: 1, Name: request.Name, Description: "Прежнее описание", Images: []string{"https://cdn.invalid/unnecessary.jpg"}}
	mock.cards[request.SKU] = card
	result, err := client.Advance(t.Context(), "flowwow", request, progress)
	if err != nil || result.Status != "queued" || !strings.Contains(result.Message, "отличается описание") || strings.Contains(result.Message, "30 минут") {
		t.Fatalf("description mismatch hidden: %+v, %v", result, err)
	}
	card.Description, card.Images = request.Description, nil
	mock.cards[request.SKU] = card
	progress.Checks = 99
	result, err = client.Advance(t.Context(), "flowwow", request, progress)
	if err != nil || result.Status != "needs_attention" || !strings.Contains(result.Message, "0 фото, ожидалось 1") {
		t.Fatalf("terminal photo mismatch hidden: %+v, %v", result, err)
	}
	card.Images = request.Images
	mock.cards[request.SKU] = card
	result, err = client.Advance(t.Context(), "flowwow", request, progress)
	if err != nil || result.Status != "synced" {
		t.Fatalf("fully verified card did not finish: %+v, %v", result, err)
	}
}

func TestFlowwowCreateWithExplicitArticleRejectsExistingCard(t *testing.T) {
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	article := "123456789012"
	request.Action = "create"
	request.Channel.Article = &article

	ready, err := client.Advance(t.Context(), "flowwow", request, ce.Progress{})
	if err != nil || ready.Progress.Stage != "create" {
		t.Fatalf("available offer: %+v, %v", ready, err)
	}
	sent, err := client.Advance(t.Context(), "flowwow", request, ready.Progress)
	if err != nil || sent.Progress.IDs.OfferID != article || sent.Progress.IDs.ProductID == "" {
		t.Fatalf("created with different offer: %+v, %v", sent, err)
	}

	request.Name = "Другой товар"
	blocked, err := client.Advance(t.Context(), "flowwow", request, ce.Progress{})
	if err != nil || blocked.Status != "failed" || blocked.Progress.IDs.ProductID != "" || !strings.Contains(blocked.Message, "уже занят") {
		t.Fatalf("occupied offer adopted: %+v, %v", blocked, err)
	}
}

func TestFlowwowReplacementVerifiesFirstPriceOnlyForNewCard(t *testing.T) {
	ctx := context.Background()
	client := NewMockFlowwowClient()
	request := flowwowFixtureRequest()
	request.Action = "resolve"
	request.Channel.Category.ID = "14"
	request.PriceMinor = 148100
	advance := func(p ce.Progress) ce.Result {
		t.Helper()
		result, err := client.Advance(ctx, "flowwow", request, p)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	create := advance(ce.Progress{})
	if create.Progress.Stage != "create" {
		t.Fatalf("expected new card: %+v", create)
	}
	accepted := advance(create.Progress)
	mock := client.client.Transport.(*flowwowMockTransport)
	card := mock.cards[request.SKU]
	if card.Price != "1481.00" {
		t.Fatalf("first price %q", card.Price)
	}
	card.Price = "1234.00"
	mock.cards[request.SKU] = card
	if read := advance(accepted.Progress); read.Status != "queued" || read.Progress.Stage != "verify" {
		t.Fatalf("wrong first price accepted: %+v", read)
	}
	card.Price = "1481.00"
	mock.cards[request.SKU] = card
	if read := advance(accepted.Progress); read.Status != "synced" {
		t.Fatalf("correct first price rejected: %+v", read)
	}
	request.PriceMinor = 250000
	found := advance(ce.Progress{})
	if found.Progress.Stage != "update" {
		t.Fatalf("existing card not found: %+v", found)
	}
	updated := advance(found.Progress)
	if read := advance(updated.Progress); read.Status != "synced" || mock.cards[request.SKU].Price != "1481.00" {
		t.Fatalf("existing external price changed or rejected: %+v, %s", read, mock.cards[request.SKU].Price)
	}
	// A replacement may not know the category until it has found the target.
	request.PriceMinor = 0
	request.Channel.Category.ID = ""
	found = advance(ce.Progress{})
	updated = advance(found.Progress)
	if read := advance(updated.Progress); read.Status != "synced" || mock.cards[request.SKU].Price != "1481.00" {
		t.Fatalf("unknown category blocked an existing card: %+v", read)
	}
	request.SKU = "MISSING"
	if out, err := client.Advance(ctx, "flowwow", request, ce.Progress{}); err == nil || out.Progress.Stage == "create" {
		t.Fatalf("missing category allowed creation: %+v %v", out, err)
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
	if e != nil || out.Progress.Stage != "verify" || creates != 1 {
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
	m.cards[r.SKU] = card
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
	advance()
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
		if !errors.As(err, &remote) || remote.Status != 429 || remote.RetryAfter() > 120*time.Second || remote.RetryAfter() <= 0 || (i == 0 && remote.RetryAfter() != 120*time.Second) {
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
			if out.Status != "failed" || out.Progress.Stage != "create" {
				t.Fatal(out)
			}
		} else if out.Status != "failed" || out.Progress.Stage != "" {
			t.Fatal(out)
		}
	}
}

func TestFlowwowLockedReportsTheRejectedOperation(t *testing.T) {
	c := NewFlowwowClient("private-token", "1")
	c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusLocked,
			Body:       io.NopCloser(strings.NewReader(`{"message":"Shop locked","fields":[{"path":"shop","messages":["private-token"]}]}`)),
			Header:     http.Header{},
		}, nil
	})
	_, err := c.Reference(t.Context(), "attributes", "14")
	if err == nil || !strings.Contains(err.Error(), "423 (categories/subCategoryProperties)") ||
		!strings.Contains(err.Error(), "Shop locked") || strings.Contains(err.Error(), "private-token") ||
		strings.Contains(err.Error(), "subCategoryId") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFoundFlowwowArticleKeepsItsOwnTextsAndUnknownProperties(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	p := ce.Progress{}
	advance := func() {
		t.Helper()
		out, err := c.Advance(t.Context(), "flowwow", r, p)
		if err != nil {
			t.Fatal(err)
		}
		p = out.Progress
	}
	for range 3 {
		advance()
	}
	remote, err := c.find(t.Context(), r.SKU, "")
	if err != nil || remote == nil {
		t.Fatal(err)
	}
	r.Action = "link"
	r.Channel.ExistingID = fmt.Sprint(remote.ProductID)
	r.Channel.Article = &r.SKU
	name, desc := "Название на площадке", "Описание для Flowwow"
	r.Channel.Name, r.Channel.Description = &name, &desc
	p = ce.Progress{}
	for range 3 {
		advance()
	}
	remote, err = c.find(t.Context(), r.SKU, "")
	if err != nil || remote.Name != name || remote.Description != desc {
		t.Fatalf("channel content missing: %+v %v", remote, err)
	}
	// Further saves inherit the remote text until that particular site field changes.
	r.Channel.Name, r.Channel.Description = nil, nil
	r.Description = "Новое описание на сайте"
	for _, changeDescription := range []bool{false, true} {
		r.ApplySiteDescription = changeDescription
		p = ce.Progress{}
		for range 3 {
			advance()
		}
		want := desc
		if changeDescription {
			want = r.Description
		}
		remote, err = c.find(t.Context(), r.SKU, "")
		if err != nil || remote == nil || remote.Name != name || remote.Description != want {
			t.Fatalf("changed description %t: %+v %v", changeDescription, remote, err)
		}
	}
	m := c.client.Transport.(*flowwowMockTransport)
	card := m.cards[r.SKU]
	card.Properties["retiredProperty"] = "retained"
	m.cards[r.SKU] = card
	p = ce.Progress{}
	advance()
	_, err = c.Advance(t.Context(), "flowwow", r, p)
	if err == nil || !strings.Contains(err.Error(), "retiredProperty") || m.cards[r.SKU].Properties["retiredProperty"] != "retained" {
		t.Fatalf("unrecognised property lost: %v", err)
	}
}

func TestFlowwowProductsLockKeepsReadStageAndBoundsAttempts(t *testing.T) {
	for _, tc := range []struct{ stage, action string }{{"", "create"}, {"", "link"}, {"", "resolve"}, {"", "update"}, {"update", "update"}, {"verify", "update"}, {"reconcile", "create"}, {ce.CurrentGalleryCheck, "update"}, {"flowwow-compare", "update"}} {
		stage := tc.stage
		t.Run(tc.action+"-stage-"+stage, func(t *testing.T) {
			c := NewFlowwowClient("private-token", "1")
			reads := 0
			c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/apiseller/products" {
					t.Fatalf("unexpected operation %s", r.URL.Path)
				}
				reads++
				hdr := http.Header{}
				hdr.Set("Retry-After", "180")
				return &http.Response{StatusCode: 423, Body: io.NopCloser(strings.NewReader("{}")), Header: hdr}, nil
			})
			r := flowwowFixtureRequest()
			r.Action = tc.action
			r.ExistingID = r.SKU
			p := ce.Progress{Stage: stage, IDs: ce.RemoteIDs{ProductID: "413", OfferID: r.SKU}, Ambiguous: stage == "verify"}
			for n := 1; n <= 3; n++ {
				result, err := c.Advance(t.Context(), "flowwow", r, p)
				if err != nil || result.Progress.Stage != stage || result.Progress.Ambiguous != p.Ambiguous || result.Progress.IDs.ProductID != "413" || result.Progress.LockedReads != n || result.RetryAfter < 180*time.Second || (result.Status == "queued") != (n < 3) || n == 3 && result.Status != "failed" {
					t.Fatalf("attempt %d: %+v, %v", n, result, err)
				}
				p = result.Progress
			}
			if reads != 3 {
				t.Fatalf("unexpected read count %d", reads)
			}
		})
	}
}

func TestFlowwowUpdateSwitchesRequiredAlternativeAndPreservesHiddenProperties(t *testing.T) {
	client := NewFlowwowClient("test-token", "1")
	client.client.Transport = flowwowRoundTrip(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/apiseller/categories/subCategoryProperties" {
			t.Fatalf("unexpected read %s", request.URL.Path)
		}
		schema := `{"data":[{"name":"Сорт","field":"variety","type":"text","required":true,"dependsOn":["otherName"]},{"name":"Другое название","field":"otherName","type":"text","required":false},{"name":"Изготовитель","field":"manufacturer","type":"text","required":false}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(schema))}, nil
	})
	req := flowwowFixtureRequest()
	req.Channel.Attributes = map[string]any{"variety": nil, "otherName": "Новый сорт", "manufacturer": "Старый снимок"}
	remote := &FlowwowProduct{Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Properties: map[string]any{"variety": "Прежний сорт", "manufacturer": "Свежий изготовитель"}}
	payload, err := client.productPayload(t.Context(), req, req.SKU, remote)
	if err != nil {
		t.Fatal(err)
	}
	if _, sent := payload["variety"]; sent || payload["otherName"] != "Новый сорт" || payload["manufacturer"] != "Свежий изготовитель" {
		t.Fatalf("invalid update: %v", payload)
	}
}

func TestFlowwowLockedCreateOnlyReadsOriginalOffer(t *testing.T) {
	for _, created := range []bool{false, true} {
		t.Run(fmt.Sprintf("created-%t", created), func(t *testing.T) {
			c := NewMockFlowwowClient()
			req := flowwowFixtureRequest()
			prepared, err := c.Advance(t.Context(), "flowwow", req, ce.Progress{})
			if err != nil {
				t.Fatal(err)
			}
			transport := c.client.Transport
			creates, reads := 0, 0
			c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/apiseller/products/create":
					creates++
					if created {
						resp, err := transport.RoundTrip(r)
						if err != nil {
							return nil, err
						}
						resp.Body.Close()
					}
					return &http.Response{StatusCode: http.StatusLocked, Header: http.Header{"Retry-After": []string{"180"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				case "/apiseller/products":
					reads++
				default:
					t.Fatalf("unexpected operation %s", r.URL.Path)
				}
				return transport.RoundTrip(r)
			})
			progress := prepared.Progress
			progress.CreateAttempted = true
			pending, err := c.Advance(t.Context(), "flowwow", req, progress)
			if err != nil || pending.Status != "queued" || pending.Progress.Stage != "reconcile" || !pending.Progress.CreateAttempted || !pending.Progress.Ambiguous || pending.Progress.IDs.OfferID != req.SKU || pending.RetryAfter != 180*time.Second || !strings.Contains(pending.Message, req.SKU) {
				t.Fatalf("locked create: %+v err=%v", pending, err)
			}
			original := req.SKU
			req.SKU = "DIFFERENT"
			check, err := c.Advance(t.Context(), "flowwow", req, pending.Progress)
			if err != nil || creates != 1 || reads != 1 {
				t.Fatalf("create=%d reads=%d err=%v", creates, reads, err)
			}
			if created {
				if check.Status != "queued" || check.Progress.Stage != "verify" || check.Progress.IDs.OfferID != original || check.Progress.IDs.ProductID == "" {
					t.Fatal(check)
				}
			} else if check.Status != "needs_attention" || check.Progress.Stage != "reconcile" || !strings.Contains(check.Message, original) {
				t.Fatal(check)
			}
		})
	}
}

func TestFlowwowUpdateLockOnlyChecksSubmittedCard(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	r.Action, r.ExistingID, r.ApplySiteName = "update", r.SKU, true
	mock := c.client.Transport.(*flowwowMockTransport)
	mock.cards[r.SKU] = FlowwowProduct{ProductID: 123, OfferID: r.SKU, Images: r.Images, Name: "old", Type: 1, SubCategoryID: 101, Price: "1234.56", Discount: "0", Stock: 5}
	writes := 0
	c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "products/update") {
			writes++
			return &http.Response{StatusCode: 423, Header: http.Header{"Retry-After": {"180"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}
		return mock.RoundTrip(req)
	})
	p := ce.Progress{Stage: "update", IDs: ce.RemoteIDs{ProductID: "123", OfferID: r.SKU}}
	out, err := c.Advance(t.Context(), "flowwow", r, p)
	if err != nil || out.Progress.Stage != "verify" || !out.Progress.Ambiguous || out.RetryAfter != 180*time.Second || out.Status != "queued" {
		t.Fatalf("lock %v %v", out.Message, err)
	}
	out, err = c.Advance(t.Context(), "flowwow", r, out.Progress)
	if err != nil || writes != 1 || out.Status == "synced" {
		t.Fatalf("unverified write: %v %v %d", out.Message, err, writes)
	}
}
