package httpapi

import (
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"net/http/httptest"
	"testing"
)

func TestSocialRequiresOwner(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		NewRouter(discardLogger(), adminDependencies(&adminRepositoryStub{}, admin.RoleAdministrator, "")).ServeHTTP(w, adminRequest(method, "/api/v1/admin/social", ""))
		if w.Code != 403 {
			t.Fatalf("%s: %d", method, w.Code)
		}
	}
}
