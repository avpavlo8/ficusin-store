package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	commerceanalytics "github.com/avpavlo8/ficusin-store/backend/internal/analytics"
	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/avpavlo8/ficusin-store/backend/internal/order"
)

type orderCreator interface {
	Create(context.Context, order.CreateInput) (order.Created, error)
}

type createOrderBody struct {
	Gift      *order.GiftReservation `json:"gift,omitempty"`
	PromoCode string                 `json:"promoCode,omitempty"`
	Express   order.ExpressInput     `json:"express"`
	Customer  struct {
		Name    string `json:"name"`
		Phone   string `json:"phone"`
		Email   string `json:"email"`
		Address string `json:"address"`
		Comment string `json:"comment"`
	} `json:"customer"`
	Delivery string `json:"delivery"`
	Items    []struct {
		ID                     string `json:"id"`
		Quantity               int    `json:"quantity"`
		ExpectedUnitPriceMinor *int64 `json:"expectedUnitPriceMinor,omitempty"`
	} `json:"items"`
	CDEK struct {
		CityCode       int    `json:"cityCode"`
		CityName       string `json:"cityName"`
		OfficeCode     string `json:"officeCode"`
		Mode           string `json:"mode"`
		CourierAddress string `json:"courierAddress"`
		TariffCode     int    `json:"tariffCode"`
		LegacyRepack   bool   `json:"repack"` // Checkout pages opened before this release still send it.
	} `json:"cdek"`
	// Consent mirrors the checkbox under the checkout form. The browser
	// marks it required, but the server has to see it too — that flag is
	// the only thing we can later show as evidence of the agreement.
	Consent       bool `json:"consent"`
	OfferAccepted bool `json:"offerAccepted"`
	// PaymentMethod is the option the customer picked. The server decides
	// whether they were entitled to it.
	PaymentMethod string                        `json:"paymentMethod"`
	Attribution   commerceanalytics.Attribution `json:"attribution"`
}

func createOrderHandler(
	logger *slog.Logger,
	authentication authService,
	creator orderCreator,
	payments paymentService,
	analytics analyticsStore,
) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body createOrderBody
		if err := decodeJSON(request, &body); err != nil {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректные данные заказа"})
			return
		}
		name := strings.TrimSpace(body.Customer.Name)
		phone := auth.NormalizeRussianPhone(body.Customer.Phone)
		email := strings.ToLower(strings.TrimSpace(body.Customer.Email))
		address := strings.TrimSpace(body.Customer.Address)
		delivery := strings.TrimSpace(body.Delivery)

		if delivery == "cdek" && body.CDEK.LegacyRepack {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Расчёт доставки изменился. Обновите страницу оформления и выберите тариф СДЭК."})
			return
		}

		var customerID *int64
		wholesaleApproved := false
		if cookie, err := request.Cookie(auth.CookieName); err == nil {
			user, lookupErr := authentication.UserByToken(request.Context(), cookie.Value)
			if lookupErr != nil {
				logger.Error("order session lookup failed", "error", lookupErr)
			} else if user != nil {
				customerID = &user.ID
				wholesaleApproved = user.WholesaleStatus == "approved"
				if name == "" {
					name = strings.Join(
						nonEmptyStrings(user.LastName, user.FullName, user.Patronymic),
						" ",
					)
				}
				if phone == "" {
					phone = user.Phone
				}
				if email == "" {
					email = strings.ToLower(strings.TrimSpace(user.Email))
				}
				if address == "" {
					address = strings.TrimSpace(user.DeliveryAddress)
				}
			}
		}

		switch {
		case !body.OfferAccepted:
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Примите условия оферты"})
			return
		case !body.Consent:
			writeJSON(response, http.StatusBadRequest, errorResponse{
				Error: "Подтвердите согласие на обработку персональных данных",
			})
			return
		case name == "" || email == "":
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Заполните имя, телефон и email"})
			return
		case phone == "":
			writeJSON(response, http.StatusBadRequest, errorResponse{
				Error: "Введите корректный российский номер телефона",
			})
			return
		case !emailPattern.MatchString(email) || len(email) > 254:
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Проверьте электронную почту"})
			return
		case delivery != "pickup" && delivery != "cdek" && delivery != "yandex" && address == "":
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Укажите адрес или пункт выдачи"})
			return
		}

		items := make([]order.ItemInput, 0, len(body.Items))
		for _, item := range body.Items {
			items = append(items, order.ItemInput{
				ID: strings.TrimSpace(item.ID), Quantity: item.Quantity, ExpectedUnitPriceMinor: item.ExpectedUnitPriceMinor,
			})
		}
		created, err := creator.Create(request.Context(), order.CreateInput{
			Gift:      body.Gift,
			PromoCode: body.PromoCode,
			Customer: order.CustomerInput{
				Name: name, Phone: phone, Email: email, Address: address,
				Comment: strings.TrimSpace(body.Customer.Comment),
			},
			Delivery: delivery, Express: body.Express,
			Items: items,
			CDEK: order.CDEKInput{
				CityCode: body.CDEK.CityCode, CityName: strings.TrimSpace(body.CDEK.CityName),
				OfficeCode: strings.TrimSpace(body.CDEK.OfficeCode),
				TariffCode: body.CDEK.TariffCode,
				Mode:       body.CDEK.Mode, CourierAddress: body.CDEK.CourierAddress,
			},
			CustomerID:    customerID,
			PaymentMethod: strings.TrimSpace(body.PaymentMethod),
			// Both of these come from our own records, never from the
			// browser: they are what decides who may pay by invoice and
			// whether card payment exists at all.
			WholesaleApproved:  wholesaleApproved,
			OnlinePaymentReady: available(payments),
			Consent:            body.Consent,
			OfferAccepted:      body.OfferAccepted,
			ClientIP:           clientIP(request),
			UserAgent:          request.UserAgent(),
		})
		var validationError *order.ValidationError
		if errors.As(err, &validationError) {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: validationError.Message})
			return
		}
		if err != nil {
			logger.Error("create order failed", "error", err)
			writeJSON(response, http.StatusInternalServerError, errorResponse{
				Error: "Не удалось сохранить заказ",
			})
			return
		}
		if analytics != nil {
			if err := analytics.RecordOrder(request.Context(), created.OrderNumber, created.Total, body.Attribution); err != nil {
				logger.Error("record order analytics failed", "order_number", created.OrderNumber, "error", err)
			}
		}
		writeJSON(response, http.StatusCreated, created)
	})
}

func nonEmptyStrings(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}
