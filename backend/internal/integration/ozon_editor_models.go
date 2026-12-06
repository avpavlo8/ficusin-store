package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Some seller cards contain opaque machine-generated identifiers in attribute 9048.
var ozonTechnicalModel = regexp.MustCompile(`(?i)^([0-9a-f]{32}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)

func (e *MarketplaceExecutor) ozonModelPage(ctx context.Context, headers map[string]string, cursor string) (json.RawMessage, error) {
	const limit = 100
	// Keep track of progress because Ozon also returns last_id on a full final page.
	seen := 0
	lastID := ""
	if cursor != "" {
		prefix, id, ok := strings.Cut(cursor, ":")
		if ok {
			n, err := strconv.Atoi(prefix)
			if err != nil || n < 1 || id == "" {
				return nil, errors.New("Некорректная страница товаров Ozon")
			}
			seen, lastID = n, id
		}
		// A previous release returned opaque attribute cursors. Restart with the seller list.
	}
	var page struct {
		Result struct {
			Items []struct {
				OfferID      string `json:"offer_id"`
				Archived     bool
				IsDiscounted bool `json:"is_discounted"`
			}
			LastID string `json:"last_id"`
			Total  int
		}
	}
	body := map[string]any{"filter": map[string]string{"visibility": "ALL"}, "limit": limit, "last_id": lastID}
	if err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v3/product/list", body, headers, &page); err != nil {
		return nil, err
	}
	items := page.Result.Items
	next := page.Result.LastID
	if len(items) < limit || page.Result.Total > 0 && len(items) >= page.Result.Total-seen {
		next = ""
	} else if next != "" {
		if next == lastID {
			return nil, errors.New("Ozon вернул повторную страницу товаров")
		}
		next = strconv.Itoa(seen+len(items)) + ":" + next
	}
	offers := make([]string, 0, len(items))
	for _, item := range items {
		if item.OfferID != "" && !item.Archived && !item.IsDiscounted {
			offers = append(offers, item.OfferID)
		}
	}
	models := []string{}
	if len(offers) > 0 {
		var attrs struct {
			Result []struct {
				OfferID    string `json:"offer_id"`
				Attributes []struct {
					ID     int64
					Values []ce.Value
				}
			}
		}
		filter := map[string]any{"offer_id": offers, "visibility": "ALL"}
		if err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v4/product/info/attributes", map[string]any{"filter": filter, "limit": limit}, headers, &attrs); err != nil {
			return nil, err
		}
		for _, product := range attrs.Result {
			if !slices.Contains(offers, product.OfferID) {
				continue
			}
			for _, attribute := range product.Attributes {
				if attribute.ID == 9048 { // Ozon «Название модели»
					for _, value := range attribute.Values {
						if name := strings.TrimSpace(value.Value); name != "" && !ozonTechnicalModel.MatchString(name) {
							models = append(models, name)
						}
					}
				}
			}
		}
	}
	slices.Sort(models)

	return json.Marshal(map[string]any{"models": slices.Compact(models), "cursor": next})
}
