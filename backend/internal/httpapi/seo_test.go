package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
)

type sitemapCatalogStub struct {
	products   []catalog.Product
	categories []catalog.Category
	err        error
}

func (stub sitemapCatalogStub) ListAvailable(context.Context) ([]catalog.Product, error) {
	return stub.products, stub.err
}
func (stub sitemapCatalogStub) ListCategories(context.Context) ([]catalog.Category, error) {
	return stub.categories, stub.err
}

type sitemapCollectionsStub struct {
	items []catalog.Collection
	err   error
}

func (stub sitemapCollectionsStub) ListCollections(context.Context) ([]catalog.Collection, error) {
	return stub.items, stub.err
}

func TestKnownAppRoutes(t *testing.T) {
	for _, path := range []string{"/", "/chat", "/certificates", "/discounts", "/cart", "/checkout", "/contacts", "/account/reviews", "/favorites", "/offer", "/product/monstera", "/account/orders/0001-15", "/catalog/ficus", "/collections/easy"} {
		if !knownAppRoute(path) {
			t.Errorf("%s — настоящий адрес магазина, а считается выдуманным", path)
		}
	}
	for _, path := range []string{"/nope", "/wp-admin", "/robots.txt.bak", "/product"} {
		if knownAppRoute(path) {
			t.Errorf("%s — выдуманный адрес, а считается настоящим", path)
		}
	}
}

func TestRouteMetaIndexesStorefrontAndHidesCheckout(t *testing.T) {
	shell := []byte(`<html><head><title>shop</title><meta name="description" content="shop"></head></html>`)
	home := string(withRouteMeta("https://ficusin.ru", "/", shell))
	for _, want := range []string{`rel="canonical" href="https://ficusin.ru/"`, `rel="preload" as="image" fetchpriority="high" href="/assets/redesign/home-hero-4k.webp"`, `"@type":"Store"`, `"@type":"WebSite"`, `https://vk.ru/ficusin`, `property="og:type" content="website"`, `"logo":"https://ficusin.ru/assets/brand/graphite-v1/wordmark-graphite.png"`, `property="og:image" content="https://ficusin.ru/assets/brand/graphite-v1/og.png"`, `property="og:image:width" content="1200"`, `property="og:image:height" content="630"`} {
		if !strings.Contains(home, want) {
			t.Errorf("home meta does not contain %q", want)
		}
	}
	checkout := string(withRouteMeta("https://ficusin.ru", "/checkout", shell))
	if !strings.Contains(checkout, `name="robots" content="noindex,nofollow"`) {
		t.Fatalf("checkout is indexable: %s", checkout)
	}
}

func TestHolidayStoreHoursInStructuredData(t *testing.T) {
	shell := []byte(`<html><head><title>shop</title></head></html>`)
	home := string(withRouteMeta("https://ficusin.ru", "/", shell))
	_, script, found := strings.Cut(home, `<script type="application/ld+json">`)
	if !found {
		t.Fatal("home has no structured data")
	}
	data, _, _ := strings.Cut(script, "</script>")
	type openingHours struct {
		Opens        string `json:"opens"`
		Closes       string `json:"closes"`
		ValidFrom    string `json:"validFrom"`
		ValidThrough string `json:"validThrough"`
	}
	var structured struct {
		Graph []struct {
			Type    string         `json:"@type"`
			Regular []openingHours `json:"openingHoursSpecification"`
			Special []openingHours `json:"specialOpeningHoursSpecification"`
		} `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(data), &structured); err != nil {
		t.Fatal(err)
	}
	for _, entry := range structured.Graph {
		if entry.Type != "Store" {
			continue
		}
		if len(entry.Regular) != 1 || entry.Regular[0] != (openingHours{Opens: "08:00", Closes: "20:00"}) {
			t.Fatalf("unexpected regular hours: %+v", entry.Regular)
		}
		if len(entry.Special) != 2 || entry.Special[0] != (openingHours{Opens: "08:00", Closes: "16:00", ValidFrom: "2026-12-31", ValidThrough: "2026-12-31"}) || entry.Special[1] != (openingHours{Opens: "00:00", Closes: "00:00", ValidFrom: "2027-01-01", ValidThrough: "2027-01-03"}) {
			t.Fatalf("unexpected holiday hours: %+v", entry.Special)
		}
		return
	}
	t.Fatal("home has no Store entry")
}

func TestSPAFallbackServesDirectCartURL(t *testing.T) {
	staticDir := t.TempDir()
	const shell = "<!doctype html><title>shop</title><div id=\"root\"></div>"
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte(shell), 0o600); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "/cart", nil)
	response := httptest.NewRecorder()
	spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, nil, nil, nil, nil, "https://ficusin.ru").ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET /cart status = %d, want 200", response.Code)
	}
	if !strings.Contains(response.Body.String(), `id="root"`) {
		t.Fatalf("GET /cart did not return the SPA shell: %q", response.Body.String())
	}
}

func TestSPAFallbackRedirectsLegacyCartBeforeRendering(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte(`<html><head></head><body></body></html>`), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, nil, nil, nil, nil, "https://ficusin.ru")
	for _, tc := range []struct {
		name, path, location string
		status               int
	}{
		{"cart", "/?cart=1", "/cart", http.StatusMovedPermanently},
		{"payment return", "/?paid=123&cart=1", "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != tc.status || response.Header().Get("Location") != tc.location {
				t.Fatalf("status=%d location=%q, want %d %q", response.Code, response.Header().Get("Location"), tc.status, tc.location)
			}
		})
	}
}

func sitemapBody(t *testing.T, repository sitemapCatalog, collections sitemapCollections) string {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	request := httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	request.Host = "ficusin.ru"
	request.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	sitemapHandler(logger, repository, collections, "https://ficusin.ru").ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("ожидали 200, получили %d", response.Code)
	}
	return response.Body.String()
}

func TestSitemapListsProducts(t *testing.T) {
	categoryID := int64(7)
	body := sitemapBody(t, sitemapCatalogStub{products: []catalog.Product{{ID: "monstera-d12", CategoryID: &categoryID}}, categories: []catalog.Category{{ID: 7, Name: "Фикусы", Slug: "ficus"}}}, sitemapCollectionsStub{items: []catalog.Collection{{Slug: "easy", Title: "Неприхотливые", Count: 3}}})
	for _, want := range []string{"https://ficusin.ru/", "https://ficusin.ru/product/monstera-d12", "https://ficusin.ru/catalog/ficus", "https://ficusin.ru/collections/easy", "urlset"} {
		if !strings.Contains(body, want) {
			t.Errorf("в карте сайта нет %q", want)
		}
	}
}

// Молчащая база не должна оставлять поисковик без карты: статические страницы
// магазина существуют независимо от каталога.
func TestSitemapSurvivesCatalogFailure(t *testing.T) {
	body := sitemapBody(t, sitemapCatalogStub{err: errors.New("база недоступна")}, nil)
	if !strings.Contains(body, "https://ficusin.ru/offer") {
		t.Error("статические страницы пропали вместе с каталогом")
	}
}

func TestLandingMetaUsesRealCategoryAndRejectsUnknownSlug(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := []byte(`<html><head><title>shop</title><meta name="description" content="shop"></head></html>`)
	page, status := withLandingMeta(context.Background(), logger, sitemapCatalogStub{categories: []catalog.Category{{ID: 1, Name: "Фикусы", Slug: "ficus"}}}, nil, "https://ficusin.ru", "/catalog/ficus", shell)
	if status != http.StatusOK {
		t.Fatal("категория не найдена")
	}
	for _, want := range []string{"Фикусы — купить", `rel="canonical" href="https://ficusin.ru/catalog/ficus"`, `"@type":"CollectionPage"`, `"@type":"BreadcrumbList"`, `property="og:image" content="https://ficusin.ru/assets/brand/graphite-v1/og.png"`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("нет %q", want)
		}
	}
	if _, status = withLandingMeta(context.Background(), logger, sitemapCatalogStub{}, nil, "https://ficusin.ru", "/catalog/nope", shell); status != http.StatusNotFound {
		t.Fatal("несуществующая категория индексируется")
	}
}

func TestCollectionShareImageUsesCoverBeforeBrandFallback(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := []byte(`<html><head><title>shop</title></head></html>`)
	for _, cover := range []string{"/images/collection.jpg", "https://images.example.test/collection.jpg", ""} {
		page, status := withLandingMeta(context.Background(), logger, nil, sitemapCollectionsStub{items: []catalog.Collection{{Slug: "easy", Title: "Неприхотливые", CoverURL: cover}}}, "https://ficusin.ru", "/collections/easy", shell)
		if status != http.StatusOK {
			t.Fatal("collection not found")
		}
		want := "https://ficusin.ru/assets/brand/graphite-v1/og.png"
		if cover != "" {
			want = absoluteFeedURL("https://ficusin.ru", cover)
		}
		body := string(page)
		if !strings.Contains(body, `property="og:image" content="`+want+`"`) || strings.Count(body, `property="og:image"`) != 1 {
			t.Errorf("cover %q: missing or duplicate share image: %s", cover, body)
		}
		if cover != "" && strings.Contains(body, brandShareImagePath) {
			t.Errorf("collection cover was mixed with brand fallback: %s", body)
		}
	}
}

type productMetaStub struct {
	detail catalog.ProductDetail
	err    error
}

func (stub productMetaStub) DetailBySlug(context.Context, string) (catalog.ProductDetail, error) {
	return stub.detail, stub.err
}

func TestProductMetaFillsTitleAndSchema(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := []byte(`<html><head><title>Фикусин</title><meta name="description" content="магазин"></head><body></body></html>`)
	pageBytes, canonicalSlug, err := withProductMeta(
		context.Background(), logger,
		productMetaStub{detail: catalog.ProductDetail{
			Name:     "Монстера Делициоза",
			Latin:    "Monstera deliciosa",
			Images:   []string{"/assets/product-photo-pending-graphite-v1.svg", "https://example.test/monstera.jpg"},
			Variants: []catalog.Variant{{Price: 1290, Stock: 3, Images: []string{"/assets/product-photo-pending-graphite-v1.svg", "/images/monstera-d12.jpg"}}},
			Rating:   4.8, ReviewsCount: 12,
			Cover:    "https://example.test/cover.jpg?a=1&b=2",
			Reviews:  []catalog.Review{{Author: "Анна", Rating: 5, Text: "Отличное растение", Date: "2026-12-01"}, {Rating: 8, Author: "Invalid", Text: "bad"}},
			Passport: catalog.PlantPassport{FAQ: []catalog.FAQItem{{Question: "Когда пересаживать?", Answer: "Весной."}}},
		}},
		"https://ficusin.ru", "monstera", shell,
	)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalSlug == "" {
		t.Fatal("товар не найден")
	}
	page := string(pageBytes)
	for _, want := range []string{
		"<title>Монстера Делициоза",
		`"@type":"Product"`,
		`"price":"1290.00"`,
		"schema.org/InStock",
		`rel="canonical" href="https://ficusin.ru/product/monstera"`,
		`property="og:url" content="https://ficusin.ru/product/monstera"`,
		`property="og:image" content="https://example.test/monstera.jpg"`,
		`"image":"https://ficusin.ru/images/monstera-d12.jpg"`,
		`"@type":"AggregateRating"`,
		`"reviewCount":12`,
		`"reviewBody":"Отличное растение"`, `"datePublished":"2026-12-01"`, `"ratingValue":5`,
		`property="og:image:alt" content="Монстера Делициоза"`,
		`rel="preload" as="image" fetchpriority="high" href="https://example.test/cover.jpg?a=1&amp;b=2"`,
		`"@type":"FAQPage"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("в странице нет %q", want)
		}
	}
	if strings.Count(page, `property="og:image"`) != 1 || strings.Contains(page, brandShareImagePath) {
		t.Fatal("product photo was mixed with brand fallback")
	}
}

func TestProductShareImageFallsBackWithoutPretendingLogoIsProductPhoto(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := []byte(`<html><head><title>shop</title></head></html>`)
	for _, images := range [][]string{nil, {" "}, {"/assets/hero-monstera.webp"}, {"/assets/product-photo-pending.svg"}, {"/assets/product-photo-pending-logo-v1.svg"}, {"/assets/product-photo-pending-graphite-v1.svg"}, {"https://ficusin.ru/assets/product-photo-pending-graphite-v1.svg?v=1"}} {
		detail := catalog.ProductDetail{ID: "42", Name: "Монстера", Images: images, Variants: []catalog.Variant{{Price: 1290, Images: images}}}
		page, _, err := withProductMeta(context.Background(), logger, productMetaStub{detail: detail}, "https://ficusin.ru", "42", shell)
		if err != nil {
			t.Fatal(err)
		}
		body := string(page)
		if !strings.Contains(body, `property="og:image" content="https://ficusin.ru/assets/brand/graphite-v1/og.png"`) {
			t.Errorf("images %v: product without photo has no share image: %s", images, body)
		}
		if strings.Contains(body, `rel="preload"`) || strings.Contains(body, `"image":`) {
			t.Errorf("images %v: placeholder was put into Product or Offer schema as a photo: %s", images, body)
		}
	}
}

// Устаревшая ссылка должна дать обработчику возможность вернуть настоящий
// HTTP 404, а не индексируемый soft 404.
func TestProductMetaLeavesShellWhenMissing(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	shell := []byte("<html><head><title>Фикусин</title></head></html>")
	page, canonicalSlug, err := withProductMeta(
		context.Background(), logger,
		productMetaStub{err: catalog.ErrNotFound},
		"https://ficusin.ru", "нет-такого", shell,
	)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalSlug != "" {
		t.Fatal("несуществующий товар найден")
	}
	if string(page) != string(shell) {
		t.Fatalf("оболочку изменили: %s", page)
	}
}

func TestProductHTMLIsAvailableWithoutJavaScriptAndEscapesCatalogueText(t *testing.T) {
	detail := catalog.ProductDetail{ID: "33", Name: "Антуриум", CatalogSection: "plants",
		Description: `Описание </script><script>alert("x")</script>`, CareInstructions: "Общий уход",
		Variants: []catalog.Variant{{SKU: "33-large", Price: 1290, Stock: 3}},
		Passport: catalog.PlantPassport{Lighting: "Яркий рассеянный свет", Watering: "Полив после подсыхания", Pests: "Проверяйте листья",
			FAQ: []catalog.FAQItem{{Question: "Как поливать?", Answer: "Без застоя воды"}}},
		ImportantWarnings: []string{"Беречь от животных"}, Reviews: []catalog.Review{{Author: "Покупатель", Text: `Отзыв <img src=x onerror=alert(1)>`}},
	}
	shell := []byte(`<html><head><title>shop</title></head><body><div id="root"></div></body></html>`)
	page, _, err := withProductMeta(context.Background(), slog.Default(), productMetaStub{detail: detail}, "https://ficusin.ru", "33", shell)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.SplitN(string(page), "</head>", 2)[1]
	for _, want := range []string{`data-product-html`, "Антуриум", "Общий уход", "Яркий рассеянный свет", "Полив после подсыхания", "Проверяйте листья", "Как поливать?", "Без застоя воды", "Беречь от животных", "Покупатель", "Отзыв &lt;img", "Описание &lt;/script&gt;&lt;script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("initial body is missing %q", want)
		}
	}
	for _, forbidden := range []string{"<script>", "<img", "hidden", "<noscript"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("unsafe or hidden initial body: %q", forbidden)
		}
	}
	_, script, found := strings.Cut(string(page), `<script id="initial-product" type="application/json">`)
	if !found || strings.Contains(string(page), `<script>alert("x")</script>`) {
		t.Fatal("expected an inert, safely embedded product payload")
	}
	data, _, _ := strings.Cut(script, "</script>")
	var initial catalog.ProductDetail
	if err := json.Unmarshal([]byte(data), &initial); err != nil {
		t.Fatalf("decode initial product: %v", err)
	}
	if initial.ID != detail.ID || initial.Description != detail.Description || len(initial.Variants) != 1 || initial.Variants[0].SKU != "33-large" || initial.Variants[0].Stock != 3 {
		t.Fatalf("initial product does not match the catalogue detail: %+v", initial)
	}
}

func TestSPAFallbackRedirectsResolvedLegacyProduct(t *testing.T) {
	staticDir := t.TempDir()
	shell := `<html><head><title>Фикусин</title><meta name="description" content="магазин"></head><body></body></html>`
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte(shell), 0o600); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "https://ficusin.ru/product/saby-1107?sku=25", nil)
	response := httptest.NewRecorder()
	spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, productMetaStub{detail: catalog.ProductDetail{ID: "5", Name: "Аглаонема"}}, nil, nil, nil, "https://ficusin.ru").ServeHTTP(response, request)
	if response.Code != http.StatusMovedPermanently || response.Header().Get("Location") != "https://ficusin.ru/product/5?sku=25" {
		t.Fatalf("status=%d location=%q", response.Code, response.Header().Get("Location"))
	}
}

func TestSPAFallbackRedirectsConsolidatedPlantCategory(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html><head></head><body></body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	for old, newSlug := range map[string]string{"limetta": "citrus", "venus-flytrap": "carnivorous-plants", "paml": "soil"} {
		request := httptest.NewRequest(http.MethodGet, "https://ficusin.ru/catalog/"+old+"?sort=price", nil)
		response := httptest.NewRecorder()
		categories := sitemapCatalogStub{categories: []catalog.Category{{Name: newSlug, Slug: newSlug}}}
		spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, nil, categories, nil, nil, "https://ficusin.ru").ServeHTTP(response, request)
		want := "https://ficusin.ru/catalog/" + newSlug + "?sort=price"
		if response.Code != http.StatusMovedPermanently || response.Header().Get("Location") != want {
			t.Errorf("old=%s status=%d location=%q want=%q", old, response.Code, response.Header().Get("Location"), want)
		}
	}
}

func TestSPAFallbackDoesNotRedirectToMissingCategoryOrReportTemporaryFailureAs404(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte(`<html><head></head><body></body></html>`), 0o600); err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("каталог временно недоступен")
	for _, tc := range []struct {
		name, path  string
		categories  sitemapCatalogStub
		collections sitemapCollectionsStub
		status      int
	}{
		{name: "retired target", path: "/catalog/paml", status: http.StatusNotFound},
		{name: "category lookup outage", path: "/catalog/ficus", categories: sitemapCatalogStub{err: unavailable}, status: http.StatusServiceUnavailable},
		{name: "alias lookup outage", path: "/catalog/limetta", categories: sitemapCatalogStub{err: unavailable}, status: http.StatusServiceUnavailable},
		{name: "collection lookup outage", path: "/collections/easy", collections: sitemapCollectionsStub{err: unavailable}, status: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler := spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, nil, tc.categories, tc.collections, nil, "https://ficusin.ru")
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != tc.status || response.Header().Get("Location") != "" {
				t.Fatalf("status=%d location=%q, want %d without a redirect", response.Code, response.Header().Get("Location"), tc.status)
			}
		})
	}
}

func TestSPAFallbackReturns404AndNoIndexForMissingProduct(t *testing.T) {
	staticDir := t.TempDir()
	shell := `<html><head><title>Фикусин</title><meta name="description" content="магазин"></head><body><div id="root"></div></body></html>`
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte(shell), 0o600); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "https://ficusin.ru/product/missing", nil)
	response := httptest.NewRecorder()
	spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, productMetaStub{err: catalog.ErrNotFound}, nil, nil, nil, "https://ficusin.ru").ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), `name="robots" content="noindex,nofollow"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRouteMetaReplacesMultilineProductionDescription(t *testing.T) {
	shell := []byte(`<html><head><title>shop</title><meta
  name="description"
  content="общая страница"
/></head></html>`)
	page := string(withRouteMeta("https://ficusin.ru", "/contacts", shell))
	if strings.Contains(page, "общая страница") || !strings.Contains(page, "Магазин комнатных растений") {
		t.Fatalf("description не заменён: %s", page)
	}
}

func TestRouteMetaReplacesDescriptionInRealFrontendShell(t *testing.T) {
	shell, err := os.ReadFile("../../../frontend/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(withRouteMeta("https://ficusin.ru", "/contacts", shell))
	if strings.Contains(page, "Комнатные растения с доставкой по Рязани и России") || !strings.Contains(page, "Магазин комнатных растений") {
		t.Fatalf("production description не заменён: %s", page)
	}
}

func TestCanonicalHostRedirect(t *testing.T) {
	next := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) { response.WriteHeader(http.StatusNoContent) })
	handler := canonicalHostRedirect("https://ficusin.ru", next)
	request := httptest.NewRequest(http.MethodGet, "https://www.ficusin.ru/catalog?x=1", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusPermanentRedirect || response.Header().Get("Location") != "https://ficusin.ru/catalog?x=1" {
		t.Fatalf("redirect status=%d location=%q", response.Code, response.Header().Get("Location"))
	}
}

func TestProductSlugFromPath(t *testing.T) {
	if got := productSlug("/product/monstera-d12"); got != "monstera-d12" {
		t.Errorf("ожидали monstera-d12, получили %q", got)
	}
	for _, path := range []string{"/", "/product/", "/product/a/b", "/favorites"} {
		if got := productSlug(path); got != "" {
			t.Errorf("%s не карточка товара, а вернулось %q", path, got)
		}
	}
}

// Счётчик — единственный чужой скрипт на страницах магазина, поэтому его
// вставка проверяется отдельно: пустая настройка не должна ничего добавлять,
// а мусор в поле не должен превращаться в исполняемый код.
func TestAnalyticsCounterIsInjectedOnlyWhenConfigured(t *testing.T) {
	shell := []byte("<html><head><title>Фикусин</title></head><body></body></html>")

	for _, bad := range []string{"", "   ", "not-a-number", "123", `12345";alert(1);ym(`} {
		if got := string(withAnalytics(shell, bad)); got != string(shell) {
			t.Errorf("настройка %q не должна менять страницу, получили: %s", bad, got)
		}
		if script := analyticsScript(bad); script != "" {
			t.Errorf("загрузчик собрался на негодном номере %q: %s", bad, script)
		}
	}

	page := string(withAnalytics(shell, " 98765432 "))
	if strings.Contains(page, "mc.yandex.ru") || strings.Contains(page, `src="/analytics.js"`) {
		t.Fatal("analytics must wait for consent")
	}
	for _, want := range []string{`<meta name="ficusin-analytics" content="/analytics.js">`} {
		if !strings.Contains(page, want) {
			t.Errorf("на странице нет %q", want)
		}
	}
	// Встроенного кода на странице быть не должно: политика безопасности
	// запрещает inline-скрипты, и ровно на этом счётчик молча не работал.
	if strings.Contains(page, "<script>(") || strings.Contains(page, "ym(") {
		t.Error("счётчик снова встроен в страницу — браузер отклонит его по CSP")
	}
	if !strings.Contains(page, "</head>") {
		t.Error("счётчик испортил разметку: пропал </head>")
	}

	loader := analyticsScript(" 98765432 ")
	// Счётчик обязан создаваться явно: подхвата заглушки из внешнего файла не
	// происходит, tag.js её не забирает, и именно поэтому отчёты были пустыми.
	for _, want := range []string{"mc.yandex.ru/metrika/tag.js", "id=98765432", "Ya.Metrika2", "counter.hit(", "dataLayer"} {
		if !strings.Contains(loader, want) {
			t.Errorf("в загрузчике нет %q", want)
		}
	}
}

func TestCareArticlesDirectRoutesMetadataAndSitemap(t *testing.T) {
	staticDir := t.TempDir()
	shell := []byte(`<html><head><title>shop</title><meta name="description" content="shop"></head><body><div id="root"></div></body></html>`)
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), shell, 0o600); err != nil {
		t.Fatal(err)
	}
	handler := spaFallback(slog.Default(), http.NotFoundHandler(), staticDir, nil, nil, nil, nil, nil, nil, "https://ficusin.ru")
	sitemap := sitemapBody(t, sitemapCatalogStub{}, nil)
	for _, slug := range []string{"mealybug", "spider-mite", "yellow-leaves", "root-problems"} {
		path := "/care/" + slug
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?plant=33", nil))
		body := response.Body.String()
		if response.Code != http.StatusOK {
			t.Errorf("%s returned %d", path, response.Code)
		}
		if !strings.Contains(body, `rel="canonical" href="https://ficusin.ru`+path+`"`) || !strings.Contains(body, `"@type":"Article"`) || strings.Contains(body, `noindex`) {
			t.Errorf("article metadata missing: %s", body)
		}
		if !strings.Contains(sitemap, "https://ficusin.ru"+path) {
			t.Errorf("article absent from sitemap: %s", path)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/care/nonexistent", nil))
	if response.Code != http.StatusNotFound {
		t.Errorf("unknown article returned %d", response.Code)
	}
}

func TestProductMetaPreservesLiteralDollarAndEscapesHTML(t *testing.T) {
	shell := []byte(`<html><head><title>shop</title><meta name="description" content="shop"></head></html>`)
	page, _, err := withProductMeta(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), productMetaStub{detail: catalog.ProductDetail{Name: `Фикус $1 ${name} & <редкий>`, Variants: []catalog.Variant{{Price: 123, Stock: 1}}}}, "https://ficusin.ru", "ficus", shell)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `<title>Фикус $1 ${name} &amp; &lt;редкий&gt;`) {
		t.Fatalf("corrupted title: %s", page)
	}
}

func TestBareCatalogRedirectsBeforeJavaScriptAndPreservesQuery(t *testing.T) {
	for _, path := range []string{"/catalog", "/catalog/", "/catalog?search=ficus"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, path, nil)
			spaFallback(slog.Default(), http.NotFoundHandler(), t.TempDir(), nil, nil, nil, nil, nil, nil, "https://ficusin.ru").ServeHTTP(w, r)
			target := "/#catalog"
			if strings.Contains(path, "?") {
				target = "/?search=ficus#catalog"
			}
			if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != target {
				t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Header().Get("Location"))
			}
		}
	}
}

func TestLocalSearchMeta(t *testing.T) {
	h, d := 140, 27
	for _, tc := range []struct {
		variants    []catalog.Variant
		title, desc string
	}{
		{[]catalog.Variant{{Price: 13404, Stock: 1, HeightCM: &h, PotDiameterCM: &d}}, "купить в Рязани за 13 404 ₽", "В наличии за 13 404 ₽. Высота 140 см. Диаметр горшка 27 см."},
		{[]catalog.Variant{{Price: 900}, {Price: 4390, Stock: 2}, {Price: 1350, Stock: 1}}, "купить в Рязани от 1 350 ₽", "В наличии от 1 350 ₽."},
		{[]catalog.Variant{{Price: 15.5, Stock: 1}, {Price: 15.5, Stock: 3}}, "купить в Рязани за 15,50 ₽", "В наличии за 15,50 ₽."},
		{[]catalog.Variant{{Price: 250, HasIncomingStock: true}}, "цена и наличие в Рязани", "Фикус в Рязани. Самовывоз"},
		{nil, "цена и наличие в Рязани", "Фикус в Рязани. Самовывоз"},
	} {
		shell := []byte(`<html><head><title>shop</title><meta name="description" content="shop"></head><body><div id="root"></div></body></html>`)
		page, _, err := withProductMeta(context.Background(), slog.Default(), productMetaStub{detail: catalog.ProductDetail{Name: "Фикус", CatalogSection: "plants", Variants: tc.variants}}, "https://ficusin.ru", "42", shell)
		if err != nil {
			t.Fatal(err)
		}
		name := "Фикус"
		if len(tc.variants) == 1 && tc.variants[0].HeightCM != nil {
			name += ", 140 см, D27"
		}
		title := name + " — " + tc.title + " | Фикусин"
		for _, want := range []string{"<title>" + title + "</title>", `property="og:title" content="` + title + `"`, `name="description" content="Фикус в Рязани. `, tc.desc, "Новосёлов, 40А", "<h1>Фикус</h1>"} {
			if !strings.Contains(string(page), want) {
				t.Errorf("missing %q in %s", want, page)
			}
		}
		if len(tc.variants) > 0 && tc.variants[0].HasIncomingStock && !strings.Contains(string(page), "schema.org/OutOfStock") {
			t.Error("incoming item must match storefront status")
		}
	}
}

func TestSearchSelectedOfferPreservesCatalog(t *testing.T) {
	d := catalog.ProductDetail{ID: "689", Name: "Фикус", Variants: []catalog.Variant{{SKU: "a", Stock: 1, Price: 1350}, {SKU: "b", Stock: 1, Price: 4390}}}
	for _, sku := range []string{"b", "", "unknown"} {
		page, _, err := withProductMeta(context.Background(), slog.Default(), productMetaStub{detail: d}, "https://ficusin.ru", "689", []byte(`<head><title>store</title></head><body><div id="root"></div></body>`), sku)
		if err != nil {
			t.Fatal(err)
		}
		head, initial, found := strings.Cut(string(page), `id="initial-product"`)
		if !found || !strings.Contains(initial, `"sku":"a"`) || !strings.Contains(initial, `"sku":"b"`) || !strings.Contains(head, `rel="canonical" href="https://ficusin.ru/product/689"`) || !strings.Contains(head, `"price":"4390.00"`) || strings.Contains(head, `"price":"1350.00"`) != (sku != "b") {
			t.Fatalf("wrong offers or initial state for %q", sku)
		}
	}
}
func TestCatalogNavigation(t *testing.T) {
	a, b := int64(1), int64(2)
	cats := []catalog.Category{{ID: a, ParentID: &b}, {ID: b, ParentID: &a}, {ID: 3}}
	repo := sitemapCatalogStub{products: []catalog.Product{{ID: "x", Name: "<unsafe>", CategoryID: &b, Collections: []string{"easy"}}, {ID: "y", CategoryID: &a}}}
	for _, tc := range []struct {
		branch *catalog.Category
		slug   string
		count  int
	}{{&cats[0], "", 2}, {&cats[2], "", 0}, {nil, "easy", 1}} {
		links, err := landingProducts(context.Background(), repo, tc.branch, cats, tc.slug)
		if err != nil || len(links) != tc.count {
			t.Fatal(links, err)
		}
		page := string(withNavigation([]byte("<body></body>"), "catalog", links))
		if tc.count > 0 && !strings.Contains(page, `<a href="/product/x">&lt;unsafe&gt;</a>`) {
			t.Fatal(page)
		}
	}
}
func TestSearchPathNormalization(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<head><title>shop</title></head><body></body>"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := spaFallback(slog.Default(), http.NotFoundHandler(), dir, nil, nil, nil, sitemapCatalogStub{categories: []catalog.Category{{Slug: "indoor-plants", Name: "Растения"}}}, nil, nil, "https://ficusin.ru")
	for path, want := range map[string]string{"/product/752/?sku=1": "/product/752?sku=1", "/catalog/other-indoor-plants": "https://ficusin.ru/catalog/indoor-plants", "/product/x/y": ""} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if want == "" {
			if rec.Code != 404 || !strings.Contains(rec.Body.String(), "noindex") {
				t.Fatal(path, rec.Code)
			}
		} else if rec.Code != 301 || rec.Header().Get("Location") != want {
			t.Fatal(path, rec.Code, rec.Header())
		}
	}
}

func TestPublicShellBeforeReact(t *testing.T) {
	shell := []byte(`<head></head><body><div id="root"></div></body>`)
	for path, meta := range publicRouteMeta {
		body := string(withRouteMeta("https://ficusin.ru", path, shell))
		if meta.Index && !strings.Contains(body, "application/ld+json") {
			t.Errorf("missing structured data for %s", path)
		}
		if (meta.Index && strings.Count(body, "<h1>") != 1) || (!meta.Index && strings.Contains(body, "<h1>")) {
			t.Errorf("unexpected heading for %s", path)
		}
		if path == "/care" && strings.Count(body, `href="/care/`) != 4 {
			t.Error("missing article links")
		}
	}
	repo := sitemapCatalogStub{categories: []catalog.Category{{ID: 1, Name: "<unsafe>", Slug: "plants"}}, products: []catalog.Product{{ID: "42", Name: "A & B", CategoryID: new(int64(1))}}}
	body, status := withLandingMeta(context.Background(), slog.Default(), repo, nil, "https://ficusin.ru", "/catalog/plants", shell)
	if status != 200 || !strings.Contains(string(body), "<h1>&lt;unsafe&gt;</h1>") || !strings.Contains(string(body), `<a href="/product/42">A &amp; B</a>`) || strings.Contains(string(body), "<noscript>") {
		t.Fatal(string(body))
	}
}
