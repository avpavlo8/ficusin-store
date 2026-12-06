package integration

import (
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestFlowwowEditorRequiredValues(t *testing.T) {
	fields, err := ParseFlowwowFields([]byte(`{"data":[
		{"name":"Размер","field":"height","type":"measure","required":true,"measure":[{"id":3}]},
		{"name":"Комментарий","field":"note","type":"text","required":true,"dependsOn":["flag"]},
		{"name":"Флаг","field":"flag","type":"bool"},
		{"name":"Срок","field":"productionTime","required":true,"type":"decimal","dependsOn":["stock"]},
		{"name":"Остаток","field":"stock","type":"decimal","required":true},
		{"name":"Описание","field":"description","type":"text","required":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := ce.Request{Name: "Фикус", Description: "Молодое растение", Images: []string{"https://example.com/image.jpg"}, SiteAttributes: map[string]any{"height_cm": 15.0}, Channel: ce.Channel{Attributes: map[string]any{"flag": false}}}
	if err := ValidateFlowwowEditorCreation(fields, r); err != nil {
		t.Fatalf("site height, false alternative and managed stock: %v", err)
	}
	delete(r.SiteAttributes, "height_cm")
	if err := ValidateFlowwowEditorCreation(fields, r); err == nil || !strings.Contains(err.Error(), "Размер") {
		t.Fatalf("missing height: %v", err)
	}
	if err := ValidateFlowwowRequiredEdits(fields, r.Channel, nil); err != nil {
		t.Fatalf("omitted remote height: %v", err)
	}
	blank := " \t"
	r.Channel.Description = &blank
	if err := ValidateFlowwowRequiredEdits(fields, r.Channel, nil); err == nil || !strings.Contains(err.Error(), "Описание") {
		t.Fatalf("explicit blank: %v", err)
	}
}

func TestFlowwowCreationChecksSeasonalPostalPackaging(t *testing.T) {
	fields, err := ParseFlowwowFields([]byte(`{"data":[
		{"name":"Почтовая доставка","field":"isPostDelivery","type":"bool"},
		{"name":"Длина","field":"postLength","type":"measure","required":true,"measure":[{"id":3}]},
		{"name":"Высота","field":"postHeight","type":"measure","required":true,"measure":[{"id":3}]},
		{"name":"Ширина","field":"postWidth","type":"measure","required":true,"measure":[{"id":3}]},
		{"name":"Вес","field":"postWeight","type":"measure","required":true,"measure":[{"id":2}]},
		{"name":"Примерный вес","field":"approximateWeight","type":"select","dependsOn":["postWeight"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := ce.Request{Name: "Фикус", Images: []string{"https://example.com/image.jpg"}, Packaging: ce.Packaging{Length: 40, Width: 15, Height: 25, Weight: 300}, Channel: ce.Channel{Attributes: map[string]any{"isPostDelivery": true, "approximateWeight": 2}}}
	if err := ValidateFlowwowEditorCreation(fields, r); err != nil {
		t.Fatalf("complete seasonal packaging: %v", err)
	}
	r.Channel.Attributes["isPostDelivery"] = false
	if err := ValidateFlowwowEditorCreation(fields, r); err == nil || !strings.Contains(err.Error(), "Длина") {
		t.Fatalf("postal disabled: %v", err)
	}
	r.Channel.Attributes["isPostDelivery"] = true
	r.Packaging.Weight = 0
	if err := ValidateFlowwowEditorCreation(fields, r); err == nil || !strings.Contains(err.Error(), "Длина") {
		t.Fatalf("incomplete seasonal packaging: %v", err)
	}
}
