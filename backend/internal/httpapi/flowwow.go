package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

type flowwowService interface {
	RetailQuote(context.Context, int64, int64, bool) (int64, error)
	List(context.Context) (any, error)
	Reference(context.Context, string, string) (json.RawMessage, error)
	Remote(context.Context, int) (any, error)
}

func flowwowHandler(h adminHandlers, s flowwowService, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		permission := admin.PermissionIntegrationsEdit
		if kind == "references" || kind == "price-quote" {
			permission = admin.PermissionProductsRead
		}
		if _, _, ok := h.authorize(w, r, permission); !ok {
			return
		}
		var data any
		var e error
		switch kind {
		case "price-quote":
			category, categoryErr := strconv.ParseInt(r.URL.Query().Get("category"), 10, 64)
			retail, retailErr := strconv.ParseInt(r.URL.Query().Get("retailMinor"), 10, 64)
			if categoryErr != nil || category <= 0 || retailErr != nil || retail <= 0 || retail > 100000000000 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Проверьте подкатегорию Flowwow и цену сайта"})
				return
			}
			operation := r.URL.Query().Get("operation")
			if r.URL.Query().Has("operation") && operation != "create" {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Неизвестная операция расчёта цены Flowwow"})
				return
			}
			price, err := s.RetailQuote(r.Context(), category, retail, operation == "create")
			if err != nil {
				h.logger.Error("flowwow retail quote", "error", err)
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Не удалось рассчитать цену Flowwow"})
				return
			}
			data = map[string]int64{"priceMinor": price}
		case "list":
			data, e = s.List(r.Context())
		case "references":
			data, e = s.Reference(r.Context(), r.URL.Query().Get("kind"), r.URL.Query().Get("category"))
		case "products":
			page, err := strconv.Atoi(r.URL.Query().Get("page"))
			if err != nil || page < 0 {
				writeJSON(w, 400, errorResponse{Error: "Укажите номер страницы от 0"})
				return
			}
			data, e = s.Remote(r.Context(), page)
		}
		if e != nil {
			writeJSON(w, 503, errorResponse{Error: e.Error()})
			return
		}
		writeJSON(w, 200, data)
	}
}
