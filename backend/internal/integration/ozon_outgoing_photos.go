package integration

import (
	"context"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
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
