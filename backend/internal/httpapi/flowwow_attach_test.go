package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/flowwow"
)

type flowwowAttachStub struct {
	flowwowReadStub
	actorID int64
	input   flowwow.AttachInput
	err     error
}

func (s *flowwowAttachStub) Attach(_ context.Context, actorID int64, _ string, input flowwow.AttachInput) (flowwow.AttachResult, error) {
	s.actorID, s.input = actorID, input
	return flowwow.AttachResult{VariantID: input.VariantID, RemoteID: input.RemoteID, OfferID: "seller-1", ExecutionMode: "mock"}, s.err
}

func TestFlowwowAttachRequiresOwnerAndExactIDs(t *testing.T) {
	for _, tc := range []struct {
		name, role, body string
		err              error
		wantStatus       int
		wantCalled       bool
	}{
		{"manager", admin.RoleManager, `{"variantId":9,"remoteId":16}`, nil, http.StatusForbidden, false},
		{"invalid ID", admin.RoleOwner, `{"variantId":0,"remoteId":16}`, nil, http.StatusBadRequest, false},
		{"empty expected SKU", admin.RoleOwner, `{"variantId":9,"remoteId":16,"expectedSku":""}`, nil, http.StatusBadRequest, false},
		{"unexpected field", admin.RoleOwner, `{"variantId":9,"remoteId":16,"price":100}`, nil, http.StatusBadRequest, false},
		{"conflict", admin.RoleOwner, `{"variantId":9,"remoteId":16}`, flowwow.ErrAttachConflict, http.StatusConflict, true},
		{"owner", admin.RoleOwner, `{"variantId":9,"remoteId":16,"expectedSku":"site-9"}`, nil, http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &flowwowAttachStub{err: tc.err}
			deps := adminDependencies(&adminRepositoryStub{}, tc.role, "actor@example.test")
			deps.Flowwow = stub
			w := httptest.NewRecorder()
			NewRouter(discardLogger(), deps).ServeHTTP(w, adminRequest(http.MethodPost, "/api/v1/admin/flowwow/links", tc.body))
			if w.Code != tc.wantStatus || (stub.actorID == 1) != tc.wantCalled {
				t.Fatalf("response %d, actor %d, body %s", w.Code, stub.actorID, w.Body.String())
			}
			if tc.wantCalled && (stub.input.VariantID != 9 || stub.input.RemoteID != 16) {
				t.Fatalf("incorrect pair: %+v", stub.input)
			}
			if tc.name == "owner" && (stub.input.ExpectedSKU == nil || *stub.input.ExpectedSKU != "site-9") {
				t.Fatalf("expected SKU was not forwarded: %+v", stub.input)
			}
		})
	}
}
