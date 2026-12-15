package integration

import "testing"

func TestOzonParagraphSubmissionDoesNotJoinWords(t *testing.T) {
	r := cardFixture("ozon")
	const src = "Полив  умеренный. \r\n\r\n  Держать в тепле.\nСвет рассеянный."
	const want = "Полив  умеренный. Держать в тепле. Свет рассеянный."
	r.Marketplace.Description = src
	raw, err := BuildOzonCard(r, false)
	if err != nil {
		t.Fatal(err)
	}
	attrs := raw["items"].([]any)[0].(map[string]any)["attributes"].([]map[string]any)
	live := r
	live.Marketplace.Description = want
	current, err := catalogAttributes("ozon", live)
	if err != nil {
		t.Fatal(err)
	}
	if diff := ozonFieldDifference(r, live, attrs, current); diff != "" {
		t.Fatal(diff)
	}
	found := false
	for _, a := range attrs {
		if a["id"] == int64(4191) {
			found = true
			if a["values"].([]map[string]any)[0]["value"] != want {
				t.Fatal(a)
			}
		}
	}
	if !found || r.Marketplace.Description != src || sameOzonDescription(src, "Полив  умеренный.Держать в тепле. Свет рассеянный.") {
		t.Fatal("word boundary or source lost")
	}
}
