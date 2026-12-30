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
	GiftWidget(context.Context, *bool) (bool, error)
	UnlinkedPayments(context.Context, []integration.GiftSale) ([]integration.GiftSale, error)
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
	if (body.Kind == "issue" || body.Kind == "sabyIssue") && a.Role != admin.RoleOwner && a.Role != admin.RoleAdministrator {
		writeJSON(w, 403, errorResponse{Error: "Выпуск доступен администратору и владельцу"})
		return
	}
	if body.Kind == "reconcile" || body.Kind == "receiptSpend" || body.Kind == "sabyIssue" {
		if (body.Kind == "reconcile" && a.Role != admin.RoleOwner) || h.reader == nil {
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
		if body.Kind == "sabyIssue" {
			if !matchesGiftIssue(body, evidence) {
				writeJSON(w, 409, errorResponse{Error: "Продажа не подтверждена СБИС. Обновите журнал и сверьте чек."})
				return
			}
			body.Kind = "issue"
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

func giftSalesDay(raw string, now time.Time) (time.Time, bool) {
	msk := time.FixedZone("MSK", 3*3600)
	if raw == "" {
		return now.In(msk), true
	}
	day, err := time.ParseInLocation(time.DateOnly, raw, msk)
	return day, err == nil && day.Year() >= 2000 && !day.After(now)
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
		rawDay := r.URL.Query().Get("day")
		day, valid := giftSalesDay(rawDay, time.Now())
		if !valid {
			writeJSON(w, 400, errorResponse{Error: "Укажите дату продажи не позже сегодняшнего дня по Москве"})
			return
		}
		if reader != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			items, err := reader.GiftSales(ctx, day)
			if err == nil {
				issues := []integration.GiftSale{}
				payments := []integration.GiftSale{}
				for _, sale := range items {
					if sale.PaymentOrder == "" {
						issues = append(issues, sale)
					} else if rawDay == "" && actor.Role == admin.RoleOwner && !sale.Mixed {
						payments = append(payments, sale)
					}
				}
				links, err := h.service.GiftSaleLinks(ctx, issues)
				h.result(w, map[string]any{"day": day.Format(time.DateOnly), "items": issues, "payments": payments, "links": links}, err)
				return
			}
		}
		writeJSON(w, 503, errorResponse{Error: "Не удалось загрузить продажи Saby. Введите данные по чеку вручную."})
	}
}

func (h giftHandlers) widget(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		h.result(w, map[string]bool{"enabled": false}, nil)
		return
	}
	enabled, err := h.service.GiftWidget(r.Context(), nil)
	h.result(w, map[string]bool{"enabled": enabled}, err)
}

func (h giftHandlers) configureWidget(w http.ResponseWriter, r *http.Request) {
	_, a, ok := h.authorize(w, r, admin.PermissionOrdersEdit)
	if !ok {
		return
	}
	if a.Role != admin.RoleOwner {
		writeJSON(w, 403, errorResponse{Error: "Только владелец"})
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if decodeJSON(r, &input) != nil || input.Enabled == nil {
		writeJSON(w, 400, errorResponse{Error: "Укажите видимость виджета"})
		return
	}
	enabled, err := h.service.GiftWidget(r.Context(), input.Enabled)
	h.result(w, map[string]bool{"enabled": enabled}, err)
}

func matchesGiftIssue(body order.GiftRequest, sales []integration.GiftSale) bool {
	for _, sale := range sales {
		if sale.PaymentOrder == "" && sale.Number != "" && sale.Number == body.Saby && sale.Receipt == body.Receipt && sale.Amount == body.Amount {
			return true
		}
	}
	return false
}

func (h giftHandlers) payments(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	_, actor, ok := h.authorize(w, r, admin.PermissionOrdersEdit)
	if !ok {
		return
	}
	if h.reader != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		sales, err := h.reader.GiftSales(ctx, time.Now())
		if err == nil {
			items, e := h.service.UnlinkedPayments(ctx, sales)
			out := map[string]any{"items": items}
			if e == nil && (actor.Role == admin.RoleOwner || actor.Role == admin.RoleAdministrator) {
				issues := []integration.GiftSale{}
				for _, sale := range sales {
					if sale.PaymentOrder == "" {
						issues = append(issues, sale)
					}
				}
				links, err := h.service.GiftSaleLinks(ctx, issues)
				if err != nil {
					h.result(w, nil, err)
					return
				}
				out["issues"] = issues
				out["links"] = links
			}
			h.result(w, out, e)
			return
		}
	}
	writeJSON(w, 503, errorResponse{Error: "Не удалось загрузить чеки. Введите ФН/ФД вручную."})
}
