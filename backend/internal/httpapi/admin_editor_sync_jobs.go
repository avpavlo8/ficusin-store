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
		case errors.Is(err, admin.ErrEditorSiteSaveChanged):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "Версия карточки изменилась или время сохранения истекло"})
		case errors.Is(err, admin.ErrEditorSaveIDReused):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "Параметры сохранения изменились. Повторите сохранение"})
		case errors.Is(err, pgx.ErrNoRows):
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "Карточка недоступна для обмена"})
		default:
			h.failed(w, "queue catalog sync", err)
		}
	}
}

func editorSiteSaveHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var input admin.EditorSiteSaveInput
		if decodeJSONWithLimit(r, &input, 4096) != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Проверьте параметры сохранения карточки"})
			return
		}
		repo, ok := h.repository.(interface {
			EditorSiteSave(context.Context, admin.Actor, int64, admin.EditorSiteSaveInput) error
		})
		if !ok {
			h.failed(w, "editor site save unavailable", errors.New("editor site save repository unavailable"))
			return
		}
		switch err := repo.EditorSiteSave(r.Context(), actor, id, input); {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, admin.ErrEditorSiteSaveChanged):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "Карточку уже сохранили. Откройте актуальную версию."})
		case errors.Is(err, admin.ErrEditorSiteSaveBusy):
			writeJSON(w, http.StatusConflict, errorResponse{Error: "Карточку уже сохраняет другой редактор. Повторите после завершения."})
		default:
			h.failed(w, "editor site save", err)
		}
	}
}

func editorCommitHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var in admin.EditorCommit
		if decodeJSONWithLimit(r, &in, 4<<20) != nil {
			writeJSON(w, 400, errorResponse{Error: "Некорректные данные карточки"})
			return
		}
		if !validProductValues(w, in.Product) {
			return
		}
		repo, ok := h.repository.(interface {
			CommitEditor(context.Context, admin.Actor, int64, admin.EditorCommit) (admin.EditorCommitResult, error)
		})
		if !ok {
			h.failed(w, "editor commit", errors.New("repository unavailable"))
			return
		}
		result, err := repo.CommitEditor(r.Context(), actor, id, in)
		switch {
		case err == nil:
			writeJSON(w, 200, result)
		case errors.Is(err, admin.ErrEditorSiteSaveChanged), errors.Is(err, admin.ErrMediaOrderChanged):
			writeJSON(w, 409, errorResponse{Error: "Карточка изменилась. Откройте актуальную версию и сравните черновик."})
		case errors.Is(err, admin.ErrEditorSiteSaveBusy), errors.Is(err, admin.ErrEditorSaveIDReused):
			writeJSON(w, 409, errorResponse{Error: "Не удалось подтвердить версию карточки. Обновите редактор."})
		default:
			h.failed(w, "commit editor", err)
		}
	}
}
