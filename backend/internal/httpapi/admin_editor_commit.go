package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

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
		if err := decodeJSONWithLimit(r, &in, 4<<20); err != nil {
			if err.Error() == `json: unknown field "baseSaveId"` {
				// The previous frontend treats 409 as a stale edit and resets its form.
				writeJSON(w, http.StatusPreconditionFailed, errorResponse{Error: "Редактор обновился. Скопируйте нужные правки, обновите страницу и откройте товар заново."})
				return
			}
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
		case errors.Is(err, admin.ErrEditorSaveIDReused):
			writeJSON(w, 409, errorResponse{Error: "Попытка сохранения уже использована для других изменений"})
		case errors.Is(err, admin.ErrInvalidInput):
			message := strings.TrimPrefix(err.Error(), admin.ErrInvalidInput.Error()+": ")
			if message == admin.ErrInvalidInput.Error() {
				message = "Проверьте данные карточки"
			}
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: message})
		default:
			h.failed(w, "commit editor", err)
		}
	}
}

func editorReceiptHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, a, ok := h.authorize(w, r, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		repo, ok := h.repository.(interface {
			ReadEditorReceipt(context.Context, admin.Actor, int64, string) (admin.EditorCommitResult, error)
		})
		if !ok {
			h.failed(w, "editor receipt", errors.New("repository unavailable"))
			return
		}
		result, err := repo.ReadEditorReceipt(r.Context(), a, id, r.PathValue("saveId"))
		if err != nil {
			h.failed(w, "editor receipt", err)
			return
		}
		writeJSON(w, 200, result)
	}
}

func editorPricePreviewHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionProductsManage)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var body struct {
			Variants []admin.RetailPriceChange `json:"variants"`
		}
		if decodeJSON(r, &body) != nil {
			writeJSON(w, 400, errorResponse{Error: "Неверные цены вариантов"})
			return
		}
		repo, ok := h.repository.(interface {
			PreviewEditorPrices(context.Context, admin.Actor, int64, []admin.RetailPriceChange) (admin.EditorPricePreview, error)
		})
		if !ok {
			h.failed(w, "editor price preview", errors.New("repository unavailable"))
			return
		}
		result, e := repo.PreviewEditorPrices(r.Context(), actor, id, body.Variants)
		if e != nil {
			h.failed(w, "editor price preview", e)
			return
		}
		writeJSON(w, 200, result)
	}
}
