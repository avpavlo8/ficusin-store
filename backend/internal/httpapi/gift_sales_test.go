package httpapi

import (
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"net/http/httptest"
	"testing"
)

func TestGiftSalesRole(t *testing.T) {
	for role, want := range map[string]int{admin.RoleManager: 403, admin.RoleOwner: 503, admin.RoleAdministrator: 503, "": 403} {
		request := adminRequest("GET", "/api/v1/admin/gifts/sales", "")
		response := httptest.NewRecorder()
		NewRouter(discardLogger(), adminDependencies(&adminRepositoryStub{}, role, "qa@example.invalid")).ServeHTTP(response, request)
		if response.Code != want || response.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(role, response.Code, response.Header())
		}
	}
}

func TestGiftWidgetAccess(t *testing.T) {
	for role, want := range map[string]int{admin.RoleAdministrator: 403, admin.RoleManager: 403, admin.RoleOwner: 400, "": 403} {
		request := adminRequest("PUT", "/api/v1/admin/gifts/widget", "{}")
		response := httptest.NewRecorder()
		NewRouter(discardLogger(), adminDependencies(&adminRepositoryStub{}, role, "qa@example.invalid")).ServeHTTP(response, request)
		if response.Code != want {
			t.Fatal(role, response.Code, response.Body.String())
		}
	}
}
