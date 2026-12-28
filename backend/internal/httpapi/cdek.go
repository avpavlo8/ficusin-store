package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/settings"
)

type cdekService interface {
	Configured() bool
	FindCities(context.Context, string) ([]integration.CDEKCity, error)
	GetOffices(context.Context, int) ([]integration.CDEKOffice, error)
	CalculatePVZ(context.Context, int, integration.Parcel) ([]integration.CDEKQuote, error)
	CalculateCourierPackages(context.Context, int, string, []integration.Parcel) ([]integration.CDEKQuote, error)
}

// packageRepository supplies the box each product travels in, so the price
// is quoted for the parcel that will actually be shipped.
type packageRepository interface {
	PackageSizes(context.Context, []string) (map[string]catalog.PackageSize, error)
}

type cdekHandlers struct {
	promoLimiter *rateLimiter
	promos       promoService
	auth         authService
	logger       *slog.Logger
	service      cdekService
	packages     packageRepository
	settings     settingsService
}

func (handlers cdekHandlers) get(response http.ResponseWriter, request *http.Request) {
	action := request.URL.Query().Get("action")
	// The checkout checks whether it can offer CDEK delivery.
	if action == "status" {
		available := handlers.available()
		writeJSON(response, http.StatusOK, map[string]bool{
			"available": available, "courierAvailable": available && handlers.courierShipmentPoint() != "",
		})
		return
	}
	if !handlers.available() {
		writeJSON(response, http.StatusServiceUnavailable, errorResponse{
			Error: "Доставка СДЭК временно недоступна",
		})
		return
	}

	switch action {
	case "cities":
		city := strings.TrimSpace(request.URL.Query().Get("city"))
		if len([]rune(city)) < 2 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Введите хотя бы 2 буквы"})
			return
		}
		cities, err := handlers.service.FindCities(request.Context(), city)
		if err != nil {
			handlers.externalError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"cities": cities})
	case "offices":
		cityCode, err := strconv.Atoi(request.URL.Query().Get("cityCode"))
		if err != nil || cityCode <= 0 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите город"})
			return
		}
		offices, err := handlers.service.GetOffices(request.Context(), cityCode)
		if err != nil {
			handlers.externalError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"offices": offices})
	default:
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Неизвестная операция"})
	}
}

func (handlers cdekHandlers) calculate(response http.ResponseWriter, request *http.Request) {
	if !handlers.available() {
		writeJSON(response, http.StatusServiceUnavailable, errorResponse{
			Error: "Доставка СДЭК временно недоступна",
		})
		return
	}
	var body struct {
		PromoCode string `json:"promoCode,omitempty"`
		CityCode  int    `json:"cityCode"`
		Mode      string `json:"mode"`
		Items     []struct {
			ID       string `json:"id"`
			Quantity int    `json:"quantity"`
		} `json:"items"`
	}
	if err := decodeJSON(request, &body); err != nil || body.CityCode <= 0 {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите город"})
		return
	}

	if body.Mode != "" && body.Mode != "pvz" && body.Mode != "courier" {
		writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите способ доставки СДЭК"})
		return
	}

	var shipmentPoint string
	if body.Mode == "courier" {
		shipmentPoint = handlers.courierShipmentPoint()
		if shipmentPoint == "" {
			writeJSON(response, http.StatusServiceUnavailable, errorResponse{Error: "Курьерская доставка СДЭК временно недоступна"})
			return
		}
	}

	slugs := make([]string, 0, len(body.Items))
	for _, item := range body.Items {
		if id := strings.TrimSpace(item.ID); id != "" {
			slugs = append(slugs, id)
		}
	}
	sizes := map[string]catalog.PackageSize{}
	if handlers.packages != nil && len(slugs) > 0 {
		loaded, err := handlers.packages.PackageSizes(request.Context(), slugs)
		if err != nil {
			handlers.logger.Error("load package sizes failed", "error", err)
		} else {
			sizes = loaded
		}
	}
	discountBPS := 0
	if handlers.auth != nil {
		if cookie, err := request.Cookie(auth.CookieName); err == nil {
			user, err := handlers.auth.UserByToken(request.Context(), cookie.Value)
			if err != nil {
				writeJSON(response, http.StatusOK, quoteUnavailable)
				return
			}
			if user != nil {
				discountBPS = max(0, min(9000, user.RetailDiscountBPS))
			}
		}
	}
	if body.PromoCode != "" && handlers.promos != nil {
		if !handlers.promoLimiter.allow(rateLimitIP(clientIP(request))) {
			writeJSON(response, http.StatusTooManyRequests, errorResponse{Error: "Слишком много проверок. Попробуйте через 10 минут"})
			return
		}
		percent, err := handlers.promos.PreviewPromo(request.Context(), body.PromoCode)
		if err != nil {
			writeJSON(response, http.StatusOK, quoteUnavailable)
			return
		}
		discountBPS = max(discountBPS, percent*100)
	}
	var declaredMinor int64
	parcels := make([]integration.Parcel, 0, len(body.Items))
	for _, item := range body.Items {
		size := sizes[strings.TrimSpace(item.ID)]
		if size.PriceMinor <= 0 || size.PriceMinor > money.MaxMinor/20 {
			writeJSON(response, http.StatusOK, quoteUnavailable)
			return
		}
		unitMinor := (size.PriceMinor*int64(10000-discountBPS) + 5000) / 10000
		if strings.HasPrefix(strings.TrimSpace(item.ID), "discount:") {
			unitMinor = size.PriceMinor
		}
		lineMinor := unitMinor * int64(max(1, min(20, item.Quantity)))
		if declaredMinor > money.MaxMinor-lineMinor {
			writeJSON(response, http.StatusOK, quoteUnavailable)
			return
		}
		declaredMinor += lineMinor
		parcel := integration.Parcel{
			LengthCM:    size.LengthCM,
			WidthCM:     size.WidthCM,
			HeightCM:    size.HeightCM,
			WeightGrams: size.WeightGrams,
		}
		for count := 0; count < max(1, min(20, item.Quantity)); count++ {
			parcels = append(parcels, parcel)
		}
	}

	box, measured := integration.CombineParcels(parcels)
	if !measured {
		// Some plant has no box filled in. The order still goes through —
		// the manager works the price out and calls back.
		writeJSON(response, http.StatusOK, quoteUnavailable)
		return
	}
	var quotes []integration.CDEKQuote
	var err error
	if body.Mode == "courier" {
		quotes, err = handlers.service.CalculateCourierPackages(request.Context(), body.CityCode, shipmentPoint, []integration.Parcel{box})
	} else {
		quotes, err = handlers.service.CalculatePVZ(request.Context(), body.CityCode, box)
	}
	if err != nil {
		// CDEK being down is our problem, not the customer's. Losing the
		// order over it would be the worse outcome.
		handlers.logger.Error("cdek quote failed", "error", err)
		writeJSON(response, http.StatusOK, quoteUnavailable)
		return
	}
	if len(quotes) == 0 {
		writeJSON(response, http.StatusOK, quoteUnavailable)
		return
	}
	quotes = integration.CDEKWithDeclaredValue(quotes, declaredMinor)
	// "quote" stays for the cheapest option: the checkout preselects it, and
	// older clients that only read this field keep working.
	writeJSON(response, http.StatusOK, map[string]any{
		"quote":  quotes[0],
		"quotes": quotes,
	})
}

// quoteUnavailable is the answer whenever a price cannot be produced, for
// whatever reason. The checkout shows the same sentence either way: the
// customer does not care which of our systems is having a moment.
var quoteUnavailable = map[string]any{
	"pending": true,
	"message": "Оплата после подтверждения заказа менеджером",
}

// available reports whether pick-up points can be offered at all. A missing
// service means the shop was assembled without CDEK, which counts as off
// rather than as a crash.
func (handlers cdekHandlers) available() bool {
	return handlers.service != nil && handlers.service.Configured()
}

func (handlers cdekHandlers) courierShipmentPoint() string {
	if handlers.settings == nil {
		return ""
	}
	return strings.TrimSpace(handlers.settings.All()[settings.CDEKSenderOffice])
}

func (handlers cdekHandlers) externalError(response http.ResponseWriter, err error) {
	handlers.logger.Error("cdek request failed", "error", err)
	writeJSON(response, http.StatusBadGateway, errorResponse{
		Error: "Не удалось получить данные СДЭК. Попробуйте ещё раз позже",
	})
}
