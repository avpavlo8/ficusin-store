package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

func (h procurementHandlers) flowwowPrices(w http.ResponseWriter, r *http.Request) {
	permission := admin.PermissionProcurementRead
	if r.Method == http.MethodPost {
		permission = admin.PermissionProcurementEdit
	}
	_, actor, ok := h.admin.authorize(w, r, permission)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var command struct {
		Fingerprint string `json:"fingerprint"`
		RetryFailed bool   `json:"retryFailed"`
	}
	if r.Method == http.MethodPost && (decodeJSON(r, &command) != nil || strings.TrimSpace(command.Fingerprint) == "") {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Сначала обновите список цен Flowwow"})
		return
	}
	repo, ok := h.admin.repository.(interface {
		ProcurementFlowwowPrices(context.Context, admin.Actor, int64, string, bool) (admin.ProcurementFlowwowPreview, error)
	})
	if !ok {
		h.admin.failed(w, "procurement Flowwow prices", errors.New("price repository unavailable"))
		return
	}
	prices, err := repo.ProcurementFlowwowPrices(r.Context(), actor, id, command.Fingerprint, command.RetryFailed)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, prices)
	case errors.Is(err, admin.ErrEditorConflict):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "Цены или связи Flowwow изменились. Обновите список перед отправкой."})
	case errors.Is(err, admin.ErrInvalidInput):
		message := strings.TrimPrefix(err.Error(), admin.ErrInvalidInput.Error()+": ")
		if message == admin.ErrInvalidInput.Error() {
			message = "Проверьте готовность закупки к выгрузке цен Flowwow"
		}
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: message})
	default:
		h.admin.failed(w, "procurement Flowwow prices", err)
	}
}
