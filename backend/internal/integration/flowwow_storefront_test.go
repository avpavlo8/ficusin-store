package integration

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestFlowwowStorefrontGalleryPublicEvidence(t *testing.T) {
	const home = "https://flowwow.com/plants-flowers/test-slug/"
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/19/cover.jpg"
	const detail = "https://content2.flowwow-images.com/data/flowers/1000x1000/07/detail.jpg"
	const head = `<html><head><link rel="canonical" href="` + home + `"><meta property="og:url" content="` + home + `"><meta property="og:title" content="Аглаонема Сильвер Бей — купить в Рязани"><meta property="og:image" content="` + cover + `">`
	const linked = `<script type="application/ld+json">{"@graph":[{"@type":"Product","name":"Аглаонема Сильвер Бей","url":"` + home + `","image":["` + cover + `",{"@type":"ImageObject","url":"` + detail + `"}]}]}</script>`
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"social preview", head + "</head>", []string{cover}},
		{"identified product", head + linked + "</head>", []string{cover, detail}},
		{"structured only", "<html><head>" + linked + "</head>", []string{cover, detail}},
		{"wrong canonical", strings.Replace(head, "test-slug", "other-item", 1) + "</head>", nil},
		{"wrong product name", strings.Replace(head, "Аглаонема", "Кактус", 1) + "</head>", nil},
		{"outside CDN", strings.Replace(head, "content2.flowwow-images.com", "images.example.com", 1) + "</head>", nil},
		{"contradictory structured cover", head + strings.Replace(linked, cover, "https://content2.flowwow-images.com/data/flowers/1000x1000/19/other.jpg", 1) + "</head>", nil},
		{"challenge", head + "<title>Just a moment...</title></head>", nil},
		{"challenge form", head + `</head><body><form action="/captcha/check"></form></body>`, nil},
		{"unfinished metadata", head, nil},
		{"wrong page type", head + `<meta property="og:type" content="article"></head>`, nil},
		{"conflicting names", head + `<meta property="og:title" content="Другой товар"></head>`, nil},
		{"unidentified gallery", `<html><head><meta property="og:image" content="` + cover + `"></head></html>`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewFlowwowClient("private-token", "123")
			count := 0
			c.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				count++
				if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" || req.URL.RawQuery != "" || req.Method != "GET" {
					t.Fatalf("unexpected public request: %v %v", req.URL, req.Header)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			got := c.storefrontGallery(t.Context(), &FlowwowProduct{Name: "Аглаонема Сильвер Бей", URL: home})
			if count != 1 || !slices.Equal(got, tc.want) {
				t.Fatalf("requests=%d, got=%v want=%v", count, got, tc.want)
			}
		})
	}
}

func TestFlowwowStorefrontRestrictedTransport(t *testing.T) {
	const cover = "https://content2.flowwow-images.com/data/flowers/1000x1000/11/test.jpg"
	const final = "https://flowwow.com/plants-flowers/test-slug/"
	const body = `<html><head><link rel=canonical href="` + final + `"><meta property="og:title" content="Тест"><meta property="og:image" content="` + cover + `"></head></html>`
	for _, tc := range []struct {
		name, start, next string
		status, requests  int
		want              string
	}{
		{"bare slug and canonical redirect", "test-slug", final, 200, 2, cover},
		{"direct relative path", "/plants-flowers/test-slug/", "", 200, 1, cover},
		{"third party redirect", "test-slug", "https://evil.example/plants-flowers/test-slug/", 200, 1, ""},
		{"other product redirect", "test-slug", "https://flowwow.com/plants-flowers/other-item/", 200, 1, ""},
		{"challenge redirect", "test-slug", "https://flowwow.com/captcha/test-slug/", 200, 1, ""},
		{"loop", "test-slug", "https://flowwow.com/flowers/test-slug/", 200, 3, ""},
		{"403", final, "", 403, 1, ""},
		{"foreign host", "https://example.com/flowers/test-slug/", "", 200, 0, ""},
		{"protocol relative", "//example.com/test-slug", "", 200, 0, ""},
		{"credentials", "https://u@flowwow.com/flowers/test-slug/", "", 200, 0, ""},
		{"oversize", final, "", 200, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewFlowwowClient("private", "7")
			requests := 0
			c.storefrontClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.Host != "flowwow.com" {
					t.Fatal(req.URL)
				}
				resp := &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}
				if tc.next != "" && (requests == 1 || tc.name == "loop") {
					resp.StatusCode = 302
					resp.Header.Set("Location", tc.next)
				}
				if tc.name == "oversize" {
					resp.ContentLength = flowwowPageLimit + 1
				}
				return resp, nil
			})}
			var got string
			if images := c.storefrontGallery(t.Context(), &FlowwowProduct{Name: "Тест", URL: tc.start}); len(images) > 0 {
				got = images[0]
			}
			if got != tc.want || requests != tc.requests {
				t.Fatalf("got=%q requests=%d", got, requests)
			}
		})
	}
}
