package integration

import (
	"image"
	"image/color"
	"testing"
)

func TestWBCurrentBalanceRequiresDetailAndColour(t *testing.T) {
	sample := func() catalogPhotoSample {
		return catalogPhotoSample{width: 3, height: 4, pixels: image.NewRGBA(image.Rect(0, 0, catalogPhotoSampleSize, catalogPhotoSampleSize))}
	}
	a, b := sample(), sample()
	for y := 0; y < catalogPhotoSampleSize; y++ {
		for x := 0; x < catalogPhotoSampleSize; x++ {
			v := uint8(40 + (x*31+y*73)%155)
			k := uint8((int(v)-110)*117/100 + 110)
			a.pixels.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
			b.pixels.SetRGBA(x, y, color.RGBA{R: k + 6, G: k + 4, B: k - 5, A: 255})
		}
	}
	if wbContrastMatch(a, b) {
		t.Fatal("fixture accepted by edit-time matching")
	}
	if score, ok := wbCurrentBalance(a, b); !ok || score < .999 {
		t.Fatal("adjusted thumbnail rejected", score)
	}
	for i := 0; i < len(b.pixels.Pix); i += 4 {
		b.pixels.Pix[i] += 15
	}
	if _, ok := wbCurrentBalance(a, b); ok {
		t.Fatal("different colour accepted")
	}
	for i := 0; i < len(b.pixels.Pix); i += 4 {
		b.pixels.Pix[i] -= 15
	}
	for y := 4; y < 9; y++ {
		for x := 8; x < 13; x++ {
			b.pixels.SetRGBA(x, y, color.RGBA{R: 70, G: 134, B: 203, A: 255})
		}
	}
	if _, ok := wbCurrentBalance(a, b); ok {
		t.Fatal("changed details accepted")
	}
	if _, ok := wbCurrentBalance(sample(), sample()); ok {
		t.Fatal("blank frames accepted")
	}
}
