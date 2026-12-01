package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/settings"
)

type cdekStub struct {
	configured    bool
	price         int
	called        bool
	box           integration.Parcel
	shipmentPoint string
	err           error
}

func (stub *cdekStub) Configured() bool { return stub.configured }

func (stub *cdekStub) FindCities(context.Context, string) ([]integration.CDEKCity, error) {
	stub.called = true
	return nil, stub.err
}

func (stub *cdekStub) GetOffices(context.Context, int) ([]integration.CDEKOffice, error) {
	stub.called = true
	return nil, stub.err
}

func TestCDEKDoesNotExposeProviderErrors(t *testing.T) {
	t.Parallel()

	stub := &cdekStub{configured: true, err: errors.New("secret upstream diagnostic")}
	dependencies := testDependencies(catalogStub{}, authStub{})
	dependencies.CDEK = stub
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/delivery/cdek?action=cities&city=Рязань", nil)
	response := httptest.NewRecorder()

	NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)

	if response.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadGateway)
	}
	if strings.Contains(response.Body.String(), "secret upstream diagnostic") {
		t.Fatalf("provider error leaked to customer: %s", response.Body)
	}
}

func (stub *cdekStub) CalculatePVZ(
	_ context.Context,
	_ int,
	box integration.Parcel,
) ([]integration.CDEKQuote, error) {
	stub.called = true
	stub.box = box
	price := stub.price
	if price == 0 {
		price = 450
	}
	return []integration.CDEKQuote{{TariffCode: 136, Price: price}}, nil
}

func (stub *cdekStub) CalculateCourierPackages(ctx context.Context, cityCode int, shipmentPoint string, boxes []integration.Parcel) ([]integration.CDEKQuote, error) {
	stub.shipmentPoint = shipmentPoint
	quotes, err := stub.CalculatePVZ(ctx, cityCode, boxes[0])
	quotes[0].TariffCode = 137
	return quotes, err
}

// The checkout asks this before drawing the delivery options, so it can hide
// pick-up points instead of letting someone choose a method that cannot be
// completed — which is exactly what happened when the keys went missing.
func TestCDEKStatusReportsWhetherKeysAreConfigured(t *testing.T) {
	t.Parallel()

	for _, configured := range []bool{true, false} {
		dependencies := testDependencies(catalogStub{}, authStub{})
		dependencies.CDEK = &cdekStub{configured: configured}
		request := httptest.NewRequest(http.MethodGet, "/api/v1/delivery/cdek?action=status", nil)
		response := httptest.NewRecorder()

		NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}
		want := `"available":true`
		if !configured {
			want = `"available":false`
		}
		if !strings.Contains(response.Body.String(), want) {
			t.Fatalf("body = %s, want %s", response.Body, want)
		}
	}
}

type courierSettingsStub struct {
	seasonalSettingsStub
	shipmentPoint string
}

func (stub courierSettingsStub) All() map[string]string {
	return map[string]string{settings.CDEKSenderOffice: stub.shipmentPoint}
}

func TestCDEKCourierQuoteChecksSenderOffice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, shipmentPoint string
		wantStatus          int
		wantAvailable       bool
	}{
		{name: "disabled", wantStatus: http.StatusServiceUnavailable},
		{name: "enabled", shipmentPoint: "RZN26", wantStatus: http.StatusOK, wantAvailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &cdekStub{configured: true}
			deps := testDependencies(catalogStub{}, authStub{})
			deps.CDEK = stub
			deps.Settings = &courierSettingsStub{shipmentPoint: tc.shipmentPoint}
			deps.Packages = packageStub{"plant": {LengthCM: 40, WidthCM: 20, HeightCM: 20, WeightGrams: 800, PriceMinor: 100000}}
			router := NewRouter(discardLogger(), deps)

			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/delivery/cdek?action=status", nil))
			var availability map[string]bool
			if err := json.Unmarshal(response.Body.Bytes(), &availability); err != nil {
				t.Fatal(err)
			}
			if !availability["available"] || availability["courierAvailable"] != tc.wantAvailable {
				t.Fatalf("unexpected CDEK availability: %v", availability)
			}

			response = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek",
				strings.NewReader(`{"cityCode":44,"mode":"courier","items":[{"id":"plant","quantity":1}]}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, req)
			if response.Code != tc.wantStatus || stub.called != tc.wantAvailable || stub.shipmentPoint != tc.shipmentPoint {
				t.Fatalf("courier quote status=%d point=%q called=%v: %s", response.Code, stub.shipmentPoint, stub.called, response.Body)
			}
			if tc.wantAvailable && !strings.Contains(response.Body.String(), `"tariffCode":137`) {
				t.Fatalf("courier tariff missing: %s", response.Body)
			}
		})
	}
}

func TestCDEKRefusesWorkWithoutKeys(t *testing.T) {
	t.Parallel()

	stub := &cdekStub{configured: false}
	dependencies := testDependencies(catalogStub{}, authStub{})
	dependencies.CDEK = stub

	for _, target := range []string{
		"/api/v1/delivery/cdek?action=cities&city=Рязань",
		"/api/v1/delivery/cdek?action=offices&cityCode=44",
	} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)
		if response.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want %d", target, response.Code, http.StatusServiceUnavailable)
		}
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek",
		strings.NewReader(`{"cityCode":44,"items":[{"id":"ficus","quantity":1}]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("расчёт: status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}

	if stub.called {
		t.Fatal("СДЭК не должен вызываться без ключей")
	}
}

// The price follows the box, and the box follows the products in the cart.
// Quoting every order at one hardcoded size was charging Ryazan-to-Moscow
// customers over 1300 roubles for a parcel that costs a third of that.
func TestCDEKQuoteUsesTheBoxOfTheProductsInTheCart(t *testing.T) {
	t.Parallel()

	stub := &cdekStub{configured: true}
	dependencies := testDependencies(catalogStub{}, authStub{})
	dependencies.CDEK = stub
	dependencies.Packages = packageStub{
		"pineapple": {LengthCM: 40, WidthCM: 20, HeightCM: 20, WeightGrams: 1200, PriceMinor: 100000},
		"monstera":  {LengthCM: 60, WidthCM: 20, HeightCM: 20, WeightGrams: 2300, PriceMinor: 200000},
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek", strings.NewReader(
		`{"cityCode":44,"items":[{"id":"pineapple","quantity":1},{"id":"monstera","quantity":1}]}`,
	))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	want := integration.Parcel{LengthCM: 60, WidthCM: 40, HeightCM: 20, WeightGrams: 3500}
	if stub.box != want {
		t.Fatalf("box = %+v, want %+v", stub.box, want)
	}
	if !strings.Contains(response.Body.String(), `"quotes"`) {
		t.Fatalf("ответ без списка тарифов: %s", response.Body)
	}
}

type packageStub map[string]catalog.PackageSize

func (stub packageStub) PackageSizes(
	_ context.Context,
	slugs []string,
) (map[string]catalog.PackageSize, error) {
	sizes := make(map[string]catalog.PackageSize, len(slugs))
	for _, slug := range slugs {
		if size, found := stub[slug]; found {
			sizes[slug] = size
		}
	}
	return sizes, nil
}

// A plant nobody has measured yet must not produce a made-up price. The
// order still goes through — the manager works the cost out and calls back.
func TestCDEKAsksTheManagerWhenABoxIsMissing(t *testing.T) {
	t.Parallel()

	stub := &cdekStub{configured: true}
	dependencies := testDependencies(catalogStub{}, authStub{})
	dependencies.CDEK = stub
	dependencies.Packages = packageStub{
		"monstera": {LengthCM: 60, WidthCM: 20, HeightCM: 20, WeightGrams: 2300, PriceMinor: 200000},
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek", strings.NewReader(
		`{"cityCode":44,"items":[{"id":"monstera","quantity":1},{"id":"unmeasured","quantity":1}]}`,
	))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if !strings.Contains(response.Body.String(), `"pending":true`) {
		t.Fatalf("ожидали расчёт менеджером, получили: %s", response.Body)
	}
	if stub.called {
		t.Fatal("СДЭК не нужно спрашивать про коробку, которой нет")
	}
}

// Three of the same plant travel as three boxes standing side by side, not
// as one. Quoting them as a single box would undercharge every repeat order.
func TestCDEKQuoteCountsEachCopyOfTheSamePlant(t *testing.T) {
	t.Parallel()

	stub := &cdekStub{configured: true}
	dependencies := testDependencies(catalogStub{}, authStub{})
	dependencies.CDEK = stub
	dependencies.Packages = packageStub{
		"pineapple": {LengthCM: 40, WidthCM: 20, HeightCM: 20, WeightGrams: 1200, PriceMinor: 100000},
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek", strings.NewReader(
		`{"cityCode":44,"items":[{"id":"pineapple","quantity":3}]}`,
	))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	want := integration.Parcel{LengthCM: 40, WidthCM: 60, HeightCM: 20, WeightGrams: 3600}
	if stub.box != want {
		t.Fatalf("box = %+v, want %+v", stub.box, want)
	}
}

func TestCDEKQuoteIncludesServerPricedDeclaredValue(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		discount, quantity, want int
	}{
		{"guest", 0, 1, 548}, {"quantity", 0, 2, 581}, {"discount", 1000, 1, 545},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authentication := &recordingAuthService{user: &auth.User{ID: 1, RetailDiscountBPS: tc.discount}}
			dependencies := testDependencies(catalogStub{}, authentication)
			dependencies.CDEK = &cdekStub{configured: true, price: 515}
			dependencies.Packages = packageStub{"bonsai": {LengthCM: 20, WidthCM: 20, HeightCM: 40, WeightGrams: 800, PriceMinor: 435000}}
			body := fmt.Sprintf(`{"cityCode":44,"items":[{"id":"bonsai","quantity":%d}]}`, tc.quantity)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/delivery/cdek", strings.NewReader(body))
			if tc.discount > 0 {
				request.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "session"})
			}
			response := httptest.NewRecorder()
			NewRouter(discardLogger(), dependencies).ServeHTTP(response, request)
			var result struct {
				Quote  integration.CDEKQuote
				Quotes []integration.CDEKQuote
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Quote.Price != tc.want || len(result.Quotes) != 1 || result.Quotes[0].Price != tc.want {
				t.Fatalf("got %s; want %d", response.Body, tc.want)
			}
		})
	}
}
