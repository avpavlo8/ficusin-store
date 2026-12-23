package integration

import (
	"encoding/json"
	"errors"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLookupEditorSabyCode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		count   int
		native  string
		wantErr bool
	}{
		{"exact", 1, "X123", false}, {"missing", 0, "", false}, {"duplicate", 2, "X123", true}, {"renumbered", 1, "X456", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const uuid = "00000000-0000-4000-8000-000000000001"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && r.URL.Path == "/retail/v2/nomenclature/list" {
					if r.URL.Query().Get("searchString") != "X123" || r.URL.Query().Get("pointId") != "10" {
						t.Error("wrong query")
					}
					rows := []any{map[string]any{"isParent": true, "nomNumber": "X123"}, map[string]any{"id": 42, "nomNumber": "X1234", "name": "Молочай"}}
					for i := 0; i < tc.count; i++ {
						rows = append(rows, map[string]any{"id": 15 + i, "nomNumber": "X123", "name": "Молочай", "externalId": uuid})
					}
					json.NewEncoder(w).Encode(map[string]any{"nomenclatures": rows, "outcome": false})
					return
				}
				var rpc struct {
					Method string
					Params map[string]any
				}
				if json.NewDecoder(r.Body).Decode(&rpc) != nil || rpc.Method != "Номенклатура.Прочитать" || rpc.Params["ИдО"] != float64(15) || tc.count != 1 {
					t.Error("unexpected native call")
				}
				json.NewEncoder(w).Encode(map[string]any{"result": sabyRecord(map[string]any{"@Номенклатура": 15, "НомНомер": tc.native, "Идентификатор": uuid})})
			}))
			defer srv.Close()
			client := NewSabyClient("test", "test", "test", 10, 11)
			client.apiBase, client.serviceURL, client.token, client.tokenUntil = srv.URL, srv.URL, "test", time.Now().Add(time.Hour)
			source := SabyEditorMetadataSource{Client: client}
			m, name, err := source.LookupEditorSabyCode(t.Context(), "X123")
			if (err != nil) != tc.wantErr || tc.count == 2 && !errors.Is(err, ce.ErrAmbiguousSabyCode) || !tc.wantErr && tc.count == 1 && (m.ID != "15" || m.UUID != uuid || name != "Молочай") || tc.count == 0 && m.ID != "" {
				t.Fatalf("%+v %q %v", m, name, err)
			}
		})
	}
}
