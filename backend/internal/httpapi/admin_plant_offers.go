package httpapi

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"net/http"
)

func plantOffersHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, a, ok := h.authorize(w, r, admin.PermissionProductsManage)
		if !ok {
			return
		}
		var body admin.PlantOfferRequest
		if decodeJSON(r, &body) != nil {
			writeJSON(w, 400, errorResponse{Error: "Проверьте параметры скидки"})
			return
		}
		repo, ok := h.repository.(interface {
			PlantOffers(context.Context, admin.Actor, admin.PlantOfferRequest) (admin.PlantOfferPlan, error)
		})
		if !ok {
			h.failed(w, "plant offers", errors.New("repository unavailable"))
			return
		}
		result, e := repo.PlantOffers(r.Context(), a, body)
		if errors.Is(e, admin.ErrInvalidInput) {
			writeJSON(w, 400, errorResponse{Error: "Проверьте параметры и обновите расчёт"})
			return
		}
		if e != nil {
			h.failed(w, "plant offers", e)
			return
		}
		writeJSON(w, 200, result)
	}
}
