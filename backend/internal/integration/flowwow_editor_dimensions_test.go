package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestFlowwowEditorDimensionsOnCreateAndUpdate(t *testing.T) {
	client := NewMockFlowwowClient()
	const schema = `{"data":[{"name":"Высота","field":"height","required":true,"type":"measure","measure":[{"id":3,"maxValue":100}]},{"name":"Ширина","field":"width","required":true,"type":"measure","measure":[{"id":6,"maxDecimalPlaces":1}]},{"name":"Монтаж","field":"assembly","type":"text","required":false}]}`
	client.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Query().Get("subCategoryId") != "101" {
			t.Fatalf("wrong reference lookup: %v", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(schema))}, nil
	})
	req := flowwowFixtureRequest()
	req.Channel.Attributes = nil
	req.SiteAttributes = map[string]any{"height_cm": 37.5, "pot_diameter_cm": 9, "package_width_cm": 50, "package_height_cm": 60}
	remote := &FlowwowProduct{SubCategoryID: 101, Type: 1, Properties: map[string]any{"height": map[string]any{"val": 15.0, "measure": int64(3)}, "width": map[string]any{"val": 1.0, "measure": int64(6)}, "assembly": "Сохранить"}}
	for _, card := range []*FlowwowProduct{nil, remote} {
		item, err := client.productPayload(context.Background(), req, "10", card)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(item["height"], map[string]any{"val": 37.5, "measure": int64(3)}) || !reflect.DeepEqual(item["width"], map[string]any{"val": 3.5, "measure": int64(6)}) {
			t.Fatal(item)
		}
		if card != nil && item["assembly"] != "Сохранить" {
			t.Fatal("remote property lost")
		}
	}
	delete(req.SiteAttributes, "pot_diameter_cm")
	if _, err := client.productPayload(context.Background(), req, "10", nil); err == nil || !strings.Contains(err.Error(), "Ширина") {
		t.Fatalf("missing required width: %v", err)
	}
	item, err := client.productPayload(context.Background(), req, "10", remote)
	if err != nil || !reflect.DeepEqual(item["width"], remote.Properties["width"]) {
		t.Fatalf("lost remote width: %v %v", item, err)
	}
	req.Channel.Attributes = map[string]any{"width": map[string]any{"val": 2.5, "measure": int64(6)}}
	req.SiteAttributes["pot_diameter_cm"] = 9
	item, err = client.productPayload(context.Background(), req, "10", remote)
	if err != nil || !reflect.DeepEqual(item["width"], req.Channel.Attributes["width"]) {
		t.Fatalf("lost manual override: %v %v", item, err)
	}
	req.Channel.Attributes["width"] = map[string]any{"val": 2.51, "measure": 6}
	if _, err := client.productPayload(context.Background(), req, "10", remote); err == nil {
		t.Fatal("ignored unit precision")
	}
}

func TestFlowwowScopeOfDimensionDefaults(t *testing.T) {
	var f FlowwowField
	if err := json.Unmarshal([]byte(`{"name":"Высота","field":"height","type":"decimal","minValue":3}`), &f); err != nil {
		t.Fatal(err)
	}
	if _, v := flowwowEditorDimension(f, map[string]any{"height_cm": "12.5"}); v != 12.5 {
		t.Fatalf("decimal auto: %v", v)
	}
	for _, disabled := range []FlowwowField{{Field: "postHeight", Type: "decimal"}, {Field: "height", Name: "Высота упаковки", Type: "decimal"}, {Field: "width", Type: "select"}} {
		if _, v := flowwowEditorDimension(disabled, map[string]any{"height_cm": 12, "pot_diameter_cm": 9}); v != nil {
			t.Fatal(disabled, v)
		}
	}
}
