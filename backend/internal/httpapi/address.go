package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// addressSuggestHandler proxies Yandex's address suggest API so the key
// stays on the server. Without a key the endpoint reports "no suggestions"
// instead of failing, which lets the address field fall back to plain text
// entry until the key is configured.
func addressSuggestHandler(logger *slog.Logger, apiKey, environment string) http.Handler {
	client := &http.Client{Timeout: 8 * time.Second}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		query := strings.TrimSpace(request.URL.Query().Get("q"))
		city := strings.TrimSpace(request.URL.Query().Get("city"))
		suggestions := []string{}
		defer func() { writeJSON(response, http.StatusOK, map[string]any{"suggestions": suggestions}) }()
		if len([]rune(query)) < 3 || len([]rune(query)) > 500 || len([]rune(city)) > 250 {
			return
		}
		if environment == "staging" && city != "" {
			suggestions = stagingHouseSuggestions(city, query)
			return
		}
		if apiKey == "" {
			return
		}

		values := url.Values{}
		values.Set("apikey", apiKey)
		values.Set("text", query)
		values.Set("lang", "ru")
		values.Set("results", "7")
		values.Set("types", "house,street,locality")
		values.Set("print_address", "1")
		if city != "" {
			values.Set("text", city+", "+query)
			values.Set("types", "house")
			values.Set("countries", "ru")
		}

		outgoing, err := http.NewRequestWithContext(
			request.Context(),
			http.MethodGet,
			"https://suggest-maps.yandex.ru/v1/suggest?"+values.Encode(),
			nil,
		)
		if err != nil {
			return
		}
		result, err := client.Do(outgoing)
		if err != nil {
			if request.Context().Err() == nil {
				logger.Error("address suggest request failed")
			}
			return
		}
		defer result.Body.Close()
		if result.StatusCode != http.StatusOK {
			logger.Error("address suggest returned an error", "status", result.StatusCode)
			return
		}

		var payload struct {
			Results []struct {
				Title struct {
					Text string `json:"text"`
				} `json:"title"`
				Subtitle struct {
					Text string `json:"text"`
				} `json:"subtitle"`
				Address struct {
					FormattedAddress string             `json:"formatted_address"`
					Components       []addressComponent `json:"component"`
				} `json:"address"`
			} `json:"results"`
		}
		if err := json.NewDecoder(result.Body).Decode(&payload); err != nil {
			logger.Error("decode address suggest", "error", err)
			return
		}

		for _, item := range payload.Results {
			if city != "" {
				house := houseInCity(item.Address.Components, city)
				if house != "" && !slices.Contains(suggestions, house) {
					suggestions = append(suggestions, house)
				}
				continue
			}
			switch {
			case item.Address.FormattedAddress != "":
				suggestions = append(suggestions, item.Address.FormattedAddress)
			case item.Subtitle.Text != "":
				suggestions = append(suggestions, item.Subtitle.Text+", "+item.Title.Text)
			case item.Title.Text != "":
				suggestions = append(suggestions, item.Title.Text)
			}
		}
	})
}

type addressComponent struct {
	Name string   `json:"name"`
	Kind []string `json:"kind"`
}

func normalizedAddressText(value string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "ё", "е")
}

func houseInCity(components []addressComponent, city string) string {
	locality, _, _ := strings.Cut(city, ",")
	wantCity := normalizedAddressText(locality)
	var cityMatches bool
	var street, house string
	for _, component := range components {
		name := strings.TrimSpace(component.Name)
		switch {
		case slices.Contains(component.Kind, "LOCALITY"), slices.Contains(component.Kind, "PROVINCE"):
			cityMatches = cityMatches || normalizedAddressText(name) == wantCity
		case slices.Contains(component.Kind, "STREET"):
			street = name
		case slices.Contains(component.Kind, "HOUSE"):
			house = name
		}
	}
	if !cityMatches || street == "" || house == "" {
		return ""
	}
	return street + ", " + house
}

func stagingHouseSuggestions(city, query string) []string {
	locality, _, _ := strings.Cut(city, ",")
	addresses := map[string][]string{
		"москва":          {"Тверская улица, 1", "Тверская улица, 3", "улица Арбат, 1"},
		"рязань":          {"улица Новосёлов, 40А", "улица Новосёлов, 42", "улица Ленина, 1"},
		"санкт-петербург": {"Невский проспект, 1", "Невский проспект, 28"},
	}
	matches := []string{}
	for _, address := range addresses[normalizedAddressText(locality)] {
		if strings.Contains(normalizedAddressText(address), normalizedAddressText(query)) {
			matches = append(matches, address)
		}
	}
	return matches
}
