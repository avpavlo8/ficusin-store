package integration

import (
	"context"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"maps"
	"slices"
	"strings"
	"time"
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
					if n, ok := currentCropProof(ctx, wanted, candidates, m.wildberries, m.wildberries); ok {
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
	if s.WBPlanStamp != "" {
		current := s.CurrentWBPlan
		if current == nil || !ce.MatchesWBPlan(current.Channel, s.IDs) || current.ExistingID != s.IDs.ProductID || current.Barcode != s.IDs.Barcode {
			return stop("План WB или привязка изменились. Повторите сверку.")
		}
		// Supply the current identity only to this reader. The worker keeps
		// the historical payload and lease isolated from any update stage.
		hydrated := *current
		hydrated.Action = "updating"
		s.UpdateRequest, s.CheckWBUpdate = &hydrated, current
	}
	h := s.UpdateRequest
	if h == nil || h.Action != "updating" || s.IDs.ProductID == "" || s.IDs.OfferID == "" || h.Price != nil || h.WBInitialPrice != nil || h.PackagingOnly || h.ProcurementMeasurements {
		return stop("Проверьте привязку Wildberries.")
	}
	if h.ExistingID != s.IDs.ProductID || h.SellerArticle("wb") != s.IDs.OfferID {
		if s.CheckWBUpdate == nil || s.IDs.Barcode == "" || h.Barcode != s.IDs.Barcode || h.ExistingID != s.IDs.ProductID && h.ExistingID != s.IDs.OfferID {
			return stop("Проверьте привязку Wildberries.")
		}
	}
	if next := s.CheckWBUpdate; next != nil {
		if next.Action != "update" || next.ExistingID != s.IDs.ProductID || next.SellerArticle("wb") != s.IDs.OfferID || s.IDs.Barcode == "" || next.Price != nil || next.WBInitialPrice != nil || next.PackagingOnly || next.ProcurementMeasurements {
			return stop("Проверьте связь обновления Wildberries.")
		}
		want, live, err := p.hydrateCatalogUpdate(ctx, "wb", *next)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if live.ProductID != s.IDs.ProductID || live.OfferID != s.IDs.OfferID || live.Barcode != s.IDs.Barcode {
			return stop("Wildberries не подтвердил идентификатор, артикул и штрихкод.")
		}
		check := s
		check.UpdateRequest = &want
		checked, err := p.verifyWBContent(ctx, check)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		// Consume only the read result. Never return the media stage to the worker.
		if checked.Status != "queued" || checked.Progress.Stage != "media" {
			return stop(checked.Message)
		}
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
	if next := s.CheckWBUpdate; next != nil && next.Channel.Gallery != nil {
		// A pending selection may include seller-only frames. Don't mark it
		// checked based on the smaller site gallery alone.
		selection := s
		selection.CheckSitePhotos = *next.Channel.Gallery
		checked, err := compareCurrentPhotos(ctx, matcher, selection, ids.Gallery.Photos, 30)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if checked.Status != "synced" {
			return stop("Проверьте сохранённую галерею WB. " + checked.Message)
		}
	}
	result, err := compareCurrentPhotos(ctx, matcher, s, ids.Gallery.Photos, 30)
	if err != nil || result.Status != "synced" || s.CheckWBPrice == nil {
		return result, err
	}
	if s.IDs.Barcode == "" {
		return stop("Для проверки цены WB нужен подтверждённый штрихкод продавца.")
	}
	card, err := p.Executor.readWBPriceCard(ctx, ids.ProductID)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	remote, err := card.sellerPrice()
	if err != nil || remote.Unset || remote.Minor <= 0 {
		return stop("WB не подтвердил полную цену продавца и скидки всех размеров. Цена не отправлялась.")
	}
	expected := s.CheckWBPrice
	if expected.BaseRubles <= 0 || expected.Discount < 0 || expected.Discount >= 100 {
		return stop("Проверьте расчётную цену WB.")
	}
	if card.priceDifference(expected.BaseRubles, expected.Discount, expected.SellerMinor()) != "" || remote.NeedsProtection("wb", expected.SellerMinor()) {
		// Only the content job is complete. Its independent approved price
		// job waits for this terminal content receipt before its own checks.
		result.Message += fmt.Sprintf(" Цена или скидка WB отличается. Цена продавца %.2f ₽, расчётная %.2f ₽. Обмен ценами выполняется отдельно.", float64(remote.Minor)/100, float64(expected.SellerMinor())/100)
	} else {
		result.Message += " Цена продавца и скидки WB сверены."
	}
	return result, nil
}

func (c *FlowwowClient) checkCurrentFlowwow(ctx context.Context, r ce.Request, p ce.Progress) (ce.Result, error) {
	// The service resumes a deferred check only once Saby has fresh stock.
	// Keep the same read-only stage. A deferred check never authorizes a write.
	p.WaitingStock = false
	stop := func(msg string) (ce.Result, error) {
		return ce.Result{Progress: p, Status: "needs_attention", Message: msg}, nil
	}
	if p.IDs.ProductID == "" || p.IDs.OfferID == "" {
		return stop("Проверьте привязку Flowwow.")
	}
	card, err := c.find(ctx, p.IDs.OfferID, "")
	if err != nil {
		return flowwowReadFailure(p, err)
	}
	if card == nil || card.IsArchived || fmt.Sprint(card.ProductID) != p.IDs.ProductID || card.OfferID != p.IDs.OfferID {
		return stop("Flowwow не подтвердил привязку активной карточки.")
	}
	linked := r.Action == "update" && r.ExistingID == card.OfferID || r.Action == "link" && r.Channel.ExistingID == p.IDs.ProductID
	if len(card.Images) == 0 || slices.ContainsFunc(card.Images, func(url string) bool { return !publicFlowwowImage(url) }) {
		return stop("Flowwow не подтвердил непустую галерею продавца. Фотографии не изменялись.")
	}
	// The caller only requested verification. An actual correction still
	// requires an ordinary save. Stop if fresh stock did not resolve the drift.
	waitForStock := func(reason string) (ce.Result, error) {
		if !linked || p.Ambiguous || card.Stock != 0 || r.FreshFlowwowStock > 0 {
			return stop(reason)
		}
		p.WaitingStock = true
		return ce.Result{Progress: p, Status: "queued", RetryAfter: 5 * time.Minute,
			Message: "Flowwow не подтвердил наличие. После поступления в СБИС повторим сверку без записи. " + reason}, nil
	}
	savedImages := r.Images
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
			if locked, other := flowwowReadFailure(p, err); other == nil {
				return locked, nil
			}
			return stop(err.Error())
		}
		p.LockedReads = 0
		if diff := flowwowFieldDifferences(item, r, card); len(diff) > 0 {
			if len(diff) == 1 && diff[0] == "width" && item["width"] != nil {
				return waitForStock("Ширина на Flowwow отличается от сохранённой. Фото не изменялись.")
			}
			return stop("Flowwow не подтвердил поля «" + strings.Join(diff, "», «") + "». Фото не изменялись.")
		}
	}
	if len(p.CheckSitePhotos) == 0 {
		if !linked {
			return stop("Для сверки необходимы фотографии сайта или подтверждённая привязка Flowwow.")
		}
		// Do not let a later edit infer ownership of the retained seller photos
		// from an old requested selection in the publication payload.
		p.SitePhotos = &ce.SitePhotoBaseline{Before: savedImages, Unmanaged: savedImages}
		p.Stage, p.Ambiguous, p.PhotoCount, p.PhotoWrite = "done", false, nil, nil
		return ce.Result{Progress: p, Status: "synced", Message: fmt.Sprintf("Поля Flowwow проверены. На сайте нет фото. Галерея продавца сохранена (%d фото).", len(card.Images))}, nil
	}
	m := newCatalogPhotoMatcher(c.imageClient)
	m.flowwow = true
	result, err := compareCurrentPhotos(ctx, m, p, card.Images, ce.FlowwowGalleryLimit)
	if err == nil && result.Status == "needs_attention" {
		return waitForStock(result.Message)
	}
	return result, err
}
