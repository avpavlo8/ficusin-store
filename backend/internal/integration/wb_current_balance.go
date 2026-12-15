package integration

import (
	"golang.org/x/image/draw"
	"image"
	"math"
)

// The WB thumbnail pipeline can adjust contrast and white balance after
// cropping. Compare aligned luminance at the original 0.999 correlation
// threshold, then independently require bounded RGB changes throughout.
// This is an existence check only, never evidence of photo ownership.
func wbCurrentBalance(a, b catalogPhotoSample) (float64, bool) {
	if a.pixels == nil || b.pixels == nil || len(a.pixels.Pix) != len(b.pixels.Pix) || len(a.pixels.Pix) != 4*catalogPhotoSampleSize*catalogPhotoSampleSize {
		return 0, false
	}
	x, y := a.pixels.Pix, b.pixels.Pix
	var sx, sy, xx, yy, xy, delta float64
	var channels [3]float64
	n := float64(len(x) / 4)
	for i := 0; i < len(x); i += 4 {
		if x[i+3] != 255 || y[i+3] != 255 {
			return 0, false
		}
		u := .2126*float64(x[i]) + .7152*float64(x[i+1]) + .0722*float64(x[i+2])
		v := .2126*float64(y[i]) + .7152*float64(y[i+1]) + .0722*float64(y[i+2])
		sx += u
		sy += v
		xx += u * u
		yy += v * v
		xy += u * v
		for k := range channels {
			d := float64(y[i+k]) - float64(x[i+k])
			channels[k] += d
			delta += math.Abs(d)
		}
	}
	vx, vy := n*xx-sx*sx, n*yy-sy*sy
	if min(vx, vy) <= 400*n*n || delta > 20*3*n {
		return 0, false
	}
	score := (n*xy - sx*sy) / math.Sqrt(vx*vy)
	if score < .999 {
		return score, false
	}
	scale := math.Sqrt(vy / vx)
	if scale < .8 || scale > 1.25 {
		return 0, false
	}
	for _, d := range channels {
		if math.Abs(d) > 12*n {
			return 0, false
		}
	}
	var residual [3]float64
	var outliers int
	for i := 0; i < len(x); i += 4 {
		for k := range channels {
			d := float64(y[i+k]) - float64(x[i+k]) - channels[k]/n - (scale-1)*(float64(x[i+k])-sx/n)
			if math.Abs(d) > 16 {
				outliers++
			}
			residual[k] += d * d
		}
	}
	return score, outliers*100 <= 3*int(n) && max(residual[0], residual[1], residual[2]) <= 36*n
}

// Refine a single near match at twice the spatial resolution. The coarse
// score only selects a search window. Confirmation uses the full test.
func wbRefineCurrentCrop(detail *image.RGBA, coarse image.Rectangle, target catalogPhotoSample) bool {
	probe := catalogPhotoSample{pixels: image.NewRGBA(image.Rect(0, 0, catalogPhotoSampleSize, catalogPhotoSampleSize))}
	for h := 2*coarse.Dy() - 3; h <= 2*coarse.Dy()+3; h++ {
		w := (h*3 + 2) / 4
		for x := 2*coarse.Min.X - 2; x <= 2*coarse.Min.X+2; x++ {
			for y := 2*coarse.Min.Y - 2; y <= 2*coarse.Min.Y+2; y++ {
				rect := image.Rect(x, y, x+w, y+h)
				if !rect.In(detail.Bounds()) {
					continue
				}
				draw.BiLinear.Scale(probe.pixels, probe.pixels.Bounds(), detail, rect, draw.Src, nil)
				if _, ok := wbCurrentBalance(probe, target); ok {
					return true
				}
			}
		}
	}
	return false
}
