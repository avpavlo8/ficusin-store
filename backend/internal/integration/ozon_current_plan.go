package integration

import (
	"context"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"maps"
	"slices"
)

func (p *CatalogPublisher) verifyOzonPlan(ctx context.Context, r ce.Request, s ce.Progress) (ce.Result, error) {
	plan := s.CurrentOzonPlan
	if !ce.CanReadOzonPlan(r, s) || plan == nil {
		return ce.Result{Progress: s, Status: "needs_attention", Message: "Проверьте привязку и текущий план Ozon. Отправки не было."}, nil
	}
	// Compare a copy only. Neither the old job nor the seller card is rewritten.
	want := *s.UpdateRequest
	if s.TaskID == 0 {
		want.Channel.Name = &plan.Name
		want.Channel.Attributes = maps.Clone(want.Channel.Attributes)
		if want.Channel.Attributes == nil {
			want.Channel.Attributes = map[string]any{}
		}
		want.Channel.Attributes["9024"] = plan.Article
		want.PreserveChannelGallery = true
	} else {
		want.Channel.Description = &plan.Description
	}
	check := s
	check.UpdateRequest = &want
	res, err := p.verifyEditorGalleryOnSave(ctx, "ozon", want, check)
	res.Progress = s
	return res, err
}

func ozonPlanConfirmed(s ce.Progress, first, second ce.RemoteIDs, live ce.Request) bool {
	plan := s.CurrentOzonPlan
	if plan == nil || first.SKU != s.IDs.SKU || second.SKU != s.IDs.SKU || first.Barcode != s.IDs.Barcode || second.Barcode != s.IDs.Barcode ||
		first.IsCreated == nil || !*first.IsCreated || second.IsCreated == nil || !*second.IsCreated {
		return false
	}
	a, b := first.Gallery, second.Gallery
	if a == nil || b == nil || a.Incomplete || b.Incomplete || a.PrimaryPhoto == "" || len(a.Photos) == 0 || a.Photos[0] != a.PrimaryPhoto ||
		a.PrimaryPhoto != b.PrimaryPhoto || slices.Contains(a.Photos, "") || !slices.Equal(a.Photos, b.Photos) {
		return false
	}
	if s.TaskID == 0 {
		value := ce.Values(live.Channel.Attributes["9024"])
		return sameFullOzonGallery(a, b) && plan.Name != "" && plan.Article == s.IDs.OfferID && len(value) == 1 && value[0].Value == plan.Article
	}
	value := ce.Values(live.Channel.Attributes["4191"])
	return plan.Description != "" && len(value) == 1 && sameOzonDescription(value[0].Value, plan.Description)
}
