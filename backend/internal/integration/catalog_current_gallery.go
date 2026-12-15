package integration

import (
	"context"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"maps"
	"slices"
	"strings"
)

// The manager explicitly chose to retain the seller's gallery. A full
// gallery has no slots. Otherwise every current site image must be present.
// Do not use this unordered comparison to authorize removal or replacement.
func compareCurrentPhotos(ctx context.Context, m *catalogPhotoMatcher, s ce.Progress, photos []string, limit int) (ce.Result, error) {
	stop := func(msg string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: "needs_attention", Message: msg}, nil
	}
	if len(s.CheckSitePhotos) == 0 || len(photos) == 0 || slices.Contains(photos, "") {
		return stop("Для сверки необходимы фотографии сайта и площадки.")
	}
	msg := "Фото сайта есть на площадке. Обложка и порядок площадки сохранены."
	if len(photos) >= limit {
		msg = fmt.Sprintf("Галерея площадки заполнена (%d фото). Обложка и все кадры сохранены, добавление пропущено.", len(photos))
	} else {
		for i, src := range s.CheckSitePhotos {
			m.readCropSource = src
			matches, err := m.presence(ctx, src, photos)
			m.readCropSource = ""
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			if len(matches) == 0 && (m.flowwow || m.wildberries) && !m.exactURLs {
				wanted, err := m.sample(ctx, src)
				if err != nil {
					return ce.Result{Progress: s}, err
				}
				crop := wanted.square
				if m.wildberries {
					crop = wanted.portrait
				}
				candidates := make([]catalogPhotoSample, len(photos))
				for n, url := range photos {
					sample, err := m.sample(ctx, url)
					if err != nil {
						return ce.Result{Progress: s}, err
					}
					candidates[n] = sample
					if crop != nil && crop.equivalent(sample, m.wildberries) {
						matches = append(matches, n)
					}
				}
				if len(matches) == 0 {
					if n, ok := currentShiftedCrop(ctx, wanted, candidates, m.wildberries); ok {
						matches = append(matches, n)
					} else if err := ctx.Err(); err != nil {
						return ce.Result{Progress: s}, err
					}
				}
			}
			if len(matches) == 0 {
				return stop(fmt.Sprintf("Среди %d фото площадки не найдено фото сайта №%d. Свободных мест — %d. Галерея не изменялась.", len(photos), i+1, limit-len(photos)))
			}
		}
	}
	s.Stage, s.Ambiguous = "done", false
	s.PhotoCount, s.PhotoWrite = nil, nil
	return ce.Result{Progress: s, Status: "synced", Message: msg}, nil
}

func (p *CatalogPublisher) checkCurrentWB(ctx context.Context, s ce.Progress) (ce.Result, error) {
	stop := func(msg string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: "needs_attention", Message: msg}, nil
	}
	h := s.UpdateRequest
	if h == nil || h.Action != "updating" || s.IDs.ProductID == "" || s.IDs.OfferID == "" || h.ExistingID != s.IDs.ProductID || h.SellerArticle("wb") != s.IDs.OfferID {
		return stop("Проверьте привязку Wildberries.")
	}
	ids, err := p.lookupCatalogTarget(ctx, "wb", s.IDs)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	if ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID || ids.Gallery == nil || ids.Gallery.Incomplete || s.IDs.Barcode != "" && ids.Barcode != s.IDs.Barcode {
		return stop("Wildberries не подтвердил привязку, штрихкод или полный состав галереи.")
	}
	if s.RequireWBVideo && strings.TrimSpace(ids.Gallery.Video) == "" {
		return stop("Wildberries не подтвердил наличие видео. Галерея не изменялась.")
	}
	matcher := p.galleryMatcher("wb")
	matcher.readPortrait = true
	return compareCurrentPhotos(ctx, matcher, s, ids.Gallery.Photos, 30)
}

func (c *FlowwowClient) checkCurrentFlowwow(ctx context.Context, r ce.Request, p ce.Progress) (ce.Result, error) {
	stop := func(msg string) (ce.Result, error) {
		return ce.Result{Progress: p, Status: "needs_attention", Message: msg}, nil
	}
	if p.IDs.ProductID == "" || p.IDs.OfferID == "" {
		return stop("Проверьте привязку Flowwow.")
	}
	card, err := c.find(ctx, p.IDs.OfferID, "")
	if err != nil {
		return ce.Result{Progress: p}, err
	}
	if card == nil || card.IsArchived || fmt.Sprint(card.ProductID) != p.IDs.ProductID || card.OfferID != p.IDs.OfferID {
		return stop("Flowwow не подтвердил привязку активной карточки.")
	}
	if r.Action == "update" || r.Action == "link" {
		if r.Channel.Name == nil && !r.ApplySiteName {
			r.Name = card.Name
		}
		if r.Channel.Description == nil && !r.ApplySiteDescription {
			r.Description = card.Description
		}
	} else if !flowwowPriceEqual(card.Price, r.PriceMinor) || !flowwowPriceEqual(card.Discount, 0) {
		return stop("Flowwow не подтвердил исходную цену или скидку.")
	}
	if r.Name != card.Name {
		return stop("Название Flowwow отличается от сохранённого. Проверьте название в редакторе.")
	}
	if r.Description != card.Description {
		return stop("Описание Flowwow отличается от сохранённого. Проверьте описание в редакторе.")
	}
	if r.Action == "update" || r.Action == "link" {
		// Check only the requested content. Inventory belongs to its own job.
		r.Images = card.Images
		r.Channel.Attributes = maps.Clone(r.Channel.Attributes)
		delete(r.Channel.Attributes, "stock")

		item, err := c.buildFlowwowPayload(ctx, r, card.OfferID, card, nil, true)
		if err != nil {
			return stop(err.Error())
		}
		if diff := flowwowFieldDifferences(item, r, card); len(diff) > 0 {
			return stop("Flowwow не подтвердил поля «" + strings.Join(diff, "», «") + "». Фото не изменялись.")
		}
	}
	m := newCatalogPhotoMatcher(c.imageClient)
	m.flowwow = true
	return compareCurrentPhotos(ctx, m, p, card.Images, ce.FlowwowGalleryLimit)
}
