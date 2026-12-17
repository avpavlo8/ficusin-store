package photos

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	// Форматы регистрируются ради их декодировщиков: СБИС отдаёт и то, и другое.
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	_ "image/gif"
	_ "image/png"
)

// Size — один из размеров, в которых храним фотографию.
type Size struct {
	Name    string
	MaxSide int
}

// Двух размеров хватает на весь магазин: крупный открывается на карточке
// товара, мелкий стоит в плитке каталога. Третий, совсем маленький, пришлось
// бы тащить через весь фронтенд ради корзины — там и мелкий не тяжёл.
var (
	SizeLarge = Size{Name: "large", MaxSide: 1200}
	SizeCard  = Size{Name: "card", MaxSide: 600}
)

var Sizes = []Size{SizeLarge, SizeCard}

// Fit уменьшает картинку так, чтобы длинная сторона не превышала maxSide.
// Растягивать не станет: увеличенная фотография выглядит хуже исходной.
//
// Считаем средний цвет по площади, а не берём каждый n-й пиксель. При
// уменьшении в пять раз выборка теряет тонкие линии — прожилки на листе
// осыпаются в грязь, — а усреднение их сохраняет.
func Fit(source image.Image, maxSide int) image.Image {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 || maxSide <= 0 {
		return source
	}
	longest := width
	if height > longest {
		longest = height
	}
	if longest <= maxSide {
		return source
	}

	targetWidth := width * maxSide / longest
	targetHeight := height * maxSide / longest
	if targetWidth < 1 {
		targetWidth = 1
	}
	if targetHeight < 1 {
		targetHeight = 1
	}

	target := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	for y := 0; y < targetHeight; y++ {
		fromY := bounds.Min.Y + y*height/targetHeight
		toY := bounds.Min.Y + (y+1)*height/targetHeight
		if toY <= fromY {
			toY = fromY + 1
		}
		for x := 0; x < targetWidth; x++ {
			fromX := bounds.Min.X + x*width/targetWidth
			toX := bounds.Min.X + (x+1)*width/targetWidth
			if toX <= fromX {
				toX = fromX + 1
			}
			var red, green, blue, alpha, count uint64
			for sourceY := fromY; sourceY < toY; sourceY++ {
				for sourceX := fromX; sourceX < toX; sourceX++ {
					r, g, b, a := source.At(sourceX, sourceY).RGBA()
					red += uint64(r)
					green += uint64(g)
					blue += uint64(b)
					alpha += uint64(a)
					count++
				}
			}
			if count == 0 {
				count = 1
			}
			target.Set(x, y, color.RGBA64{
				R: uint16(red / count),
				G: uint16(green / count),
				B: uint16(blue / count),
				A: uint16(alpha / count),
			})
		}
	}
	return target
}

// Prepare разбирает исходный файл и возвращает готовый к отправке JPEG.
func Prepare(raw []byte, maxSide int) ([]byte, error) {
	source, err := Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("не разобрать изображение: %w", err)
	}
	return encodeJPEG(Fit(source, maxSide))
}

// ProductCopies decodes and orients a product upload once for both storefront sizes.
func ProductCopies(raw []byte) (card, large []byte, err error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	// Bound the decoded allocation independently of the compressed upload size.
	const maxPixels = 64_000_000
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxPixels/config.Height {
		return nil, nil, fmt.Errorf("разрешение фотографии превышает 64 Мп")
	}
	source, err := Decode(raw)
	if err != nil {
		return nil, nil, err
	}
	preview := fitProductPhoto(source, SizeLarge.MaxSide)
	large, err = encodeJPEG(preview)
	if err != nil {
		return nil, nil, err
	}
	if preview.Bounds().Dx() <= SizeCard.MaxSide && preview.Bounds().Dy() <= SizeCard.MaxSide {
		return large, large, nil
	}
	card, err = encodeJPEG(fitProductPhoto(preview, SizeCard.MaxSide))
	return card, large, err
}

func fitProductPhoto(source image.Image, maxSide int) image.Image {
	bounds := source.Bounds()
	original := bounds
	longest := max(bounds.Dx(), bounds.Dy())
	if longest <= maxSide {
		return source
	}
	// Halve large originals first. This limits the intermediate buffer of
	// the final bilinear filter and averages neighbouring pixels at each step.
	for max(bounds.Dx(), bounds.Dy()) > 2*maxSide {
		half := image.NewRGBA(image.Rect(0, 0, max(1, bounds.Dx()/2), max(1, bounds.Dy()/2)))
		draw.ApproxBiLinear.Scale(half, half.Bounds(), source, bounds, draw.Src, nil)
		source, bounds = half, half.Bounds()
	}
	resized := image.NewRGBA(image.Rect(0, 0, max(1, original.Dx()*maxSide/longest), max(1, original.Dy()*maxSide/longest)))
	// Exact 2:1 copies can average four neighbours directly without
	// allocating the full intermediate floating-point image.
	if bounds.Dx() == 2*resized.Bounds().Dx() && bounds.Dy() == 2*resized.Bounds().Dy() {
		draw.ApproxBiLinear.Scale(resized, resized.Bounds(), source, bounds, draw.Src, nil)
	} else {
		draw.BiLinear.Scale(resized, resized.Bounds(), source, bounds, draw.Src, nil)
	}
	return resized
}

func encodeJPEG(source image.Image) ([]byte, error) {
	var out bytes.Buffer
	// Восемьдесят два — граница, за которой глаз перестаёт замечать разницу,
	// а вес растёт заметно.
	if err := jpeg.Encode(&out, source, &jpeg.Options{Quality: 82}); err != nil {
		return nil, fmt.Errorf("не собрать JPEG: %w", err)
	}
	return out.Bytes(), nil
}
