package integration

import (
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"maps"
	"math"
	"reflect"
	"strings"
)

// Compare the units sent by BuildOzonCard. The seller API reports integer
// millimetres and grams. A schema refresh may reorder independent fields.
func ozonFieldDifference(want, live ce.Request, attrs, current []map[string]any) string {
	name, description := catalogContent(want)
	n, d := catalogContent(live)
	var diff []string
	if name != n {
		diff = append(diff, "название")
	}
	if !sameOzonDescription(description, d) {
		diff = append(diff, "описание")
	}
	if live.Channel.Category.ID != want.Channel.Category.ID || live.Channel.Category.TypeID != want.Channel.Category.TypeID {
		diff = append(diff, "категория или тип")
	}
	a, b := want.Packaging, live.Packaging
	sameMM := func(x, y float64) bool { return math.Abs(math.Ceil(x*10)-y*10) < 1e-7 }
	if !sameMM(a.Length, b.Length) || !sameMM(a.Width, b.Width) || !sameMM(a.Height, b.Height) || math.Ceil(a.Weight) != b.Weight {
		diff = append(diff, "габариты или вес упаковки")
	}
	if !reflect.DeepEqual(attrs, current) {
		byKey := map[[2]int64]any{}
		key := func(a map[string]any) [2]int64 { return [2]int64{a["complex_id"].(int64), a["id"].(int64)} }
		for _, a := range current {
			k := key(a)
			if _, ok := byKey[k]; ok {
				return "повтор характеристики " + fmt.Sprint(k[1])
			}
			byKey[k] = a["values"]
		}
		for _, a := range attrs {
			k := key(a)
			v, ok := byKey[k]
			if !ok || !sameOzonValues(a["values"], v) && !(k[1] == 4191 && sameOzonAnnotation(a["values"], v)) {
				diff = append(diff, fmt.Sprintf("характеристика №%d", k[1]))
				break
			}
			delete(byKey, k)
		}
		if len(diff) == 0 && len(byKey) > 0 {
			diff = append(diff, "дополнительные характеристики")
		}
	}
	return strings.Join(diff, ", ")
}

// Values inside a field retain their order. A positive dictionary ID is
// the stored selection, even if the display label was localised.
func sameOzonValues(a, b any) bool {
	x, ok := a.([]map[string]any)
	y, ok2 := b.([]map[string]any)
	if !ok || !ok2 || len(x) != len(y) {
		return false
	}
	for i, item := range x {
		id, _ := item["dictionary_value_id"].(int64)
		if id > 0 && y[i]["dictionary_value_id"] == id {
			continue
		}
		if !reflect.DeepEqual(item, y[i]) {
			return false
		}
	}
	return true
}

// Ozon returns the description twice, including the annotation attribute.
// Use the same line-ending policy, preserving all other value metadata.
func sameOzonAnnotation(a, b any) bool {
	x, ok := a.([]map[string]any)
	y, ok2 := b.([]map[string]any)
	if !ok || !ok2 || len(x) != 1 || len(y) != 1 {
		return false
	}
	left, ok := x[0]["value"].(string)
	right, ok2 := y[0]["value"].(string)
	if !ok || !ok2 || !sameOzonDescription(left, right) {
		return false
	}
	copy := maps.Clone(x[0])
	copy["value"] = right
	return reflect.DeepEqual(copy, y[0])
}

// Ozon strips line breaks from the annotation without inserting spaces.
// Only replace paragraph boundaries. Never join words or alter inline spaces.
func ozonDescriptionText(s string) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029' })
	kept := lines[:0]
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, " ")
}

func sameOzonDescription(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}
