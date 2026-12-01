package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// NewStagingCDEKClient exercises the checkout carrier protocol with fixtures.
func NewStagingCDEKClient() *CDEKClient {
	client := NewCDEKClient("staging", "staging")
	client.httpClient.Transport = stagingCDEKTransport{}
	return client
}

type stagingCDEKTransport struct{}

var stagingCDEKCities = []struct {
	code    int
	name    string
	address string
}{
	{44, "Москва", "Тверская, 1"},
	{159, "Рязань", "Новосёлов, 40А"},
	{137, "Санкт-Петербург", "Невский проспект, 1"},
}

func (stagingCDEKTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var body any
	switch request.Method + " " + request.URL.Path {
	case "POST /v2/oauth/token":
		body = map[string]any{"access_token": "staging-cdek", "expires_in": 3600}
	case "GET /v2/location/suggest/cities":
		query := strings.ToLower(request.URL.Query().Get("name"))
		cities := make([]map[string]any, 0)
		for _, city := range stagingCDEKCities {
			if strings.Contains(strings.ToLower(city.name), query) {
				cities = append(cities, map[string]any{"code": city.code, "full_name": city.name, "country_code": "RU"})
			}
		}
		body = cities
	case "GET /v2/deliverypoints":
		offices := make([]CDEKOffice, 0, 1)
		for _, city := range stagingCDEKCities {
			if strconv.Itoa(city.code) == request.URL.Query().Get("city_code") {
				offices = append(offices, CDEKOffice{
					Code: "STG-" + strconv.Itoa(city.code), Name: "Тестовый пункт СДЭК",
					Location: CDEKLocation{City: city.name, Address: city.address},
				})
			}
		}
		body = offices
	case "POST /v2/calculator/tarifflist":
		body = map[string]any{"tariff_codes": []map[string]any{
			{"tariff_code": 136, "tariff_name": "Посылка до пункта выдачи", "delivery_mode": 4, "delivery_sum": 590, "period_min": 2, "period_max": 4},
			{"tariff_code": 137, "tariff_name": "Посылка до двери", "delivery_mode": 3, "delivery_sum": 860, "period_min": 2, "period_max": 3},
			{"tariff_code": 122, "tariff_name": "Экспресс до двери", "delivery_mode": 3, "delivery_sum": 1240, "period_min": 1, "period_max": 2},
		}}
	default:
		return nil, errors.New("стейджинг СДЭК поддерживает только справочники и расчёт")
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(encoded)), Request: request}, nil
}
