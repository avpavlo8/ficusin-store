package httpapi

import (
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/social"
	"net/http"
)

type socialHandlers struct {
	adminHandlers
	store social.Store
}

func (h socialHandlers) plan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	_, actor, ok := h.authorize(w, r, admin.PermissionDashboard)
	if !ok {
		return
	}
	if actor.Role != admin.RoleOwner {
		writeJSON(w, 403, errorResponse{Error: "Только для владельца"})
		return
	}
	if r.Method == http.MethodPost {
		var input social.Input
		if decodeJSON(r, &input) != nil {
			writeJSON(w, 400, errorResponse{Error: "Проверьте данные задания"})
			return
		}
		err := h.store.Write(r.Context(), actor.CustomerID, input)
		switch {
		case errors.Is(err, social.ErrInput):
			writeJSON(w, 400, errorResponse{Error: err.Error()})
		case errors.Is(err, social.ErrConflict):
			writeJSON(w, 409, errorResponse{Error: err.Error()})
		case err != nil:
			h.failed(w, "social write", err)
		default:
			writeJSON(w, 200, struct{}{})
		}
		return
	}
	data, err := h.store.Read(r.Context())
	if err != nil {
		h.failed(w, "social plan", err)
		return
	}
	writeJSON(w, 200, data)
}
