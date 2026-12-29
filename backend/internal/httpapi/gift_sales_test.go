package httpapi

import (
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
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

func TestGiftIssueEvidence(t *testing.T) {
	body := order.GiftRequest{Saby: "001", Receipt: "1234567890123456/23", Amount: 4000}
	original := integration.GiftSale{Number: body.Saby, Receipt: body.Receipt, Amount: body.Amount}
	if !matchesGiftIssue(body, []integration.GiftSale{original}) {
		t.Fatal("valid sale")
	}
	for _, change := range []func(*integration.GiftSale){
		func(s *integration.GiftSale) { s.Number = "0001" },
		func(s *integration.GiftSale) { s.Amount++ },
		func(s *integration.GiftSale) { s.Receipt += "1" },
		func(s *integration.GiftSale) { s.PaymentOrder = "12" },
	} {
		sale := original
		change(&sale)
		if matchesGiftIssue(body, []integration.GiftSale{sale}) {
			t.Fatal("mismatch accepted", sale)
		}
	}
}
