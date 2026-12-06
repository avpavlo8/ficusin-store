package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func (e *MarketplaceExecutor) ozonModelPage(ctx context.Context, headers map[string]string, cursor string) (json.RawMessage, error) {
	var page struct {
		Result []struct {
			Attributes []struct {
				ID     int64
				Values []ce.Value
			}
		}
		LastID string `json:"last_id"`
	}
	body := map[string]any{"filter": map[string]string{"visibility": "ALL"}, "limit": 100, "last_id": cursor}
	if err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v4/product/info/attributes", body, headers, &page); err != nil {
		return nil, err
	}
	models := []string{}
	for _, product := range page.Result {
		for _, attribute := range product.Attributes {
			if attribute.ID == 9048 { // Ozon «Название модели»
				for _, value := range attribute.Values {
					if name := strings.TrimSpace(value.Value); name != "" {
						models = append(models, name)
					}
				}
			}
		}
	}
	slices.Sort(models)
	if len(page.Result) == 0 {
		page.LastID = ""
	}
	return json.Marshal(map[string]any{"models": slices.Compact(models), "cursor": page.LastID})
}
