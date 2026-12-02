package integration

import (
	"net/http"
	"testing"
)

// The external service test observes the actual Seller API transport while
// keeping every request on the in-process emulator.
func NewFlowwowInventoryWireProbe(t *testing.T) *FlowwowClient {
	t.Helper()
	c := NewMockFlowwowClient()
	mock := c.client.Transport
	c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/apiseller/products", "/apiseller/stocks/put", "/apiseller/products/hide", "/apiseller/products/unhide":
			return mock.RoundTrip(r)
		default:
			t.Fatalf("inventory worker attempted unexpected API request %s %s", r.Method, r.URL.Path)
			return nil, nil
		}
	})
	return c
}
