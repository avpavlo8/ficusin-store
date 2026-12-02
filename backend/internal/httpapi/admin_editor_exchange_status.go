package httpapi

import (
	"context"
	"net/http"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

func editorExchangeStatusHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := h.authorize(w, r, admin.PermissionProductsRead); !ok {
			return
		}
		repo, ok := h.repository.(interface {
			EditorExchangeStatuses(context.Context) ([]admin.EditorExchangeStatus, error)
		})
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Статусы обмена недоступны"})
			return
		}
		statuses, err := repo.EditorExchangeStatuses(r.Context())
		if err != nil {
			h.failed(w, "read editor exchange statuses", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"products": statuses})
	}
}
