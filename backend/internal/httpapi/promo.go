package httpapi

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
	"net/http"
)

type promoService interface {
	IssuePromos(context.Context, int64, int, int) ([]string, error)
	ListPromos(context.Context) ([]order.Promo, error)
	RevokePromo(context.Context, int64, string) error
	PreviewPromo(context.Context, string) (int, error)
}
type promoHandlers struct {
	adminHandlers
	service promoService
}

func (h promoHandlers) result(w http.ResponseWriter, data any, err error) {
	w.Header().Set("Cache-Control", "private, no-store")
	var v *order.ValidationError
	if errors.As(err, &v) {
		writeJSON(w, 400, errorResponse{Error: v.Message})
		return
	}
	if err != nil {
		h.failed(w, "promo code", err)
		return
	}
	writeJSON(w, 200, data)
}
func (h promoHandlers) list(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := h.authorize(w, r, admin.PermissionDashboard); !ok {
		return
	}
	codes, err := h.service.ListPromos(r.Context())
	h.result(w, map[string]any{"codes": codes}, err)
}
func (h promoHandlers) issue(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.authorize(w, r, admin.PermissionDashboard)
	if !ok {
		return
	}
	var body struct {
		Percent int `json:"percent"`
		Count   int `json:"count"`
	}
	if decodeJSON(r, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Проверьте скидку и количество"})
		return
	}
	codes, err := h.service.IssuePromos(r.Context(), actor.CustomerID, body.Percent, body.Count)
	h.result(w, map[string]any{"codes": codes}, err)
}

type promoBody struct {
	Code string `json:"code"`
}

func (h promoHandlers) revoke(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.authorize(w, r, admin.PermissionDashboard)
	if !ok {
		return
	}
	var body promoBody
	if decodeJSON(r, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Проверьте код"})
		return
	}
	h.result(w, struct{}{}, h.service.RevokePromo(r.Context(), actor.CustomerID, body.Code))
}
func (h promoHandlers) preview(w http.ResponseWriter, r *http.Request) {
	var body promoBody
	if decodeJSON(r, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Проверьте код"})
		return
	}
	percent, err := h.service.PreviewPromo(r.Context(), body.Code)
	h.result(w, map[string]int{"percent": percent}, err)
}
