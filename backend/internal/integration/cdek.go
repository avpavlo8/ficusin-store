package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/money"
)

const (
	cdekBaseURL      = "https://api.cdek.ru/v2"
	cdekFromCityCode = 159
)

var (
	ErrCDEKOutcomeUnknown      = errors.New("результат операции СДЭК неизвестен")
	ErrCDEKOrderNotFound       = errors.New("отправление СДЭК не найдено")
	ErrCDEKCancellationPending = errors.New("СДЭК ещё подтверждает удаление заявки")
)

type CDEKCity struct {
	Code        int    `json:"code"`
	City        string `json:"city"`
	Region      string `json:"region,omitempty"`
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
}

type CDEKLocation struct {
	City        string `json:"city"`
	Address     string `json:"address"`
	AddressFull string `json:"address_full,omitempty"`
}

type CDEKOffice struct {
	Code     string       `json:"code"`
	Name     string       `json:"name"`
	Type     string       `json:"type,omitempty"`
	Location CDEKLocation `json:"location"`
	WorkTime string       `json:"work_time,omitempty"`
}

type CDEKQuote struct {
	transportMinor int64  // Preserve carrier kopecks until the final customer total is rounded.
	TariffCode     int    `json:"tariffCode"`
	TariffName     string `json:"tariffName"`
	Price          int    `json:"price"`
	DaysMin        int    `json:"daysMin"`
	DaysMax        int    `json:"daysMax"`
}

// Parcel is one box, in centimetres and grams.
//
// Size matters as much as weight: CDEK bills whichever is larger, the real
// weight or the volumetric one (length × width × height ÷ 5000). A plant
// weighs little and takes a lot of room, so the box is almost always what we
// are paying for — which is why every product carries its own dimensions.
type Parcel struct {
	LengthCM    int
	WidthCM     int
	HeightCM    int
	WeightGrams int
}

// Measured reports whether the box has been filled in. An unmeasured product
// gets no quote at all: a guessed size becomes a real number on the checkout
// page, and a price we cannot stand behind is worse than saying the manager
// will work it out.
func (parcel Parcel) Measured() bool {
	return parcel.LengthCM > 0 && parcel.WidthCM > 0 &&
		parcel.HeightCM > 0 && parcel.WeightGrams > 0
}

// CombineParcels puts several boxes into the one that will be shipped.
//
// The boxes are stood side by side: each is laid down on its longest side,
// the shipping box is as long and as tall as the largest of them, and as
// wide as all of them together. A pineapple in 40×20×20 next to a monstera
// in 60×20×20 travels as 60×40×20.
//
// This overstates nothing and understates nothing badly: boxes really do
// stand next to each other, and stacking them smarter is the packer's job,
// not something a price quote should assume.
//
// One unmeasured item makes the whole shipment unmeasured — it would travel
// in the same van, and pretending it takes no room would quote a price the
// shop cannot honour.
func CombineParcels(parcels []Parcel) (Parcel, bool) {
	if len(parcels) == 0 {
		return Parcel{}, false
	}
	combined := Parcel{}
	for _, parcel := range parcels {
		if !parcel.Measured() {
			return Parcel{}, false
		}
		sides := []int{parcel.LengthCM, parcel.WidthCM, parcel.HeightCM}
		sort.Sort(sort.Reverse(sort.IntSlice(sides)))
		combined.LengthCM = max(combined.LengthCM, sides[0])
		combined.WidthCM += sides[1]
		combined.HeightCM = max(combined.HeightCM, sides[2])
		combined.WeightGrams += parcel.WeightGrams
	}
	return combined, true
}

type CDEKClient struct {
	clientID     string
	clientSecret string
	httpClient   *http.Client
	mu           sync.Mutex
	token        string
	tokenExpiry  time.Time
}

func NewCDEKClient(clientID, clientSecret string) *CDEKClient {
	return &CDEKClient{
		clientID:     strings.TrimSpace(clientID),
		clientSecret: strings.TrimSpace(clientSecret),
		httpClient:   &http.Client{Timeout: 20 * time.Second},
	}
}

// Configured reports whether delivery by CDEK can work at all. The checkout
// asks before offering it, so a shop without keys does not send customers
// down a road that ends in an error.
func (client *CDEKClient) Configured() bool {
	return client.clientID != "" && client.clientSecret != ""
}

func (client *CDEKClient) FindCities(ctx context.Context, city string) ([]CDEKCity, error) {
	// /location/cities requires an exact city name; the suggest endpoint
	// accepts the partial name entered in the checkout's autocomplete.
	query := url.Values{"name": {strings.TrimSpace(city)}, "country_code": {"RU"}}
	var suggestions []struct {
		Code        int    `json:"code"`
		FullName    string `json:"full_name"`
		CountryCode string `json:"country_code"`
	}
	if err := client.request(ctx, http.MethodGet, "/location/suggest/cities?"+query.Encode(), nil, &suggestions); err != nil {
		return nil, err
	}
	filtered := make([]CDEKCity, 0, len(suggestions))
	for _, item := range suggestions {
		if item.Code > 0 && strings.TrimSpace(item.FullName) != "" && (item.CountryCode == "" || item.CountryCode == "RU") {
			filtered = append(filtered, CDEKCity{Code: item.Code, City: strings.TrimSpace(item.FullName), CountryCode: item.CountryCode})
		}
	}
	return filtered, nil
}

func (client *CDEKClient) GetOffices(ctx context.Context, cityCode int) ([]CDEKOffice, error) {
	query := url.Values{
		"city_code":  {strconv.Itoa(cityCode)},
		"type":       {"PVZ"},
		"is_handout": {"true"},
	}
	var offices []CDEKOffice
	if err := client.request(ctx, http.MethodGet, "/deliverypoints?"+query.Encode(), nil, &offices); err != nil {
		return nil, err
	}
	filtered := offices[:0]
	for _, office := range offices {
		if strings.TrimSpace(office.Location.Address) != "" {
			filtered = append(filtered, office)
		}
	}
	sort.Slice(filtered, func(left, right int) bool {
		return filtered[left].Location.Address < filtered[right].Location.Address
	})
	return filtered, nil
}

// CalculatePVZ returns every tariff that ends at a pick-up point, cheapest
// first. Customers choose for themselves: the cheapest option is often three
// days slower, and that is not our call to make for them.
func (client *CDEKClient) CalculatePVZ(
	ctx context.Context,
	cityCode int,
	box Parcel,
) ([]CDEKQuote, error) {
	return client.CalculatePVZPackages(ctx, cityCode, []Parcel{box})
}

// CalculatePVZPackages quotes the exact set of physical boxes. This is used
// by the manager's partial-shipment editor: merging two plants into one box
// and sending two separate boxes are deliberately different quotes.
func (client *CDEKClient) CalculatePVZPackages(
	ctx context.Context,
	cityCode int,
	boxes []Parcel,
) ([]CDEKQuote, error) {
	return client.calculatePackages(ctx, cityCode, boxes, "")
}

// CalculateCourierPackages quotes delivery from the shop's usual drop-off to the recipient's door.
func (client *CDEKClient) CalculateCourierPackages(ctx context.Context, cityCode int, shipmentPoint string, boxes []Parcel) ([]CDEKQuote, error) {
	if strings.TrimSpace(shipmentPoint) == "" {
		return nil, errors.New("не указан пункт сдачи СДЭК")
	}
	return client.calculatePackages(ctx, cityCode, boxes, shipmentPoint)
}

func (client *CDEKClient) calculatePackages(ctx context.Context, cityCode int, boxes []Parcel, shipmentPoint string) ([]CDEKQuote, error) {
	if cityCode <= 0 {
		return nil, errors.New("не указан город СДЭК")
	}
	if len(boxes) == 0 {
		return nil, errors.New("не указаны коробки")
	}
	packages := make([]map[string]int, 0, len(boxes))
	for _, box := range boxes {
		if !box.Measured() {
			return nil, errors.New("у каждой коробки должны быть указаны размеры и вес")
		}
		packages = append(packages, map[string]int{
			"weight": box.WeightGrams,
			"length": box.LengthCM,
			"width":  box.WidthCM,
			"height": box.HeightCM,
		})
	}
	type tariff struct {
		Code         int     `json:"tariff_code"`
		Name         string  `json:"tariff_name"`
		DeliveryMode int     `json:"delivery_mode"`
		DeliverySum  float64 `json:"delivery_sum"`
		PeriodMin    int     `json:"period_min"`
		PeriodMax    int     `json:"period_max"`
	}
	body := map[string]any{
		"type":          1,
		"currency":      1,
		"from_location": map[string]int{"code": cdekFromCityCode},
		"to_location":   map[string]int{"code": cityCode},
		"packages":      packages,
	}
	courier := shipmentPoint != ""
	if courier {
		body["shipment_point"] = shipmentPoint
	}
	var result struct {
		Tariffs []tariff `json:"tariff_codes"`
	}
	if err := client.request(ctx, http.MethodPost, "/calculator/tarifflist", body, &result); err != nil {
		return nil, err
	}
	sort.Slice(result.Tariffs, func(left, right int) bool {
		return result.Tariffs[left].DeliverySum < result.Tariffs[right].DeliverySum
	})
	quotes := make([]CDEKQuote, 0, len(result.Tariffs))
	for _, option := range result.Tariffs {
		// Mode 3 is warehouse-to-door. Mode 1 also dispatches a pickup courier, which the shop does not request.
		matches := option.DeliveryMode == 3
		if !courier {
			matches = option.DeliveryMode == 2 || option.DeliveryMode == 4
		}
		if option.Code <= 0 || option.DeliverySum <= 0 || !matches {
			continue
		}
		transportMinor, err := money.Minor(option.DeliverySum)
		if err != nil {
			continue
		}
		quotes = append(quotes, CDEKQuote{
			TariffCode:     option.Code,
			TariffName:     option.Name,
			Price:          int(option.DeliverySum + .999999),
			transportMinor: transportMinor,
			DaysMin:        option.PeriodMin,
			DaysMax:        option.PeriodMax,
		})
	}
	if len(quotes) == 0 {
		if courier {
			return nil, errors.New("СДЭК не нашёл доставку до двери")
		}
		return nil, errors.New("СДЭК не нашёл доставку до пункта выдачи")
	}
	// A dozen near-identical tariffs is a decision, not a choice. Four is
	// enough to cover "cheapest" through "fastest".
	if len(quotes) > 4 {
		quotes = quotes[:4]
	}
	return quotes, nil
}

func (client *CDEKClient) request(
	ctx context.Context,
	method, path string,
	body any,
	destination any,
) error {
	var encoded *bytes.Reader
	if body == nil {
		encoded = bytes.NewReader(nil)
	} else {
		value, err := json.Marshal(body)
		if err != nil {
			return err
		}
		encoded = bytes.NewReader(value)
	}
	request, err := http.NewRequestWithContext(ctx, method, cdekBaseURL+path, encoded)
	if err != nil {
		return err
	}
	token, err := client.accessToken(ctx)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Ficusin-Store/1.0")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%w: СДЭК временно недоступен: %v", ErrCDEKOutcomeUnknown, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return cdekResponseError(response, request)
	}
	if err := json.NewDecoder(response.Body).Decode(destination); err != nil {
		return fmt.Errorf("%w: СДЭК вернул некорректный ответ: %v", ErrCDEKOutcomeUnknown, err)
	}
	return nil
}

func (client *CDEKClient) accessToken(ctx context.Context) (string, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.token != "" && time.Now().Before(client.tokenExpiry) {
		return client.token, nil
	}
	if !client.Configured() {
		return "", errors.New("учётные данные СДЭК не заданы: CDEK_CLIENT_ID и CDEK_CLIENT_SECRET")
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {client.clientID},
		"client_secret": {client.clientSecret},
	}
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		cdekBaseURL+"/oauth/token",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "Ficusin-Store/1.0")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("СДЭК не выдал токен: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("СДЭК не выдал токен: %d", response.StatusCode)
	}
	var result struct {
		Token     string `json:"access_token"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return "", err
	}
	client.token = result.Token
	client.tokenExpiry = time.Now().Add(time.Duration(max(60, result.ExpiresIn-120)) * time.Second)
	return client.token, nil
}

// Shipment is an order handed to CDEK.
type Shipment struct {
	// UUID is CDEK's own identifier: the only reliable way to ask about a
	// shipment later. The tracking number appears a little afterwards.
	UUID                string
	TrackNumber         string
	Status              string
	StatusReason        string
	RegistrationError   string
	CancellationPending bool
}

// ShipmentRequest is everything CDEK needs to accept a parcel.
type ShipmentRequest struct {
	OrderNumber    string
	TariffCode     int
	OfficeCode     string
	CityCode       int
	CourierAddress string
	ShipmentPoint  string
	Box            Parcel
	Items          []ShipmentItem
	// Packages is the measured packing accepted by the customer. When it is
	// present, CDEK receives these exact places. Box and Items remain as the
	// backwards-compatible path for ordinary orders.
	Packages      []ShipmentPackage
	SenderName    string
	SenderPhone   string
	SenderAddress string
	// Recipient details go to CDEK because a courier cannot deliver to
	// nobody. This is a Russian carrier under a contract, not a foreign
	// service — unlike Telegram, where contacts must never appear.
	RecipientName  string
	RecipientPhone string
	// PaymentOnDelivery is an additional shop collection at delivery, not
	// the CDEK transport tariff. Normal prepaid-plant orders must pass zero.
	PaymentOnDelivery float64
}

type ShipmentPackage struct {
	Number string
	Box    Parcel
	Items  []ShipmentItem
}

type ShipmentItem struct {
	Name     string
	Price    float64
	Quantity int
	// WeightGrams is per unit; CDEK wants a weight for every line.
	WeightGrams int
}

// CreateOrder hands a parcel to CDEK and returns its identifier. It is
// called only for orders the shop is actually ready to ship.
func (client *CDEKClient) CreateOrder(
	ctx context.Context,
	request ShipmentRequest,
) (Shipment, error) {
	if !client.Configured() {
		return Shipment{}, errors.New("СДЭК не настроен")
	}
	courierAddress := strings.TrimSpace(request.CourierAddress)
	if courierAddress != "" {
		if request.CityCode <= 0 || request.OfficeCode != "" {
			return Shipment{}, errors.New("Проверьте город и адрес доставки курьером СДЭК")
		}
		if request.ShipmentPoint == "" {
			return Shipment{}, errors.New("Укажите пункт сдачи для курьерской доставки СДЭК")
		}
	}
	if courierAddress == "" && request.OfficeCode == "" {
		return Shipment{}, errors.New("Выберите пункт выдачи СДЭК")
	}
	if request.TariffCode <= 0 {
		return Shipment{}, errors.New("Рассчитайте доставку и выберите тариф СДЭК")
	}
	packages := make([]map[string]any, 0, max(1, len(request.Packages)))
	if len(request.Packages) == 0 {
		request.Packages = []ShipmentPackage{{Number: request.OrderNumber, Box: request.Box, Items: request.Items}}
	}
	for _, current := range request.Packages {
		number := current.Number
		if number == "" {
			number = request.OrderNumber
		}
		packages = append(packages, map[string]any{
			"number": number,
			"weight": max(1, current.Box.WeightGrams),
			"length": max(1, current.Box.LengthCM),
			"width":  max(1, current.Box.WidthCM),
			"height": max(1, current.Box.HeightCM),
			"items":  shipmentItems(current.Items),
		})
	}
	body := map[string]any{
		"type":        1,
		"number":      request.OrderNumber,
		"tariff_code": request.TariffCode,
		"packages":    packages,
		"sender":      map[string]any{"name": request.SenderName, "phones": phones(request.SenderPhone)},
		"recipient":   map[string]any{"name": request.RecipientName, "phones": phones(request.RecipientPhone)},
		"comment":     "Заказ " + request.OrderNumber + " с сайта ficusin.ru",
	}
	if courierAddress != "" {
		body["shipment_point"] = request.ShipmentPoint
		body["to_location"] = map[string]any{"code": request.CityCode, "address": courierAddress}
	} else {
		body["from_location"] = map[string]any{"code": cdekFromCityCode, "address": request.SenderAddress}
		body["delivery_point"] = request.OfficeCode
	}
	if request.PaymentOnDelivery > 0 {
		// Additional shop collection; do not use for the carrier tariff.
		body["delivery_recipient_cost"] = map[string]any{"value": request.PaymentOnDelivery}
	}
	var result cdekOrderResponse
	if err := client.request(ctx, http.MethodPost, "/orders", body, &result); err != nil {
		return Shipment{}, err
	}
	diagnostic := result.registrationError()
	if diagnostic != "" && result.Entity.UUID == "" {
		return Shipment{}, errors.New(diagnostic)
	}
	if result.Entity.UUID == "" {
		return Shipment{}, fmt.Errorf("%w: СДЭК не вернул номер заявки", ErrCDEKOutcomeUnknown)
	}
	shipment := result.shipment()
	if diagnostic != "" && shipment.TrackNumber == "" {
		shipment.Status = "INVALID"
		shipment.StatusReason = "Некорректный заказ"
		shipment.RegistrationError = diagnostic
	}
	return shipment, nil
}

// FindOrderByNumber resolves a lost create response without issuing another
// create request. The merchant order number is stable and unique in Ficusin.
func (client *CDEKClient) FindOrderByNumber(ctx context.Context, number string) (Shipment, error) {
	return client.findOrder(ctx, "im_number", number)
}

// FindOrderByTrack reads a shipment already registered under the CDEK account.
func (client *CDEKClient) FindOrderByTrack(ctx context.Context, track string) (Shipment, error) {
	track = strings.TrimSpace(track)
	shipment, err := client.findOrder(ctx, "cdek_number", track)
	if err != nil {
		return Shipment{}, err
	}
	if shipment.TrackNumber != track {
		return Shipment{}, errors.New("СДЭК вернул другой трек-номер")
	}
	return shipment, nil
}

func (client *CDEKClient) findOrder(ctx context.Context, key, value string) (Shipment, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Shipment{}, ErrCDEKOrderNotFound
	}
	query := url.Values{key: []string{value}}
	var result cdekOrderResponse
	if err := client.request(ctx, http.MethodGet, "/orders?"+query.Encode(), nil, &result); err != nil {
		return Shipment{}, err
	}
	if err := result.lookupFailure(); err != nil {
		return Shipment{}, err
	}
	if result.Entity.UUID == "" {
		return Shipment{}, ErrCDEKOrderNotFound
	}
	return result.shipment(), nil
}

// FetchOrder asks what has happened to a shipment. CDEK registers a parcel
// asynchronously, so the tracking number is often empty on the first ask.
func (client *CDEKClient) FetchOrder(ctx context.Context, uuid string) (Shipment, error) {
	if !client.Configured() {
		return Shipment{}, errors.New("СДЭК не настроен")
	}
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		return Shipment{}, errors.New("не указан UUID отправления СДЭК")
	}
	var result cdekOrderResponse
	if err := client.request(ctx, http.MethodGet, "/orders/"+url.PathEscape(uuid), nil, &result); err != nil {
		return Shipment{}, err
	}
	if err := result.lookupFailure(); err != nil {
		return Shipment{}, err
	}
	if result.Entity.UUID != uuid {
		return Shipment{}, fmt.Errorf("%w: UUID в ответе СДЭК не совпал", ErrCDEKOutcomeUnknown)
	}
	shipment := result.shipment()
	for _, attempt := range result.Requests {
		if attempt.Type != "DELETE" {
			continue
		}
		if attempt.State == "SUCCESSFUL" && len(attempt.Errors) == 0 {
			shipment.Status, shipment.StatusReason = "REMOVED", "Заявка удалена в СДЭК"
			shipment.CancellationPending = false
			break
		}
		if attempt.State == "ACCEPTED" {
			shipment.CancellationPending = true
		}
	}
	return shipment, nil
}

// CancelOrder is idempotent for an already removed application. An accepted
// asynchronous DELETE is only pending; a subsequent GET must confirm removal.
func (client *CDEKClient) CancelOrder(ctx context.Context, uuid string) error {
	return client.cancelOrder(ctx, uuid, false)
}

var ErrCDEKRegistrationChanged = errors.New("Статус заявки СДЭК изменился. Проверьте текущую заявку перед повтором")

func (client *CDEKClient) CancelRejectedOrder(ctx context.Context, uuid string) error {
	return client.cancelOrder(ctx, uuid, true)
}

func (client *CDEKClient) cancelOrder(ctx context.Context, uuid string, rejectedOnly bool) error {
	shipment, err := client.FetchOrder(ctx, uuid)
	if errors.Is(err, ErrCDEKOrderNotFound) || (err == nil && shipment.Status == "REMOVED") {
		return nil
	}
	if err != nil {
		return err
	}
	if rejectedOnly && (!strings.EqualFold(shipment.Status, "INVALID") || shipment.TrackNumber != "") {
		return ErrCDEKRegistrationChanged
	}
	if shipment.CancellationPending {
		return ErrCDEKCancellationPending
	}
	var result cdekOrderResponse
	if err := client.request(ctx, http.MethodDelete, "/orders/"+url.PathEscape(uuid), nil, &result); err != nil {
		// A duplicate DELETE can be rejected after the first one completed.
		// Only a read of this same UUID can reconcile an ambiguous response.
		confirmed, lookupErr := client.FetchOrder(ctx, uuid)
		if errors.Is(lookupErr, ErrCDEKOrderNotFound) || (lookupErr == nil && confirmed.Status == "REMOVED") {
			return nil
		}
		return err
	}
	if err := result.failure(); err != nil {
		return err
	}
	for _, attempt := range result.Requests {
		if attempt.Type == "DELETE" && attempt.State == "SUCCESSFUL" {
			return nil
		}
	}
	return ErrCDEKCancellationPending
}

func shipmentItems(items []ShipmentItem) []map[string]any {
	encoded := make([]map[string]any, 0, len(items))
	for _, item := range items {
		encoded = append(encoded, map[string]any{
			"name":     truncateRunes(item.Name, 120),
			"ware_key": truncateRunes(item.Name, 20),
			"payment":  map[string]any{"value": 0},
			"cost":     item.Price,
			"weight":   max(1, item.WeightGrams),
			"amount":   max(1, item.Quantity),
		})
	}
	return encoded
}

func phones(number string) []map[string]string {
	if strings.TrimSpace(number) == "" {
		return []map[string]string{}
	}
	return []map[string]string{{"number": number}}
}
