package integration

import (
	"context"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"slices"
)

func (p *CatalogPublisher) verifyOzonPlan(ctx context.Context, r ce.Request, s ce.Progress) (ce.Result, error) {
	plan := s.CurrentOzonPlan
	if !plan.Valid() || s.Ambiguous || s.ReapplyPayload {
		return ce.Result{Progress: s, Status: "needs_attention", Message: "Проверьте привязку и текущий план Ozon. Отправки не было."}, nil
	}
	// Only the current link supplies the lookup key. Hydrate the same way a
	// normal editor save would, then verify it against fresh independent reads.
	compare := func(q ce.Request, pending bool) (ce.Result, error) {
		if !pending && s.TaskID == 0 {
			q.Channel.Name = &plan.Name
		} else if !pending {
			q.Channel.Description = &plan.Description
		}
		want, ids, err := p.hydrateCatalogUpdate(ctx, "ozon", q)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		t := plan.Target
		if ids.ProductID != t.ProductID || ids.OfferID != t.OfferID || ids.SKU != t.SKU || ids.Barcode != t.Barcode {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "Ozon не подтвердил текущие идентификаторы карточки. Отправки не было."}, nil
		}
		check := s
		check.IDs = t
		if pending || want.Channel.Gallery != nil {
			check.PhotoCount, check.PhotoWrite, check.OzonSelectPhotos = nil, nil, false
		} else if s.TaskID > 0 && s.UpdateRequest != nil {
			want.Images = s.UpdateRequest.Images
			want.Channel.Gallery = s.UpdateRequest.Channel.Gallery
			want.PreserveChannelGallery = s.UpdateRequest.PreserveChannelGallery
		}
		if !pending && s.TaskID > 0 && len(want.Images) == 0 && !want.PreserveChannelGallery && check.PhotoCount == nil && plan.Pending == nil {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "Не сохранился выбор фотографий Ozon для сравнения."}, nil
		}
		if s.TaskID == 0 && want.Channel.Gallery == nil {
			want.PreserveChannelGallery = true
		}
		check.UpdateRequest = &want
		res, err := p.verifyEditorGalleryOnSave(ctx, "ozon", want, check)
		res.Progress = s
		if err == nil && res.Status == "synced" {
			res.Progress.IDs = ids
		}
		return res, err
	}
	res, err := compare(plan.Expected, false)
	if err != nil || res.Status != "synced" || plan.Pending == nil {
		return res, err
	}
	return compare(*plan.Pending, true)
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
