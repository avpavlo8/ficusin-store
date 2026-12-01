package integration

import (
	"encoding/json"
	"testing"
)

func TestSabyDescriptionReadbackRichText(t *testing.T) {
	expected, err := sabyEditorDescription("Листья зелёные.\nПолив умеренный.")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, actual string
		want         bool
	}{
		{"formatted", `[["p",{"version":"3"},["strong","Листья"]," зелёные."],["p",""],["div","Полив умеренный."]]`, true},
		{"space", `[["p","Листья зелёные."],["p","Полив умеренный."]]`, true},
		{"wrapped rich text", `["body",["p","Листья​ зелёные."],["blockquote",["p","Полив уме­ренный."]],["p","\ufeff"]]`, true},
		{"different", `[["p","Листья зелёные."],["p","Полив обильный."]]`, false},
		{"incomplete", `[["p","Листья зелёные."]]`, false},
		{"unknown", `[["image","Листья зелёные. Полив умеренный."]]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sabyEditorDescriptionMatches(json.RawMessage(tt.actual), expected); got != tt.want {
				t.Fatalf("description matches = %t, want %t", got, tt.want)
			}
		})
	}
}
