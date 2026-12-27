package httpapi

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
	"net/http"
)

type expressService interface {
	ExpressEnabled() bool
	ExpressQuote(context.Context, order.QuoteInput) (integration.ExpressQuote, error)
	Dispatch(context.Context, int64, order.DispatchInput) (order.DispatchState, error)
}

func expressAPI(deps Dependencies, handlers adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		s, ok := deps.OrderCreator.(expressService)
		enabled := ok && s.ExpressEnabled()
		if r.Method == "GET" {
			writeJSON(w, 200, map[string]bool{"enabled": enabled && available(deps.Payments)})
			return
		}
		if !enabled {
			writeJSON(w, 503, errorResponse{Error: "Яндекс Доставка не подключена"})
			return
		}
		var out any
		var err error
		if r.PathValue("id") != "" {
			if _, _, ok := handlers.authorize(w, r, admin.PermissionOrdersEdit); !ok {
				return
			}
			id, ok := pathID(w, r)
			if !ok {
				return
			}
			var body order.DispatchInput
			if decodeJSON(r, &body) != nil || (body.Action != "info" && body.Action != "prepare" && body.Action != "accept") {
				writeJSON(w, 400, errorResponse{Error: "Проверьте действие"})
				return
			}
			out, err = s.Dispatch(r.Context(), id, body)
		} else {
			var body order.QuoteInput
			if decodeJSON(r, &body) != nil {
				writeJSON(w, 400, errorResponse{Error: "Проверьте параметры доставки"})
				return
			}
			out, err = s.ExpressQuote(r.Context(), body)
		}
		if err != nil {
			code := 400
			if errors.Is(err, integration.ErrExpress) {
				code = 502
			}
			writeJSON(w, code, errorResponse{Error: err.Error()})
			return
		}
		writeJSON(w, 200, out)
	}
}
