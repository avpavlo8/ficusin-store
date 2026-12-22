package integration

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"slices"
	"testing"
)

func TestFlowwowMirrorEdit(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	r.Action = "update"
	card := &FlowwowProduct{Type: 1, SubCategoryID: 101, Price: "100", Discount: "0", Stock: 5, Properties: map[string]any{"complianceDocumentType": 4, "complianceDocuments": []any{map[string]any{"type": 4, "link": "https://example.org/cert"}}}}
	item, err := c.productPayload(t.Context(), r, r.SKU, card)
	if err != nil {
		t.Fatal(err)
	}
	docs, _ := json.Marshal(item["complianceDocuments"])
	if item["complianceDocumentType"] != nil || string(docs) != `[{"link":"https://example.org/cert","type":4}]` {
		t.Fatal(item)
	}
	card.Properties["complianceDocumentType"] = 3
	if _, err = c.productPayload(t.Context(), r, r.SKU, card); err == nil {
		t.Fatal("conflicting type lost")
	}
	var fields []FlowwowField
	if err = json.Unmarshal([]byte(`[{"field":"complianceDocuments","type":"compliance_documents","dependsOn":["complianceDocumentType"],"values":[{"id":4}]},{"field":"complianceDocumentType","type":"decimal"}]`), &fields); err != nil {
		t.Fatal(err)
	}
	r.Channel.Attributes = card.Properties
	if ValidateFlowwowEditorCreation(fields, r) == nil {
		t.Fatal("conflict accepted")
	}
	r.Channel.Attributes["complianceDocumentType"] = 4
	if err = ValidateFlowwowEditorCreation(fields, r); err != nil {
		t.Fatal(err)
	}
}
func TestFlowwowUniqueGalleryAssignment(t *testing.T) {
	live := []string{"a", "b"}
	if got, err := uniqueFlowwowOrder([][]int{{0, 1}, {0}}, live); err != nil || !slices.Equal(got, []string{"b", "a"}) {
		t.Fatal(got, err)
	}
	for _, matches := range [][][]int{{{0, 1}, {0, 1}}, {{1}, {1}}} {
		if _, err := uniqueFlowwowOrder(matches, live); err == nil {
			t.Fatal(matches)
		}
	}
	a := "https://content.flowwow-images.com/data/flowers/524x524/01/a.jpg"
	b := "https://content.flowwow-images.com/data/flowers/524x524/02/b.jpg"
	got, err := newCatalogPhotoMatcher(nil).flowwowPhotoPermutation(t.Context(), []string{b, a}, []string{a, b})
	if err != nil || !slices.Equal(got, []string{b, a}) {
		t.Fatal(got, err)
	}
	n := 2
	r := ce.Request{Action: "update", ExistingID: "x", Images: live}
	baseline := ce.CarrySitePhotos("flowwow", "synced", r, r, ce.Progress{IDs: ce.RemoteIDs{ProductID: "1", OfferID: "x"}, PhotoWrite: live, PhotoCount: &n, FlowwowConfirmedOrder: got})
	if !slices.Equal(baseline.FlowwowSellerOrder, got) {
		t.Fatal(baseline)
	}
}
func TestFlowwowEditorReadsOneDocument(t *testing.T) {
	c := NewMockFlowwowClient()
	docs := []any{map[string]any{"type": 4, "link": nil}}
	props := map[string]any{"complianceDocuments": docs, "complianceDocumentType": 4}
	c.client.Transport.(*flowwowMockTransport).cards["sku"] = FlowwowProduct{OfferID: "sku", ProductID: 44, Type: 1, SubCategoryID: 101, Properties: props}
	view, err := c.ReadEditorCardByArticle(t.Context(), "flowwow", "sku")
	if err != nil || view == nil || view.Card.Channel.Attributes["complianceDocumentType"] != nil || view.Card.Channel.Attributes["complianceDocuments"] == nil {
		t.Fatal(view, err)
	}
	r := ce.Request{Channel: ce.Channel{Attributes: map[string]any{"complianceDocumentType": nil}}}
	if !flowwowFieldsAlreadyMatch(map[string]any{"complianceDocuments": docs}, r, &FlowwowProduct{Properties: props}) {
		t.Fatal("readback rejected duplicate type")
	}
}
func TestFlowwowExemptionReadback(t *testing.T) {
	r := ce.Request{Channel: ce.Channel{Attributes: map[string]any{"complianceDocuments": nil, "complianceDocumentType": 4}}}
	doc := map[string]any{"type": 4, "link": nil}
	card := &FlowwowProduct{Properties: map[string]any{"complianceDocuments": []any{doc}}}
	legacy := map[string]any{"complianceDocumentType": 4}
	if !flowwowFieldsAlreadyMatch(legacy, r, card) {
		t.Fatal("seller expanded exemption")
	}
	if !flowwowFieldsAlreadyMatch(card.Properties, ce.Request{}, &FlowwowProduct{Properties: legacy}) {
		t.Fatal("seller legacy exemption")
	}
	for _, invalid := range []map[string]any{{"type": 4, "link": "https://example.org/cert"}, {"type": 3}, {"type": 4, "number": "123"}} {
		card.Properties["complianceDocuments"] = []any{invalid}
		if flowwowFieldsAlreadyMatch(legacy, r, card) {
			t.Fatal(invalid)
		}
	}
}
