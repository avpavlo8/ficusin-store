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

// Rehosted URLs must match at the requested position, including the cover.
func orderedPhotoIssue(ctx context.Context, matcher *catalogPhotoMatcher, wanted, actual []string) (string, error) {
	if len(actual) != len(wanted) || len(wanted) == 0 {
		return fmt.Sprintf("В карточке %d фото, ожидалось %d", len(actual), len(wanted)), nil
	}
	for i, source := range wanted {
		if matcher.wildberries && !matcher.exactURLs && wbPhotoSlotURL(source) {
			return fmt.Sprintf("Нет сохранённого исходника фото №%d до изменения галереи Wildberries", i+1), nil
		}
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
	if matcher.wildberries && len(s.WBSubmittedPhotos) > 0 {
		return orderedPhotoIssue(ctx, matcher, s.WBSubmittedPhotos, actual)
	}
	if r.Channel.Gallery != nil && !r.PreserveChannelGallery {
		// Previously submitted receipts have no independent copy for a native slot.
		// This also covers a WB CDN alias that was present in the editor baseline.
		if matcher.wildberries && !matcher.exactURLs && r.Channel.GalleryBase != nil {
			for i, source := range r.Images {
				if !wbPhotoSlotURL(source) && slices.Contains(r.Channel.GalleryBase.Photos, source) && slices.Contains(actual, source) {
					return fmt.Sprintf("Нет сохранённого исходника фото №%d до изменения галереи Wildberries", i+1), nil
				}
			}
		}
		return orderedPhotoIssue(ctx, matcher, r.Images, actual)
	}
	return matcher.photoWriteIssue(ctx, actual, s)
}

// Before any replacement, compare the live remote identity and images with
// what the manager saw. A previous successful write can already be visible.
func galleryReplacementConflict(ctx context.Context, matcher *catalogPhotoMatcher, r ce.Request, s ce.Progress, ids ce.RemoteIDs) string {
	if r.Channel.Gallery == nil || r.PreserveChannelGallery {
		return ""
	}
	if r.Channel.GalleryBase == nil && (r.Action == "updating" || r.Action == "link" || r.Action == "update" || r.Action == "resolve") {
		return "Перед заменой галереи откройте текущую карточку площадки и проверьте её фотографии."
	}
	if ids.Gallery == nil || ids.Gallery.Incomplete {
		return "Площадка не вернула полный список фото. Обновите карточку перед заменой галереи."
	}
	before := s.GalleryBefore
	if base := r.Channel.GalleryBase; base != nil {
		if base.ProductID != ids.ProductID || base.OfferID != ids.OfferID {
			return "Изменилась привязка галереи. Откройте актуальную карточку площадки."
		}
		before = &base.Photos
	}
	if before != nil && slices.Equal(*before, ids.Gallery.Photos) {
		return ""
	}

	issue, err := publicationPhotoIssue(ctx, matcher, r, ids.Gallery.Photos, s)
	if err == nil && issue == "" {
		return ""
	}
	return "Галерея площадки изменилась. Откройте актуальные фото и повторите выбор."
}
