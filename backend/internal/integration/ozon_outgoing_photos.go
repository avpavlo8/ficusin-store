package integration

import ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"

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
