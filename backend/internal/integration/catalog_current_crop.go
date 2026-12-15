package integration

import (
	"context"
	"image"

	"golang.org/x/image/draw"
)

// Seller thumbnails can shift a square (Flowwow) or 3:4 (WB, Ozon) crop and
// adjust contrast. Only the read-only gallery check may use this evidence.
// Never feed the search results into omission, deletion or replacement.
func currentShiftedCrop(ctx context.Context, source catalogPhotoSample, candidates []catalogPhotoSample, portrait bool) (int, bool) {
	return currentCropProof(ctx, source, candidates, portrait, false)
}

func currentCropProof(ctx context.Context, source catalogPhotoSample, candidates []catalogPhotoSample, portrait, wb bool) (int, bool) {
	if source.readCrop == nil {
		return 0, false
	}
	wide, tall := 1, 1
	if portrait {
		wide, tall = 3, 4
	}
	var indices []int
	for n, candidate := range candidates {
		x, y := candidate.width*tall, candidate.height*wide
		if min(x, y) > 0 && (max(x, y)-min(x, y))*100 <= max(x, y) {
			indices = append(indices, n)
		}
	}
	if len(indices) == 0 {
		return 0, false
	}
	b := source.readCrop.Bounds()
	maxW, maxH := min(b.Dx(), b.Dy()*wide/tall), min(b.Dy(), b.Dx()*tall/wide)
	probe := catalogPhotoSample{width: wide, height: tall, pixels: image.NewRGBA(image.Rect(0, 0, catalogPhotoSampleSize, catalogPhotoSampleSize))}
	// Work on a bounded preview, not on the original multi-megapixel image.
	// Seller portraits can have a second zoom after the 3:4 fit.
	// Keep the square search narrow and the pixel thresholds unchanged.
	scales := []int{100, 98, 96}
	if portrait {
		scales = append(scales, 94, 92, 90)
	}
	best, at := .995, -1
	var coarse image.Rectangle
	for _, scale := range scales {
		w, h := (maxW*scale+50)/100, (maxH*scale+50)/100
		cx, cy := (b.Dx()-w)/2, (b.Dy()-h)/2
		for y := max(0, cy-h/8); y <= min(b.Dy()-h, cy+h/8); y++ {
			if ctx.Err() != nil {
				return 0, false
			}
			for x := max(0, cx-w/8); x <= min(b.Dx()-w, cx+w/8); x++ {
				draw.BiLinear.Scale(probe.pixels, probe.pixels.Bounds(), source.readCrop, image.Rect(x, y, x+w, y+h), draw.Src, nil)
				for _, n := range indices {
					if wbContrastMatch(probe, candidates[n]) {
						return n, true
					}
					if wb {
						score, ok := wbCurrentBalance(probe, candidates[n])
						if ok {
							return n, true
						}
						if score > best {
							best, at, coarse = score, n, image.Rect(x, y, x+w, y+h)
						}
					}
				}
			}
		}
	}
	if at >= 0 && source.wbDetail != nil && ctx.Err() == nil && wbRefineCurrentCrop(source.wbDetail, coarse, candidates[at]) {
		return at, true
	}
	return 0, false
}
