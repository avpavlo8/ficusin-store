package integration

import (
	"context"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"slices"
)

func ozonOutgoingPhotos(r ce.Request) ce.Request {
	before := len(r.Images)
	r.Images = ce.OzonPhotos(r.Images)
	if r.Channel.Gallery != nil {
		urls := ce.OzonPhotos(*r.Channel.Gallery)
		r.Channel.Gallery = &urls
	}
	if before > 0 && len(r.Images) == 0 && (r.Action == "update" || r.Action == "updating") {
		r.PreserveChannelGallery = true
		r.Channel.Gallery, r.Channel.GalleryBase = nil, nil
	}
	return r
}

// A seller may have corrected an old rejection in the cabinet. Compare the
// approved photos in order, but retain the original task receipt verbatim.
func (p *CatalogPublisher) verifyOzonModeration(ctx context.Context, s ce.Progress) (ce.Result, error) {
	check := s
	if len(s.CheckSitePhotos) > 0 {
		// Check the fresh selection below against two live snapshots, never
		// the size of the old merged gallery. Keep the write receipt intact.
		check.PhotoCount = nil
		r := *s.UpdateRequest
		r.PreserveChannelGallery = true
		result, err := p.verifyEditorGalleryOnSave(ctx, "ozon", r, check)
		result.Progress = s
		return result, err
	}
	check.PhotoWrite = ce.OzonPhotos(s.PhotoWrite)
	if omitted := len(s.PhotoWrite) - len(check.PhotoWrite); omitted > 0 && s.PhotoCount != nil {
		count := *s.PhotoCount - omitted
		if count <= 0 {
			return ce.Result{Progress: s, Status: "needs_attention", Message: "Проверьте обложку и состав галереи Ozon после модерации."}, nil
		}
		check.PhotoCount = &count
	}
	if s.SitePhotos != nil {
		base := *s.SitePhotos
		base.Before = ce.OzonPhotos(base.Before)
		check.SitePhotos = &base
	}
	result, err := p.verifyEditorGalleryOnSave(ctx, "ozon", ozonOutgoingPhotos(*s.UpdateRequest), check)
	result.Progress = s
	return result, err
}

// Moderation may remove seller-only photos. Every current site photo still
// needs its own match, including when there are no free slots. The seller's
// cover must be identified and remain unchanged throughout the readback.
func ozonCurrentSelectionIssue(ctx context.Context, m *catalogPhotoMatcher, s ce.Progress, first, second *ce.RemoteGallery) (string, error) {
	if first == nil || second == nil || first.Incomplete || second.Incomplete || len(first.Photos) == 0 || slices.Contains(first.Photos, "") ||
		first.PrimaryPhoto == "" || first.PrimaryPhoto != first.Photos[0] || first.PrimaryPhoto != second.PrimaryPhoto || !slices.Equal(first.Photos, second.Photos) {
		return "Ozon не подтвердил обложку и стабильный состав галереи после модерации.", nil
	}
	var cover string
	if s.GalleryBefore != nil && len(*s.GalleryBefore) > 0 {
		cover = (*s.GalleryBefore)[0]
	} else if s.OzonSelectPhotos && len(s.PhotoWrite) > 0 {
		cover = s.PhotoWrite[0]
	}
	if cover != "" {
		hits, err := m.presence(ctx, cover, first.Photos[:1])
		if err != nil {
			return "", err
		}
		if len(hits) == 0 {
			return "Обложка Ozon изменилась после модерации. Проверьте её в кабинете.", nil
		}
	}
	remaining := slices.Clone(first.Photos)
	for i, src := range s.CheckSitePhotos {
		hits, err := ozonReadOnlyPhotoMatches(ctx, m, src, remaining)
		if err != nil {
			return "", err
		}
		if len(hits) == 0 {
			return fmt.Sprintf("Среди %d фото Ozon не найдено фото сайта №%d. Галерея не изменялась.", len(first.Photos), i+1), nil
		}
		remaining = slices.Delete(remaining, hits[0], hits[0]+1)
	}
	return "", nil
}

// Ozon can render a site photo as a square or portrait crop. This fallback
// is only evidence of presence after moderation. Never apply it to a seller
// cover identity check, a gallery replacement, or a proposed deletion.
func ozonReadOnlyPhotoMatches(ctx context.Context, m *catalogPhotoMatcher, src string, remaining []string) ([]int, error) {
	m.readCropSource = src
	hits, err := m.presence(ctx, src, remaining)
	m.readCropSource = ""
	if err != nil || len(hits) > 0 || m.exactURLs || len(remaining) == 0 {
		return hits, err
	}
	source, err := m.sample(ctx, src)
	if err != nil {
		return nil, err
	}
	samples := make([]catalogPhotoSample, len(remaining))
	for i, photo := range remaining {
		samples[i], err = m.sample(ctx, photo)
		if err != nil {
			return nil, err
		}
	}
	for _, portrait := range []bool{false, true} {
		if i, ok := currentShiftedCrop(ctx, source, samples, portrait); ok {
			return []int{i}, nil
		}
	}
	return nil, ctx.Err()
}
