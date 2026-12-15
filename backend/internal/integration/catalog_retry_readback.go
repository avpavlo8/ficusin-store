package integration

import (
	"context"
	"math"
	"reflect"
	"slices"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// A lost update response is not a rejection. A manager can check the original
// target again without reposting an import or replacing a marketplace gallery.
func (p *CatalogPublisher) verifyEditorGalleryOnSave(ctx context.Context, channel string, r ce.Request, s ce.Progress) (ce.Result, error) {
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	if s.IDs.OfferID == "" || s.IDs.ProductID == "" {
		return result("needs_attention", "Не сохранился идентификатор отправленной карточки. Проверьте связь с площадкой.")
	}
	ids, err := p.lookupCatalogTarget(ctx, channel, s.IDs)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	if ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID || ids.Gallery == nil || ids.Gallery.Incomplete {
		return result("needs_attention", "Площадка пока не подтвердила связь и полный список фото.")
	}
	if channel == "ozon" && s.Stage == ce.OzonModerationReadback && !ids.OzonModerationClear {
		return result("needs_attention", "Ozon пока не подтвердил отсутствие ошибок модерации. Проверьте раздел ошибок карточки в кабинете.")
	}
	matcher := p.galleryMatcher(channel)
	var changes catalogGalleryChanges
	var added []string
	if len(s.WBSubmittedPhotos) > 0 && channel == "wb" || r.Channel.Gallery != nil && !r.PreserveChannelGallery ||
		channel == "ozon" && s.PhotoCount != nil {
		issue, err := publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, s)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if issue != "" {
			return result("needs_attention", issue+". Проверьте галерею перед новой отправкой.")
		}
	}
	if !(channel == "ozon" && s.OzonSelectPhotos && s.PhotoCount != nil && len(s.PhotoWrite) > 0) && !r.PreserveChannelGallery && r.Channel.Gallery == nil && (channel != "wb" || len(s.WBSubmittedPhotos) == 0) {
		_, added = catalogSitePhotoDelta(s.SitePhotos, r.Images)
		changes, err = matcher.delta(ctx, ids.Gallery.Photos, s.SitePhotos, r.Images)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
	}
	if channel == "wb" {
		if len(changes.Added)+len(changes.Removed) > 0 {
			s.Stage = "media"
			s.PhotoWrite = added
			s.Ambiguous = false
			return result("queued", "Связь проверена. Обновляем оставшиеся изменения фотографий Wildberries.")
		}
	} else {
		// Ozon imports text and characteristics together with the gallery. Seeing
		// the photos alone does not confirm the entire import when its task ID was lost.
		if s.UpdateRequest == nil || len(changes.Added)+len(changes.Removed) > 0 {
			return result("needs_attention", "Ozon пока не подтвердил результат предыдущего импорта.")
		}
		live, target, err := p.hydrateCatalogUpdate(ctx, channel, ce.Request{ExistingID: s.IDs.OfferID})
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if target.ProductID != s.IDs.ProductID || target.OfferID != s.IDs.OfferID ||
			(s.IDs.Barcode != "" && target.Barcode != s.IDs.Barcode) {
			return result("needs_attention", "Ozon пока не подтвердил прежнюю связь с карточкой.")
		}
		if s.Stage == ce.OzonPlanRead && !ozonPlanConfirmed(s, ids, target, live) {
			return result("needs_attention", "Ozon не подтвердил привязку, галерею или текущее значение поля редактора. Отправки не было.")
		}
		if s.Stage == ce.OzonModerationReadback && !target.OzonModerationClear {
			return result("needs_attention", "Ozon пока не подтвердил отсутствие ошибок модерации. Проверьте раздел ошибок карточки в кабинете.")
		}
		if s.Stage == ce.OzonModerationReadback && len(s.CheckSitePhotos) > 0 {
			issue, err := ozonCurrentSelectionIssue(ctx, matcher, s, ids.Gallery, target.Gallery)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			if issue != "" {
				return result("needs_attention", issue)
			}
		}
		want := *s.UpdateRequest
		// Only change the comparison copy, never the receipt or the write.
		// Rebuild every expected attribute including 4191 and check the rest.
		if s.Stage == ce.OzonImportSkipped && s.CurrentOzonDescription != "" && want.Channel.Description == nil && want.Action == "updating" && want.ExistingID == s.IDs.OfferID {
			_, description := catalogContent(live)
			if description != "" && sameOzonDescription(description, s.CurrentOzonDescription) {
				want.Description, want.Marketplace.Description = description, description
			}
		}
		diff, err := ozonUpdateDifference(want, live)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if diff != "" {
			return result("needs_attention", "Ozon не подтвердил изменения ("+diff+"). Повторной отправки не было.")
		}
	}
	s.Ambiguous = false
	return result("synced", "Площадка подтвердила сохранённые изменения.")
}

func ozonUpdateDifference(want, live ce.Request) (string, error) {
	wantedAttrs, err := ozonSubmissionAttributes(want)
	if err != nil {
		return "", err
	}
	currentAttrs, err := catalogAttributes("ozon", live)
	if err != nil {
		return "", err
	}
	return ozonFieldDifference(want, live, wantedAttrs, currentAttrs), nil
}

func sameFullOzonGallery(a, b *ce.RemoteGallery) bool {
	return a != nil && b != nil && !a.Incomplete && !b.Incomplete && len(a.Photos) >= ozonCatalogPhotoLimit &&
		a.PrimaryPhoto != "" && a.PrimaryPhoto == a.Photos[0] && b.PrimaryPhoto == a.PrimaryPhoto &&
		!slices.Contains(a.Photos, "") && slices.Equal(a.Photos, b.Photos)
}

// At capacity, a site-only photo edit is a no-op. Allow a full import only
// for an actual content change and only if all existing photos still fit.
func (p *CatalogPublisher) checkFullOzonGallery(ctx context.Context, r ce.Request, s ce.Progress, live ce.RemoteIDs) (ce.Result, bool, error) {
	stop := func(msg string) (ce.Result, bool, error) {
		return ce.Result{Progress: s, Status: "needs_attention", Message: msg}, false, nil
	}
	if r.ExistingID != live.OfferID || s.IDs.OfferID != live.OfferID || s.IDs.Barcode != live.Barcode ||
		live.IsCreated == nil || !*live.IsCreated || s.TaskID != 0 || s.PhotoCount != nil || len(s.PhotoWrite) != 0 {
		return stop("Не удалось подтвердить карточку Ozon с заполненной галереей. Фото не изменялись.")
	}
	current, target, err := p.hydrateCatalogUpdate(ctx, "ozon", ce.Request{ExistingID: live.OfferID})
	if err != nil {
		return ce.Result{Progress: s}, false, err
	}
	if target.ProductID != live.ProductID || target.OfferID != live.OfferID || target.Barcode != live.Barcode ||
		!sameFullOzonGallery(live.Gallery, target.Gallery) {
		return stop("Ozon не подтвердил прежнюю связь, обложку и состав галереи. Фото не изменялись.")
	}
	diff, err := ozonUpdateDifference(r, current)
	if err != nil {
		return ce.Result{Progress: s}, false, err
	}
	if diff == "" {
		s.IDs = target
		return ce.Result{Progress: s, Status: "synced", Message: "Данные совпадают. В галерее Ozon нет свободных мест. Все фотографии и обложка сохранены."}, false, nil
	}
	if !slices.EqualFunc(r.OzonOriginalGroups, current.OzonOriginalGroups, func(a, b ce.OzonAttributeGroup) bool { return reflect.DeepEqual(a, b) }) ||
		!slices.EqualFunc(r.OzonUnlistedAttributes, current.OzonUnlistedAttributes, func(a, b map[string]any) bool { return reflect.DeepEqual(a, b) }) {
		return stop("На Ozon изменились дополнительные характеристики. Проверьте карточку перед обновлением.")
	}
	if len(live.Gallery.Photos) > ozonCatalogPhotoLimit {
		return stop("В Ozon больше 15 фото. Изменения (" + diff + ") не отправлены, чтобы сохранить галерею.")
	}
	return ce.Result{}, true, nil
}

// Retrying a failed status read is different from resubmitting a positively
// rejected import. A checked rejection can restart an existing-card update;
// a creation must reconcile its barcode and seller identity first.
func ozonImportRejected(r ce.Request, s ce.Progress, err error) (ce.Result, error) {
	if s.Stage == "ozon-check-rejected" {
		if r.Action == "updating" && r.ExistingID != "" && !s.ReapplyPayload {
			s.Stage = ""
			s.UpdateRequest = nil
			s.TaskID = 0
			s.Checks = 0
			return ce.Result{Progress: s, Status: "queued", Message: "Ozon подтвердил отказ. Подготовлено повторное обновление связанной карточки."}, nil
		}
		if retry, ok := ce.OzonCreationRetry(r, r, s); ok {
			return ce.Result{Progress: retry, Status: "queued", Message: "Ozon подтвердил отказ. Проверяем артикул и штрихкод перед повторной отправкой."}, nil
		}
	}
	s.Stage = "ozon-rejected"
	return ce.Result{Progress: s}, err
}

// An expired content lease has no WB task ID. Compare the fields we sent
// against the same seller-owned card before moving on to its media step.
func (p *CatalogPublisher) verifyWBContent(ctx context.Context, s ce.Progress) (ce.Result, error) {
	s.Stage, s.Ambiguous = "wb-content-readback", true
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	if s.UpdateRequest == nil || s.IDs.ProductID == "" || s.IDs.OfferID == "" {
		return result("needs_attention", "Не удалось определить карточку Wildberries, на которую отправили изменения.")
	}
	live, ids, err := p.hydrateCatalogUpdate(ctx, "wb", ce.Request{
		ExistingID: s.IDs.ProductID,
		Channel:    ce.Channel{Article: &s.IDs.OfferID},
	})
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	want := *s.UpdateRequest
	if ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID {
		return result("needs_attention", "После отправки содержимого изменилась связь с карточкой Wildberries.")
	}
	wantName, wantDescription := catalogContent(want)
	name, description := catalogContent(live)
	wantAttrs, err := catalogAttributes("wb", want)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	attrs, err := catalogAttributes("wb", live)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	if !wbDocumentFlagMatches(want.Channel.ExcludeDocuments, ids.WBExcludeDocuments) || name != wantName || description != wantDescription || !wbBrandMatches(want.Channel.WBBrand(want.Marketplace), live.Channel.WBBrand(live.Marketplace)) ||
		live.Channel.Category.ID != want.Channel.Category.ID || live.Packaging.Length != math.Ceil(want.Packaging.Length) || live.Packaging.Width != math.Ceil(want.Packaging.Width) ||
		live.Packaging.Height != math.Ceil(want.Packaging.Height) || live.Packaging.Weight != want.Packaging.Weight || !reflect.DeepEqual(attrs, wantAttrs) {
		if err := p.wbCardErrors(ctx, s.IDs.OfferID); err != nil {
			return ce.Result{Progress: s}, err
		}
		return result("needs_attention", "Wildberries не подтвердил значения отправленных полей. Первоначальный запрос мог остаться в обработке.")
	}
	s.Stage, s.Ambiguous = "media", false
	return result("queued", "Wildberries подтвердил изменения карточки. Проверяем фотографии.")
}

// A manual check of an exhausted photo receipt must never enter media or price publishing.
func (p *CatalogPublisher) verifyLinkedWBGallery(ctx context.Context, s ce.Progress) (ce.Result, error) {
	stop := func(msg string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: "needs_attention", Message: msg}, nil
	}
	h := s.UpdateRequest
	if h == nil || h.Action != "updating" || s.PhotoCount == nil || s.IDs.ProductID == "" || h.ExistingID != s.IDs.ProductID || s.IDs.OfferID == "" || h.SellerArticle("wb") != s.IDs.OfferID {
		return stop("Проверьте связь с карточкой Wildberries и состав отправленной галереи.")
	}
	ids, err := p.lookupCatalogTarget(ctx, "wb", s.IDs)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	if ids.ProductID != s.IDs.ProductID || ids.OfferID != s.IDs.OfferID || ids.Gallery == nil || ids.Gallery.Incomplete {
		return stop("Wildberries не подтвердил связь с карточкой или полный список фотографий.")
	}
	if s.RequireWBVideo && ids.Gallery.Video == "" {
		return stop("Wildberries не подтвердил наличие видео. Галерея не изменялась.")
	}
	matcher := p.galleryMatcher("wb")
	// No upload took place for a protected implicit merge. Its proposed
	// total includes seller photos and is not a submission receipt.
	if s.RequireWBVideo && h.Channel.Gallery == nil {
		if len(h.Images) == 0 || len(s.WBSubmittedPhotos) != 0 || h.PreserveChannelGallery {
			return stop("Проверьте сохранённый выбор фотографий Wildberries.")
		}
		delta, err := matcher.delta(ctx, ids.Gallery.Photos, s.SitePhotos, h.Images)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if len(delta.Removed)+len(delta.Added) > 0 {
			return stop(ce.WBVideoProtected)
		}
		s.Stage = "done"
		count := len(ids.Gallery.Photos)
		s.PhotoCount = &count
		s.PhotoWrite = nil
		return ce.Result{Progress: s, Status: "synced", Message: "Wildberries подтвердил изменения фотографий и наличие видео без перезаписи галереи."}, nil
	}
	issue, err := publicationPhotoIssue(ctx, matcher, *h, ids.Gallery.Photos, s)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	if issue != "" {
		return stop(issue + ". Проверьте галерею в кабинете Wildberries.")
	}
	if !s.WBPhotoMatching && s.SitePhotos != nil {
		changes, err := matcher.delta(ctx, ids.Gallery.Photos, s.SitePhotos, h.Images)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if len(changes.Added) > 0 || len(changes.Removed) > 0 {
			return stop("Состав галереи Wildberries отличается от сохранённого. Проверьте фотографии в кабинете.")
		}
	}
	s.Stage = "done"
	s.Ambiguous = false
	return ce.Result{Progress: s, Status: "synced", Message: "Wildberries подтвердил фотографии связанной карточки."}, nil
}

// WB may return the catalogue's display label for a listing sent without a brand.
func wbBrandMatches(want, actual string) bool {
	return want == actual || want == "" && actual == "Нет бренда" || actual == "" && want == "Нет бренда"
}
