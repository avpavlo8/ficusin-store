package integration

import (
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"testing"
)

func TestOzonReadLatestPlanWithoutImport(t *testing.T) {
	for _, task := range []int64{0, 123} {
		p, m, id := ozonSellerFixture(t)
		card := m.cards["ozon:"+id]
		if task == 0 {
			for len(card.Images) < 17 {
				card.Images = append(card.Images, fmt.Sprintf("https://images.example.test/%d.jpg", len(card.Images)))
			}
			card.Document["attributes"] = append(card.Document["attributes"].([]any), map[string]any{"id": 9024, "values": []any{map[string]any{"value": id}}})
			m.cards["ozon:"+id] = card
		}
		r := ce.Request{Action: "update", ExistingID: id, ProductID: 2, VariantID: 3}
		h, ids, err := p.hydrateCatalogUpdate(t.Context(), "ozon", r)
		if err != nil {
			t.Fatal(err)
		}
		name, description := h.CatalogContent()
		plan := &ce.OzonComparison{Name: name, Article: id, Description: description}
		old := "старый текст"
		if task == 0 {
			h.Channel.Name = &old
			h.Channel.Attributes["9024"] = old
		} else {
			h.Channel.Description = &old
			h.Channel.Attributes["4191"] = old
			h.Images = ids.Gallery.Photos
		}
		s := ce.Progress{Stage: ce.OzonPlanRead, TaskID: task, UpdateRequest: &h, IDs: ids, CurrentOzonPlan: plan}
		p.Executor.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/v3/product/import" || req.URL.Path == "/v1/product/import/info" {
				t.Fatal("replayed obsolete task")
			}
			return m.RoundTrip(req)
		})
		check := func(expected string) {
			t.Helper()
			res, err := p.Advance(t.Context(), "ozon", r, s)
			if err != nil || res.Status != expected || res.Progress.UpdateRequest != &h {
				t.Fatalf("expected %s, got %+v %v", expected, res, err)
			}
		}
		check("synced")
		h.Packaging.Width++
		check("needs_attention")
		h.Packaging.Width--
		s.IDs.SKU = "unrelated"
		check("needs_attention")
		s.IDs = ids
		s.CurrentOzonPlan = nil
		check("needs_attention")
		s.CurrentOzonPlan = plan
		plan.Name, plan.Description = "other", "other"
		check("needs_attention")
	}
}

func TestOzonStaleAnnotationDoesNotReplaceSiteText(t *testing.T) {
	r := cardFixture("ozon")
	r.Channel.Attributes["4191"] = "старый<br/>текст"
	r.Marketplace.Description = "Первая строка\nВторая строка"
	for i := range r.Schema {
		if r.Schema[i].ID == 4191 {
			r.Schema[i].Name = "Аннотация товара"
		}
	}
	attrs, err := ozonSubmissionAttributes(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range attrs {
		if a["id"] == int64(4191) {
			if a["values"].([]map[string]any)[0]["value"] != "Первая строка Вторая строка" {
				t.Fatal(a)
			}
			return
		}
	}
	t.Fatal("missing annotation")
}
