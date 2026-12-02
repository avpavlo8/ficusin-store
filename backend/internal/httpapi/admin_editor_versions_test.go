package httpapi

import (
	"encoding/json"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditorVersionCompatibility(t *testing.T) {
	repo := newCatalogToolRepositoryStub()
	repo.products = []admin.Product{{ID: 7, EditorRevision: 18}, {ID: 8, EditorRevision: 9}}
	router := NewRouter(discardLogger(), adminDependencies(repo, admin.RoleManager, ""))
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, adminRequest(http.MethodGet, path, ""))
		return w
	}
	one := get("/api/v1/admin/products/7")
	var single struct{ Product admin.Product }
	if one.Code != http.StatusOK || json.Unmarshal(one.Body.Bytes(), &single) != nil || single.Product.ID != 7 || single.Product.EditorRevision != 18 || one.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("single product: %d %s", one.Code, one.Body.String())
	}
	page := get("/api/v1/admin/products?id=8")
	var list struct{ Products []admin.Product }
	if page.Code != http.StatusOK || json.Unmarshal(page.Body.Bytes(), &list) != nil || len(list.Products) != 1 || list.Products[0].ID != 8 {
		t.Fatalf("product collection: %d %s", page.Code, page.Body.String())
	}
	if missing := get("/api/v1/admin/products/42"); missing.Code != http.StatusNotFound {
		t.Fatalf("missing product: %d", missing.Code)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, adminRequest(http.MethodPost, "/api/v1/admin/products/7/editor-commit", `{"baseSaveId":"","product":{"name":"Old tab"}}`))
	if w.Code != http.StatusPreconditionFailed || !strings.Contains(w.Body.String(), "обновите страницу") || len(repo.updates) != 0 {
		t.Fatalf("legacy commit: %d %s", w.Code, w.Body.String())
	}
}
