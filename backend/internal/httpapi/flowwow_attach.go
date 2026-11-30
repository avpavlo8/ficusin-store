package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/flowwow"
)

func flowwowAttachHandler(h adminHandlers, s flowwowService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionIntegrationsEdit)
		if !ok {
			return
		}
		if !admin.Can(actor.Role, admin.PermissionProductsManage) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "Недостаточно прав для привязки Flowwow"})
			return
		}
		var input flowwow.AttachInput
		if decodeJSONWithLimit(r, &input, 1024) != nil || input.VariantID <= 0 || input.RemoteID <= 0 || input.ExpectedSKU != nil && *input.ExpectedSKU == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Укажите вариант сайта и ID карточки Flowwow"})
			return
		}
		writer, ok := s.(interface {
			Attach(context.Context, int64, string, flowwow.AttachInput) (flowwow.AttachResult, error)
		})
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: flowwow.ErrAttachUnavailable.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
		defer cancel()
		out, err := writer.Attach(ctx, actor.CustomerID, actor.Role, input)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, out)
		case errors.Is(err, flowwow.ErrAttachInvalid):
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		case errors.Is(err, flowwow.ErrAttachConflict):
			writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
		case errors.Is(err, flowwow.ErrAttachUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: err.Error()})
		default:
			h.failed(w, "attach Flowwow card", err)
		}
	}
}
