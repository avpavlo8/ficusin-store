package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/jackc/pgx/v5"
)

type editorSyncJobRepository interface {
	QueueEditorSync(context.Context, admin.Actor, int64, admin.EditorSyncJobInput) error
	EditorSyncSummaries(context.Context) ([]admin.EditorSyncSummary, error)
}

func editorSyncJobHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		permission := admin.PermissionProductsRead
		if r.Method == http.MethodPost {
			permission = admin.PermissionProductsEdit
		}
		_, actor, ok := h.authorize(w, r, permission)
		if !ok {
			return
		}
		repo, ok := h.repository.(editorSyncJobRepository)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Обновление площадок недоступно"})
			return
		}
		if r.Method == http.MethodGet {
			items, err := repo.EditorSyncSummaries(r.Context())
			if err != nil {
				h.failed(w, "read catalog sync status", err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"products": items})
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var input admin.EditorSyncJobInput
		if decodeJSON(r, &input) != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Проверьте параметры обновления площадок"})
			return
		}
		switch err := repo.QueueEditorSync(r.Context(), actor, id, input); {
		case err == nil:
			writeJSON(w, http.StatusAccepted, map[string]string{"saveId": input.SaveID})
		case errors.Is(err, admin.ErrEditorSaveIDReused):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "Параметры сохранения изменились. Повторите сохранение"})
		case errors.Is(err, pgx.ErrNoRows):
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "Карточка недоступна для обмена"})
		default:
			h.failed(w, "queue catalog sync", err)
		}
	}
}
