package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

type flowwowReadStub struct{ calls int }

func (s *flowwowReadStub) List(context.Context) (any, error) { s.calls++; return map[string]any{}, nil }
func (s *flowwowReadStub) Reference(context.Context, string, string) (json.RawMessage, error) {
	s.calls++
	return json.RawMessage(`{}`), nil
}
func (s *flowwowReadStub) RetailQuote(_ context.Context, category, retail int64, create bool) (int64, error) {
	s.calls++
	if create && category == 14 && retail == 200 {
		return 0, errors.New("missing required tariff")
	}
	if category == 14 && retail == 100001 {
		return 120100, nil
	}
	if create {
		return retail, nil
	}
	return 0, nil
}
func (s *flowwowReadStub) Remote(context.Context, int) (any, error) {
	s.calls++
	return map[string]any{}, nil
}
func TestFlowwowReadHandlersRejectAnonymousBeforeAccess(t *testing.T) {
	for _, kind := range []string{"list", "references", "products", "price-quote"} {
		s := &flowwowReadStub{}
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/admin/flowwow?page=0", nil)
		h := adminHandlers{auth: adminAuthStub{}}
		flowwowHandler(h, s, kind)(w, r)
		if w.Code != 401 || s.calls != 0 {
			t.Fatalf("%s: status %d, calls %d", kind, w.Code, s.calls)
		}
	}
}

func TestManagerFlowwowPriceQuote(t *testing.T) {
	for _, tc := range []struct {
		query  string
		status int
		amount int64
	}{
		{"category=14&retailMinor=100001", 200, 120100},
		{"category=119&retailMinor=100001", 200, 0},
		{"category=0&retailMinor=200", 400, 0},
		{"category=14&retailMinor=100001&operation=create", 200, 120100},
		{"category=119&retailMinor=100001&operation=create", 200, 100001},
		{"category=119&retailMinor=100001&operation=unknown", 400, 0},
		{"category=14&retailMinor=200&operation=create", 503, 0},
		{"category=14&retailMinor=100000000001", 400, 0},
	} {
		deps := adminDependencies(&adminRepositoryStub{}, "manager", "editor@example.com")
		stub := &flowwowReadStub{}
		deps.Flowwow = stub
		w := httptest.NewRecorder()
		NewRouter(discardLogger(), deps).ServeHTTP(w, adminRequest("GET", "/api/v1/admin/flowwow/price-quote?"+tc.query, ""))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body.String())
		}
		if tc.status == 200 {
			var out struct {
				PriceMinor *int64 `json:"priceMinor"`
			}
			if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.PriceMinor == nil || *out.PriceMinor != tc.amount || stub.calls != 1 {
				t.Fatalf("%s: %s (%d calls)", tc.query, w.Body.String(), stub.calls)
			}
		} else if tc.status == 503 && stub.calls != 1 {
			t.Fatal("missing tariff was not requested")
		} else if tc.status == 400 && stub.calls != 0 {
			t.Fatal("invalid price reached service")
		}
	}
}
