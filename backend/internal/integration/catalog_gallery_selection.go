package integration

import (
	"context"
	"fmt"
	"slices"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func completeEditorGallery(g *ce.RemoteGallery) *[]string {
	if g == nil || g.Incomplete {
		return nil
	}
	photos := append([]string{}, g.Photos...)
	return &photos
}

// A WB slot identifies a position. Only a source saved before submission
// can prove what the seller selected for that position.
func missingWBOriginal(wanted []string, baseline *ce.GalleryBaseline) string {
	for i, source := range wanted {
		if IsWBPhotoSlotURL(source) || baseline != nil && slices.Contains(baseline.Photos, source) {
			return fmt.Sprintf("Нет сохранённого исходника фото №%d. Проверьте этот кадр в кабинете Wildberries.", i+1)
		}
	}
	return ""
}

// New submissions have immutable sources. Old receipts must be checked
// locally before polling WB, even if its gallery is still incomplete.
func wbReceiptPhotoWarning(r ce.Request, s ce.Progress) string {
	if s.UpdateRequest != nil {
		r = *s.UpdateRequest
	}
	switch s.Stage {
	case "price":
		if r.Action != "updating" {
			return "" // A new card still needs its price submitted.
		}
	case ce.GalleryConflictStage:
		if s.PhotoCount == nil {
			return "" // A conflict detected before submission has no photo receipt.
		}
	case "price-readback", ce.WBLinkedGalleryReadback, "verify-gallery-on-save", "wb-media-readback":
	default:
		return ""
	}
	if len(s.WBSubmittedPhotos) > 0 {
		return missingWBOriginal(s.WBSubmittedPhotos, nil)
	}
	if s.Stage != "wb-media-readback" && (r.PreserveChannelGallery || r.Channel.Gallery == nil) {
		return ""
	}
	return missingWBOriginal(r.Images, r.Channel.GalleryBase)
}

// Rehosted URLs must match at the requested position, including the cover.
func orderedPhotoIssue(ctx context.Context, matcher *catalogPhotoMatcher, wanted, actual []string) (string, error) {
	if matcher.wildberries && !matcher.exactURLs {
		if issue := missingWBOriginal(wanted, nil); issue != "" {
			return issue, nil
		}
	}
	if len(actual) != len(wanted) || len(wanted) == 0 {
		return fmt.Sprintf("В карточке %d фото, ожидалось %d", len(actual), len(wanted)), nil
	}
	for i, source := range wanted {
		if source == actual[i] {
			continue
		}
		issue := fmt.Sprintf("Площадка пока не подтвердила фото №%d в выбранном порядке", i+1)
		if !matcher.wildberries && slices.Contains(wanted, actual[i]) {
			return issue, nil
		}
		matches, err := matcher.matches(ctx, source, actual[i:i+1])
		if err != nil || len(matches) == 0 {
			return issue, err
		}
	}
	return "", nil
}

func publicationPhotoIssue(ctx context.Context, matcher *catalogPhotoMatcher, r ce.Request, actual []string, s ce.Progress) (string, error) {
	if s.OzonSelectPhotos && len(s.PhotoWrite) > 0 && len(actual) > 0 {
		coverMatches, err := matcher.matches(ctx, s.PhotoWrite[0], actual[:1])
		if err != nil {
			return "", err
		}
		if len(coverMatches) != 1 {
			return "Ozon не подтвердил прежнюю обложку", nil
		}
	}

	if matcher.wildberries && len(s.WBSubmittedPhotos) > 0 {
		return orderedPhotoIssue(ctx, matcher, s.WBSubmittedPhotos, actual)
	}
	if r.Channel.Gallery != nil && !r.PreserveChannelGallery {
		if matcher.wildberries && !matcher.exactURLs && r.Channel.GalleryBase != nil {
			if issue := missingWBOriginal(r.Images, r.Channel.GalleryBase); issue != "" {
				return issue, nil
			}
		}
		return orderedPhotoIssue(ctx, matcher, r.Images, actual)
	}
	return matcher.photoWriteIssue(ctx, actual, s)
}

const wbGalleryRecovery = "Откройте карточку товара заново, проверьте актуальные фото Wildberries и сохраните нужную галерею."

// Before any replacement, compare the live remote identity and images with
// what the manager saw. A previous successful write can already be visible.
func galleryReplacementConflict(ctx context.Context, matcher *catalogPhotoMatcher, r ce.Request, s ce.Progress, ids ce.RemoteIDs) (string, error) {
	if r.Channel.Gallery == nil || r.PreserveChannelGallery {
		return "", nil
	}
	if r.Channel.GalleryBase == nil && (r.Action == "updating" || r.Action == "link" || r.Action == "update" || r.Action == "resolve") {
		return "Перед заменой галереи откройте текущую карточку площадки и проверьте её фотографии.", nil
	}
	if ids.Gallery == nil || ids.Gallery.Incomplete {
		return "Площадка не вернула полный список фото. Обновите карточку перед заменой галереи.", nil
	}
	before := s.GalleryBefore
	if base := r.Channel.GalleryBase; base != nil {
		if base.ProductID != ids.ProductID || base.OfferID != ids.OfferID {
			return "Изменилась привязка галереи. Откройте актуальную карточку площадки.", nil
		}
		before = &base.Photos
	}
	var changedPosition int
	if before != nil && slices.Equal(*before, ids.Gallery.Photos) {
		base := r.Channel.GalleryBase
		if base == nil || base.PhotoSources == nil || len(*before) == 0 {
			return "", nil
		}
		position, err := matcher.changedWBPhoto(ctx, base.PhotoSources, ids.Gallery.Photos)
		if err != nil {
			return "", err
		}
		changedPosition = position
		if position == 0 {
			return "", nil
		}
	}

	issue, err := publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, s)
	if err == nil && issue == "" {
		return "", nil
	}
	if matcher.wildberries {
		if err != nil {
			return "", err
		}
		if changedPosition != 0 {
			return fmt.Sprintf("Фото Wildberries №%d изменилось после выбора галереи. %s", changedPosition, wbGalleryRecovery), nil
		}
		return "Галерея Wildberries изменилась после выбора. " + wbGalleryRecovery, nil
	}
	return "Галерея площадки изменилась. Откройте актуальные фото и повторите выбор.", nil
}
