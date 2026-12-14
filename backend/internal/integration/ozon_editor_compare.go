package integration

import (
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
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
	if strings.ReplaceAll(description, "\r\n", "\n") != strings.ReplaceAll(d, "\r\n", "\n") {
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
			if !ok || !sameOzonValues(a["values"], v) {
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
