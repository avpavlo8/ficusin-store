package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type editorGalleryRepo struct{ marketplaceChannelsRepository }

func (*editorGalleryRepo) ReadEditorPlan(context.Context, int64) (admin.EditorPlanView, error) {
	return admin.EditorPlanView{PublicationMode: "mock", Links: map[int64]map[string]string{10: {"wb": "123", "ozon": "!ambiguous", "flowwow": "80"}}, Articles: map[int64]map[string]string{10: {"wb": "d9"}}}, nil
}

type editorGalleryReader struct{ *marketplaceChannelsReader }

func (s editorGalleryReader) ReadLinkedEditorCard(ctx context.Context, ch, id, article string) (ce.RemoteCard, error) {
	urls := []string{"https://cdn.example/wb-cover.jpg"}
	return ce.RemoteCard{Gallery: &urls, ExternalIDs: ce.RemoteIDs{ProductID: id, OfferID: article}}, nil
}
func (s editorGalleryReader) ReadEditorCardByArticle(ctx context.Context, ch, article string) (*ce.RemoteCard, error) {
	urls := []string{"https://cdn.example/new.jpg"}
	card := &ce.RemoteCard{Gallery: &urls, ExternalIDs: ce.RemoteIDs{ProductID: "568", OfferID: article}}
	if article == "broken" {
		card.Gallery = nil
	}
	if article == "unsafe" {
		urls[0] = "https://127.0.0.1/private"
	}
	return card, nil
}

type editorFlowGalleryReader struct {
	flowwowReadStub
	editorGalleryReader
}

func TestMarketplaceGalleryReadsExactVariantAndCompleteSources(t *testing.T) {
	repo := &editorGalleryRepo{}
	deps := adminDependencies(repo, admin.RoleManager, "")
	reader := editorGalleryReader{&marketplaceChannelsReader{}}
	deps.EditorReferences = reader
	deps.Flowwow = &editorFlowGalleryReader{editorGalleryReader: reader}
	router := NewRouter(discardLogger(), deps)
	get := func(q string, status int) editorGalleryView {
		t.Helper()
		r := httptest.NewRecorder()
		router.ServeHTTP(r, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-gallery?"+q, ""))
		if r.Code != status {
			t.Fatalf("%d: %s", r.Code, r.Body.String())
		}
		var view editorGalleryView
		if err := json.Unmarshal(r.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	view := get("variantId=10", 200)
	if len(view.Cards) != 2 || view.Cards["wb"].ProductID != "123" || view.Cards["flowwow"].OfferID != "80" || view.Errors["ozon"] == "" {
		t.Fatalf("partial view %+v", view)
	}
	view = get("variantId=10&wbArticle=&ozonArticle=new&flowwowArticle=broken", 200)
	if len(view.Cards) != 1 || view.Cards["ozon"].OfferID != "new" || len(view.Errors) != 1 || view.Errors["flowwow"] == "" {
		t.Fatalf("explicit new selection %+v", view)
	}
	view = get("variantId=10&wbArticle=unsafe&ozonArticle=&flowwowArticle=", 200)
	if len(view.Cards) != 0 || view.Errors["wb"] == "" {
		t.Fatalf("unsafe address %+v", view)
	}
	get("variantId=99", 404)
	// New product variants can read an exact article without inventing a site ID.
	r := httptest.NewRecorder()
	router.ServeHTTP(r, adminRequest(http.MethodGet, "/api/v1/admin/catalog-editor/marketplace-gallery?ozonArticle=new", ""))
	if r.Code != 200 {
		t.Fatalf("new variant %d: %s", r.Code, r.Body.String())
	}
	if err := json.Unmarshal(r.Body.Bytes(), &view); err != nil || len(view.Cards) != 1 || view.Cards["ozon"].OfferID != "new" {
		t.Fatalf("new variant gallery %s", r.Body.String())
	}

}

type savedMarketplaceGalleryRepo struct{ editorGalleryRepo }

func (*savedMarketplaceGalleryRepo) ReadEditorPlan(context.Context, int64) (admin.EditorPlanView, error) {
	order := []admin.EditorOrderedPhoto{{URL: "https://shop.example/market-only.jpg", MarketplaceOnly: true}}
	return admin.EditorPlanView{PublicationMode: "live", Config: admin.EditorPlan{Variants: []admin.EditorVariantPlan{{VariantID: 10, PhotoOrder: &order}}}, Links: map[int64]map[string]string{10: {"wb": "123"}}, Articles: map[int64]map[string]string{10: {"wb": "d9"}}}, nil
}
func (*savedMarketplaceGalleryRepo) ListProductMedia(context.Context, int64) ([]admin.ProductMedia, error) {
	return []admin.ProductMedia{}, nil
}

func TestMarketplaceGalleryReopenMatchesMarketplaceOnlyUploadOutsideSiteMedia(t *testing.T) {
	repo := &savedMarketplaceGalleryRepo{}
	deps := adminDependencies(repo, admin.RoleManager, "")
	reader := editorGalleryReader{&marketplaceChannelsReader{}}
	const origin = "https://shop.example/market-only.jpg"
	const rehost = "https://cdn.example/wb-cover.jpg"
	calls := 0
	compare := func(ctx context.Context, sources map[string][]string) ([][]string, bool) {
		calls++
		if !slices.Equal(sources["site"], []string{origin}) || !slices.Equal(sources["wb"], []string{rehost}) {
			t.Fatalf("saved upload or remote copy missing: %v", sources)
		}
		return [][]string{{origin, rehost}}, true
	}
	handler := editorMarketplaceGalleryHandler(newAdminHandlers(discardLogger(), deps.Auth, repo, nil), reader, nil, "", compare)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/products/{id}/marketplace-gallery", handler)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-gallery?variantId=10", ""))
	var view editorGalleryView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || len(view.Groups) != 1 || !slices.Equal(view.Groups[0], []string{origin, rehost}) {
		t.Fatalf("reopened gallery %d: %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-gallery?variantId=10&galleryMatch=skip", ""))
	var snapshot editorGalleryView
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil || len(snapshot.Groups) != 0 || snapshot.Cards["wb"].ProductID != "123" || calls != 1 {
		t.Fatalf("expected fresh card with no second comparison: %s", response.Body.String())
	}

}
