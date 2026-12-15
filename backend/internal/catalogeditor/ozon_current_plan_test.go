package catalogeditor

import "testing"

func TestOzonPlanProofRequiresCurrentArticleAndText(t *testing.T) {
	name := "Бонсай Самшит Харланда"
	s := Progress{IDs: RemoteIDs{OfferID: "самшит 25", ProductID: "381"}}
	m := Marketplace{Ozon: Channel{Name: &name, Article: &s.IDs.OfferID, ExistingID: "id:381", Attributes: map[string]any{"9024": "самшит 25", "4191": "старое<br/>описание"}}}
	if p := ozonPlanComparison(m, "", s); p == nil || p.Name != name || p.Article != s.IDs.OfferID {
		t.Fatal(p)
	}
	m.Ozon.Attributes["9024"] = "другая привязка"
	if ozonPlanComparison(m, "", s) != nil {
		t.Fatal("mismatched article accepted")
	}
	s.TaskID = 123
	m.Ozon.Attributes["9024"] = s.IDs.OfferID
	if p := ozonPlanComparison(m, "с сайта", s); p == nil || p.Description != "с сайта" {
		t.Fatal("old attribute won", p)
	}
	override := "новое описание для Ozon"
	m.Ozon.Description = &override
	if p := ozonPlanComparison(m, "с сайта", s); p == nil || p.Description != override {
		t.Fatal("override lost", p)
	}
	m.Ozon.ExistingID = "id:282"
	if ozonPlanComparison(m, "с сайта", s) != nil {
		t.Fatal("wrong seller binding accepted")
	}
}
