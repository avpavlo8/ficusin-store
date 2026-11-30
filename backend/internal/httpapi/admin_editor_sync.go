package httpapi

import (
	"context"
	"net/http"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

func editorSyncExistingHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var in struct {
			FlowwowVariantIDs []int64 `json:"flowwowVariantIds"`
		}
		if decodeJSONWithLimit(r, &in, 4096) != nil || len(in.FlowwowVariantIDs) > 100 {
			writeJSON(w, 400, errorResponse{Error: "Настройки площадок в этом запросе не принимаются"})
			return
		}
		repo, ok := h.repository.(interface {
			SyncExistingEditorPlan(context.Context, admin.Actor, int64, ...int64) (admin.EditorSyncResult, error)
		})
		if !ok {
			writeJSON(w, 503, errorResponse{Error: "Обновление площадок недоступно"})
			return
		}
		result, err := repo.SyncExistingEditorPlan(r.Context(), actor, id, in.FlowwowVariantIDs...)
		if err != nil {
			h.failed(w, "editor sync existing", err)
			return
		}
		writeJSON(w, 200, result)
	}
}
