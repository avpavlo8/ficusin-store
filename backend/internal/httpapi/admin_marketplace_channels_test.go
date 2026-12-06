package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type marketplaceChannelsRepository struct{ adminRepositoryStub }

func (*marketplaceChannelsRepository) ReadEditorPlan(context.Context, int64) (admin.EditorPlanView, error) {
	return admin.EditorPlanView{Articles: map[int64]map[string]string{10: {"wb": "самшит"}, 11: {"wb": "самшит 25"}}, Links: map[int64]map[string]string{10: {"saby": "X-SABY", "ozon": "ozon-article", "wb": "123", "unknown": "future-channel"}}}, nil
}
func (*marketplaceChannelsRepository) SaveEditorPlan(context.Context, admin.Actor, int64, admin.EditorPlan, bool) (admin.EditorPlanView, error) {
	return admin.EditorPlanView{}, errors.New("unexpected write")
}
func (*marketplaceChannelsRepository) CachedEditorReference(context.Context, string, string, string) (json.RawMessage, error) {
	return nil, nil
}
func (*marketplaceChannelsRepository) CacheEditorReference(context.Context, string, string, string, json.RawMessage) error {
	return errors.New("unexpected reference write")
}
func (*marketplaceChannelsRepository) SabyEditorReferences(context.Context) (map[string]any, error) {
	return nil, errors.New("unexpected Saby lookup")
}

type marketplaceChannelsReader struct {
	mu        sync.Mutex
	calls     map[string]string
	wbArticle string
}

func (*marketplaceChannelsReader) ReadEditorReference(context.Context, string, string, int64, int64, int64, string, ...string) (json.RawMessage, error) {
	return nil, errors.New("unexpected reference lookup")
}
func (s *marketplaceChannelsReader) ReadLinkedEditorCard(_ context.Context, channel, identifier, article string) (ce.RemoteCard, error) {
	s.mu.Lock()
	s.calls[channel] = identifier
	if channel == "wb" {
		s.wbArticle = article
	}
	s.mu.Unlock()
	if channel != "wb" && channel != "ozon" {
		return ce.RemoteCard{}, errors.New("подключение площадки не настроено")
	}
	return ce.RemoteCard{Card: ce.Request{Channel: ce.Channel{Category: ce.Category{Name: "Loaded category"}}}, ExternalIDs: ce.RemoteIDs{ProductID: identifier}}, nil
}

func TestMarketplaceHydrationIgnoresSabyAndUnknownChannels(t *testing.T) {
	repo := &marketplaceChannelsRepository{}
	source := &marketplaceChannelsReader{calls: map[string]string{}}
	deps := adminDependencies(repo, admin.RoleOwner, "owner@example.invalid")
	deps.EditorReferences = source
	response := httptest.NewRecorder()
	NewRouter(discardLogger(), deps).ServeHTTP(response, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-cards?variantId=10", ""))
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Cards  map[string]ce.RemoteCard `json:"cards"`
		Errors map[string]string        `json:"errors"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 || len(result.Cards) != 2 {
		t.Fatalf("unrelated Saby link leaked into marketplace hydration: %+v", result)
	}
	if len(source.calls) != 2 || source.calls["ozon"] != "ozon-article" || source.calls["wb"] != "123" || source.wbArticle != "самшит" {
		t.Fatalf("unexpected read-only channel calls: %v", source.calls)
	}
}

type staleMarketplaceReader struct {
	*marketplaceChannelsReader
	status string
}

func (s staleMarketplaceReader) ReadLinkedEditorCard(ctx context.Context, channel, identifier, article string) (ce.RemoteCard, error) {
	if channel != "wb" {
		return s.marketplaceChannelsReader.ReadLinkedEditorCard(ctx, channel, identifier, article)
	}
	card := ce.RemoteCard{StaleLink: &ce.StaleLink{Status: s.status, PreviousID: identifier, Article: article}}
	if s.status == "replaced" {
		card.ExternalIDs = ce.RemoteIDs{ProductID: "9700", OfferID: article}
		card.Card.Channel.Category.Name = "Комнатные растения"
	}
	return card, nil
}
func TestMarketplaceCardsSeparatesStaleWBLinkFromReadErrors(t *testing.T) {
	for _, status := range []string{"missing", "replaced"} {
		t.Run(status, func(t *testing.T) {
			repo := &marketplaceChannelsRepository{}
			deps := adminDependencies(repo, admin.RoleOwner, "owner@example.invalid")
			deps.EditorReferences = staleMarketplaceReader{&marketplaceChannelsReader{calls: map[string]string{}}, status}
			response := httptest.NewRecorder()
			NewRouter(discardLogger(), deps).ServeHTTP(response, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-cards?variantId=10", ""))
			var data struct {
				Cards      map[string]ce.RemoteCard
				Errors     map[string]string
				StaleLinks map[string]ce.StaleLink
			}
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			stale := data.StaleLinks["wb"]
			card, found := data.Cards["wb"]
			if response.Code != 200 || stale.Status != status || stale.PreviousID != "123" || stale.Article != "самшит" || len(data.Errors) != 0 || found != (status == "replaced") || found && card.ExternalIDs.ProductID != "9700" {
				t.Fatalf("body %s", response.Body.String())
			}
		})
	}
}

type limitedArticleReader struct {
	flowwowReadStub
	status int
}

func (s *limitedArticleReader) Error() string             { return "Flowwow throttled" }
func (s *limitedArticleReader) HTTPStatus() int           { return s.status }
func (s *limitedArticleReader) RetryAfter() time.Duration { return 14500 * time.Millisecond }
func (s *limitedArticleReader) ReadEditorCardByArticle(context.Context, string, string) (*ce.RemoteCard, error) {
	return nil, fmt.Errorf("поиск: %w", s)
}

func TestFlowwowArticleLookupReturnsRetryAfter(t *testing.T) {
	for _, path := range []string{"/api/v1/admin/catalog-editor/article?channel=flowwow&article=85", "/api/v1/admin/products/1/marketplace-cards?variantId=10&channel=flowwow&article=85"} {
		for _, status := range []int{429, 503} {
			reader := &limitedArticleReader{status: status}
			deps := adminDependencies(&marketplaceChannelsRepository{}, admin.RoleOwner, "owner@example.invalid")
			deps.Flowwow = reader
			response := httptest.NewRecorder()
			NewRouter(discardLogger(), deps).ServeHTTP(response, adminRequest(http.MethodGet, path, ""))
			wantStatus, wantHeader := http.StatusTooManyRequests, "15"
			if status != http.StatusTooManyRequests {
				wantStatus, wantHeader = http.StatusBadGateway, ""
			}
			if response.Code != wantStatus || response.Header().Get("Retry-After") != wantHeader {
				t.Errorf("%s upstream %d: status %d, Retry-After %q", path, status, response.Code, response.Header().Get("Retry-After"))
			}
			var result errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Error == "" {
				t.Fatalf("missing JSON error: %v", err)
			}
		}
	}
}

func (s staleMarketplaceReader) ReadEditorCardByArticle(context.Context, string, string) (*ce.RemoteCard, error) {
	return nil, errors.New("pinned WB search must verify the saved identifier")
}

func TestExactMarketplaceSearchReportsVerifiedStaleWBLink(t *testing.T) {
	for _, status := range []string{"missing", "replaced", "unknown"} {
		t.Run(status, func(t *testing.T) {
			deps := adminDependencies(&marketplaceChannelsRepository{}, admin.RoleOwner, "owner@example.invalid")
			deps.EditorReferences = staleMarketplaceReader{&marketplaceChannelsReader{calls: map[string]string{}}, status}
			w := httptest.NewRecorder()
			NewRouter(discardLogger(), deps).ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/products/1/marketplace-cards?variantId=10&channel=wb&article="+url.QueryEscape("самшит"), ""))
			if status == "unknown" {
				if w.Code != http.StatusBadGateway {
					t.Fatalf("unverified response: %s", w.Body.String())
				}
				return
			}
			var got struct {
				Found      bool
				Card       *ce.RemoteCard
				StaleLinks map[string]ce.StaleLink
			}
			err := json.Unmarshal(w.Body.Bytes(), &got)
			if err != nil || w.Code != 200 || got.Found != (status == "replaced") || (got.Card != nil) != got.Found || got.StaleLinks["wb"] != (ce.StaleLink{PreviousID: "123", Article: "самшит", Status: status}) {
				t.Fatalf("response: %s", w.Body.String())
			}
		})
	}
}
