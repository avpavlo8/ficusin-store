package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
)

type giftService interface {
	GiftSaleLinks(context.Context, []integration.GiftSale) (map[string]string, error)
	Gifts(context.Context, int64, string) ([]order.Gift, error)
	GiftAction(context.Context, int64, bool, order.GiftRequest) (order.Gift, error)
	CheckGift(context.Context, order.GiftKey) (int64, error)
}
type giftHandlers struct {
	adminHandlers
	service giftService
	reader  giftSalesReader
}

func (h giftHandlers) result(w http.ResponseWriter, data any, err error) {
	w.Header().Set("Cache-Control", "private, no-store")
	var v *order.ValidationError
	if errors.As(err, &v) {
		writeJSON(w, 400, errorResponse{Error: v.Message})
		return
	}
	if err != nil {
		h.failed(w, "gift card", err)
		return
	}
	writeJSON(w, 200, data)
}
func (h giftHandlers) list(w http.ResponseWriter, r *http.Request) {
	_, a, ok := h.authorize(w, r, admin.PermissionOrdersEdit)
	if !ok {
		return
	}
	list, e := h.service.Gifts(r.Context(), a.CustomerID, r.URL.Query().Get("q"))
	h.result(w, map[string]any{"items": list}, e)
}
func (h giftHandlers) action(w http.ResponseWriter, r *http.Request) {
	_, a, ok := h.authorize(w, r, admin.PermissionOrdersEdit)
	if !ok {
		return
	}
	var body order.GiftRequest
	if decodeJSON(r, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Проверьте данные"})
		return
	}
	if body.Kind == "issue" && a.Role != admin.RoleOwner && a.Role != admin.RoleAdministrator {
		writeJSON(w, 403, errorResponse{Error: "Выпуск доступен администратору и владельцу"})
		return
	}
	if body.Kind == "reconcile" {
		if a.Role != admin.RoleOwner || h.reader == nil {
			writeJSON(w, 403, errorResponse{Error: "Сверка доступна владельцу при подключённом Saby"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		evidence, err := h.reader.GiftSales(ctx, time.Now())
		if err != nil {
			writeJSON(w, 503, errorResponse{Error: "Не удалось проверить чеки Saby"})
			return
		}
		body.Evidence = evidence
	}
	g, e := h.service.GiftAction(r.Context(), a.CustomerID, a.Role == admin.RoleOwner, body)
	h.result(w, g, e)
}
func (h giftHandlers) check(w http.ResponseWriter, r *http.Request) {
	var body order.GiftKey
	if decodeJSON(r, &body) != nil {
		writeJSON(w, 400, errorResponse{Error: "Проверьте данные"})
		return
	}
	n, e := h.service.CheckGift(r.Context(), body)
	h.result(w, map[string]int64{"balance": n}, e)
}

type giftSalesReader interface {
	GiftSales(context.Context, time.Time) ([]integration.GiftSale, error)
}

func (h giftHandlers) sales(reader giftSalesReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		_, actor, ok := h.authorize(w, r, admin.PermissionOrdersEdit)
		if !ok {
			return
		}
		if actor.Role != admin.RoleOwner && actor.Role != admin.RoleAdministrator {
			writeJSON(w, 403, errorResponse{Error: "Доступно администратору и владельцу"})
			return
		}
		if reader != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			items, err := reader.GiftSales(ctx, time.Now())
			if err == nil {
				issues := []integration.GiftSale{}
				payments := []integration.GiftSale{}
				for _, sale := range items {
					if sale.PaymentOrder == "" {
						issues = append(issues, sale)
					} else if actor.Role == admin.RoleOwner {
						payments = append(payments, sale)
					}
				}
				links, err := h.service.GiftSaleLinks(ctx, issues)
				h.result(w, map[string]any{"items": issues, "payments": payments, "links": links}, err)
				return
			}
		}
		writeJSON(w, 503, errorResponse{Error: "Не удалось загрузить продажи Saby. Введите данные по чеку вручную."})
	}
}
