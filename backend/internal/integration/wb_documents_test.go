package integration

import (
	"encoding/json"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestWBPublicationDocumentDeclaration(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name     string
		selected *bool
		prior    string
		want     string
		conflict bool
	}{
		{"untouched", nil, `{}`, "null", false},
		{"set", &yes, `{}`, `{"excludeDocuments":true}`, false},
		{"unset", &no, `{"documents":{"excludeDocuments":true}}`, `{"excludeDocuments":false}`, false},
		{"preserve flag", nil, `{"documents":{"excludeDocuments":true}}`, `{"excludeDocuments":true}`, false},
		{"protect legacy permit", &yes, `{"characteristics":[{"id":15003920,"value":["123"]}]}`, "", true},
		{"ignore blank legacy permit", &yes, `{"characteristics":[{"id":15003920,"value":[]}]}`, `{"excludeDocuments":true}`, false},
		{"protect permits", &yes, `{"documents":{"items":[{"id":"abc","type":1,"number":"123"}]}}`, "", true},
		{"keep permit", &no, `{"documents":{"overallVerdict":{},"items":[{"id":"abc","type":1,"number":"123","createdAt":"yesterday","verdict":{}}]}}`, `{"excludeDocuments":false,"items":[{"id":"abc","number":"123","type":1}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := cardFixture("wb")
			r.Channel.ExcludeDocuments = tc.selected
			body, err := BuildWBCard(r, false)
			if err != nil {
				t.Fatal(err)
			}
			variant := body[0]["variants"].([]any)[0].(map[string]any)
			document, present := variant["documents"].(map[string]any)
			if !present || document["excludeDocuments"] != (tc.selected == nil || *tc.selected) {
				t.Fatalf("create documents=%v selected=%v", variant["documents"], tc.selected)
			}
			r.Action = "updating"
			body, err = BuildWBCard(r, false)
			if err != nil {
				t.Fatal(err)
			}
			update, err := buildWBUpdate(json.RawMessage(tc.prior), body, false)
			if tc.conflict {
				if err == nil {
					t.Fatal("would erase existing permits")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(update[0]["documents"])
			if err != nil || string(encoded) != tc.want {
				t.Fatalf("update documents=%s err=%v", encoded, err)
			}
		})
	}
}

func TestWBEditorDocumentDeclarationRoundTrip(t *testing.T) {
	p := NewMockCatalog()
	r := cardFixture("wb")
	for _, selected := range []bool{true, false} {
		if !selected {
			r.Channel.ExcludeDocuments = &selected
		}
		var state ce.Progress
		for range 24 {
			result, err := p.Advance(t.Context(), "wb", r, state)
			if err != nil {
				t.Fatal(err)
			}
			state = result.Progress
			if result.Status == "created" || result.Status == "synced" {
				break
			}
			if result.Status != "queued" {
				t.Fatalf("unexpected result %+v", result)
			}
		}
		card, err := p.Executor.ReadEditorCardByArticle(t.Context(), "wb", r.SellerArticle("wb"))
		if err != nil || card == nil {
			t.Fatalf("lookup: %v", err)
		}
		flag := card.Card.Channel.ExcludeDocuments
		if flag == nil || *flag != selected {
			t.Fatalf("WB did not retain selection %v", selected)
		}
		r.Action, r.ExistingID = "update", state.IDs.ProductID
	}
}

func TestWBNewCardWithPermitKeepsDocumentDeclarationUnset(t *testing.T) {
	r := cardFixture("wb")
	r.Schema = append(r.Schema, ce.Attribute{CharcID: 15001135, Name: "Номер декларации соответствия"})
	r.Channel.Attributes["15001135"] = "ЕАЭС N RU Д-RU.АА00.В.00001/26"
	body, err := BuildWBCard(r, false)
	if err != nil {
		t.Fatal(err)
	}
	variant := body[0]["variants"].([]any)[0].(map[string]any)
	if _, exists := variant["documents"]; exists {
		t.Fatal("default would clear submitted permit")
	}
}

func TestWBReadbackChecksOnlySubmittedDefaultDeclaration(t *testing.T) {
	p := NewMockCatalog()
	r := cardFixture("wb")
	var state ce.Progress
	for range 10 {
		result, err := p.Advance(t.Context(), "wb", r, state)
		if err != nil {
			t.Fatal(err)
		}
		state = result.Progress
		if state.Stage == "reconcile" {
			break
		}
	}
	if state.WBSubmittedDocumentFlag == nil || !*state.WBSubmittedDocumentFlag {
		t.Fatal("missing submitted default in receipt")
	}
	mock := p.Executor.client.Transport.(*catalogMockTransport)
	delete(mock.cards["wb:"+r.SellerArticle("wb")].Document, "documents")
	result, err := p.Advance(t.Context(), "wb", r, state)
	if err != nil || result.Status != "queued" || result.Progress.Stage != "reconcile" || result.Progress.Checks <= state.Checks {
		t.Fatalf("unconfirmed flag advanced: %+v, %v", result, err)
	}
	state.WBSubmittedDocumentFlag = nil // Pre-feature receipt.
	result, err = p.Advance(t.Context(), "wb", r, state)
	if err != nil || result.Progress.Stage == "reconcile" {
		t.Fatalf("legacy receipt blocked: %+v, %v", result, err)
	}
}
