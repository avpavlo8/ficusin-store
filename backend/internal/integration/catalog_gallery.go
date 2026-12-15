package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"
	"slices"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/photos"
	"golang.org/x/image/draw"
)

type catalogGalleryChanges struct {
	Removed []int
	Added   []string
}

func (c catalogGalleryChanges) apply(current []string) []string {
	out := make([]string, 0, len(current)-len(c.Removed)+len(c.Added))
	for i, photo := range current {
		if !slices.Contains(c.Removed, i) {
			out = append(out, photo)
		}
	}
	return append(out, c.Added...)
}

func catalogSitePhotoDelta(baseline *ce.SitePhotoBaseline, after []string) (removed, added []string) {
	var before, unmanaged []string
	if baseline != nil {
		before, unmanaged = baseline.Before, baseline.Unmanaged
	}
	for _, source := range before {
		if !slices.Contains(after, source) && !slices.Contains(unmanaged, source) {
			removed = append(removed, source)
		}
	}
	for _, source := range after {
		if !slices.Contains(before, source) {
			added = append(added, source)
		}
	}
	return
}

func (matcher *catalogPhotoMatcher) delta(ctx context.Context, current []string, baseline *ce.SitePhotoBaseline, after []string) (catalogGalleryChanges, error) {
	removed, added := catalogSitePhotoDelta(baseline, after)
	changes := catalogGalleryChanges{}
	indices, err := matcher.removedIndices(ctx, current, removed)
	if err != nil {
		return changes, err
	}
	changes.Removed = indices
	for _, source := range added {
		matches, err := matcher.presence(ctx, source, current)
		if err != nil {
			return changes, err
		}
		if slices.ContainsFunc(matches, func(i int) bool { return !slices.Contains(changes.Removed, i) }) {
			continue
		}
		changes.Added = append(changes.Added, source)
	}
	return changes, nil
}

// Keep the first occurrence, including the current cover. An ambiguous visual
// match is not enough to drop a photo from a seller's gallery.
func (matcher *catalogPhotoMatcher) distinctInOrder(ctx context.Context, photos []string) ([]string, error) {
	unique := make([]string, 0, len(photos))
	for _, photo := range photos {
		if slices.Contains(unique, photo) {
			continue
		}
		matches, err := matcher.matches(ctx, photo, unique)
		if err != nil {
			return nil, err
		}
		if len(matches) != 1 {
			unique = append(unique, photo)
		}
	}
	return unique, nil
}

// A full implicit merge must never evict a seller photo. Deduplicate only
// identical seller URLs. Visual similarity alone cannot transfer ownership.
func (matcher *catalogPhotoMatcher) fillOzonGallery(ctx context.Context, live *ce.RemoteGallery, additions []string) ([]string, int, error) {
	if live == nil || live.Incomplete || live.PrimaryPhoto == "" || len(live.Photos) == 0 || live.Photos[0] != live.PrimaryPhoto {
		return nil, 0, errors.New("Ozon не подтвердил обложку и полный состав галереи")
	}
	out := make([]string, 0, ozonCatalogPhotoLimit)
	for _, src := range live.Photos {
		if src == "" {
			return nil, 0, errors.New("Ozon вернул пустой адрес фотографии")
		}
		if !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	if len(out) > ozonCatalogPhotoLimit {
		return nil, 0, errors.New("В текущей галерее Ozon больше 15 разных фотографий. Автоматический отбор остановлен")
	}
	return matcher.appendAvailable(ctx, out, additions, ozonCatalogPhotoLimit)
}

// Keep all live slots in seller order. Never use a visual match to remove a seller image.
func (matcher *catalogPhotoMatcher) appendAvailable(ctx context.Context, live, additions []string, limit int) ([]string, int, error) {
	if len(live) == 0 || len(live) > limit || slices.Contains(live, "") {
		return nil, 0, errors.New("Не подтверждён полный список фотографий площадки")
	}
	out := slices.Clone(live)
	unique, err := matcher.distinctInOrder(ctx, additions)
	if err != nil {
		return nil, 0, err
	}
	omitted := 0
	for _, src := range unique {
		matches, err := matcher.presence(ctx, src, out)
		if err != nil {
			return nil, 0, err
		}
		if len(matches) > 0 {
			continue
		}
		if len(out) == limit {
			omitted++
			continue
		}
		out = append(out, src)
	}
	return out, omitted, nil
}

func (matcher *catalogPhotoMatcher) removedIndices(ctx context.Context, current, removed []string) ([]int, error) {
	var indices []int
	for _, source := range removed {
		matches, err := matcher.matches(ctx, source, current)
		if err != nil {
			return nil, err
		}
		if len(matches) > 1 || len(matches) == 1 && slices.Contains(indices, matches[0]) {
			return nil, errors.New("Найдено несколько совпадений фотографий. Состав галереи на площадке требует проверки")
		}
		if len(matches) == 1 {
			indices = append(indices, matches[0])
		}
	}
	return indices, nil
}

const catalogPhotoSampleSize = 24

type catalogPhotoSample struct {
	square, portrait   *catalogPhotoSample
	readCrop, wbDetail *image.RGBA
	width, height      int
	pixels             *image.RGBA
}
type catalogPhotoMatcher struct {
	readPortrait   bool
	readCropSource string
	wbStorage      wbPhotoStorage
	exactURLs      bool
	flowwow        bool
	client         *http.Client
	cache          map[string]catalogPhotoSample
	wildberries    bool
}

func newCatalogPhotoMatcher(client *http.Client) *catalogPhotoMatcher {
	if client == nil {
		client = newSabyEditorImageClient()
	}
	return &catalogPhotoMatcher{client: client, cache: map[string]catalogPhotoSample{}}
}

// The mock seller returns submitted URLs verbatim. It never fetches or rehosts photos.
func (p *CatalogPublisher) galleryMatcher(channel string) *catalogPhotoMatcher {
	m := newCatalogPhotoMatcher(p.photoClient)
	m.wildberries = channel == "wb"
	m.wbStorage = p.WBPhotoStorage
	m.exactURLs = p.Mock
	return m
}

func (m *catalogPhotoMatcher) matches(ctx context.Context, source string, candidates []string) ([]int, error) {
	var exact []int
	for i, candidate := range candidates {
		if candidate == source {
			exact = append(exact, i)
		}
	}
	if len(exact) > 0 || len(candidates) == 0 || m.exactURLs {
		return exact, nil
	}
	want, err := m.sample(ctx, source)
	if err != nil {
		return nil, err
	}
	var similar []int
	for i, candidate := range candidates {
		got, err := m.sample(ctx, candidate)
		if err != nil {
			return nil, err
		}
		if want.equivalent(got, m.wildberries) {
			similar = append(similar, i)
		}
	}
	return similar, nil
}

func (m *catalogPhotoMatcher) sample(ctx context.Context, source string) (catalogPhotoSample, error) {
	if cached, ok := m.cache[source]; ok {
		return cached, nil
	}
	if len(m.cache) >= 100 {
		return catalogPhotoSample{}, errors.New("Слишком много фотографий для безопасной сверки галереи")
	}
	raw, _, err := downloadSabyEditorImage(ctx, m.client, source)
	if err != nil {
		return catalogPhotoSample{}, fmt.Errorf("Не удалось сверить фотографии площадки: %w", err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 25_000_000 {
		return catalogPhotoSample{}, errors.New("Не удалось проверить размер фотографии площадки")
	}
	img, err := photos.Decode(raw)
	if err != nil {
		return catalogPhotoSample{}, errors.New("Не удалось прочитать фотографию при сверке галереи площадки")
	}
	b := img.Bounds()
	if m.wildberries {
		b = wildberriesPhotoContentBounds(img)
	}
	sample := catalogPhotoSample{width: b.Dx(), height: b.Dy(), pixels: image.NewRGBA(image.Rect(0, 0, catalogPhotoSampleSize, catalogPhotoSampleSize))}
	draw.BiLinear.Scale(sample.pixels, sample.pixels.Bounds(), img, b, draw.Src, nil)
	if m.readCropSource == source && source != "" && min(b.Dx(), b.Dy()) >= 48 {
		const side = 192
		long := max(b.Dx(), b.Dy())
		w, h := side*b.Dx()/long, side*b.Dy()/long
		if min(w, h) >= side/2 {
			sample.readCrop = image.NewRGBA(image.Rect(0, 0, w, h))
			draw.BiLinear.Scale(sample.readCrop, sample.readCrop.Bounds(), img, b, draw.Src, nil)
			if m.wildberries {
				sample.wbDetail = image.NewRGBA(image.Rect(0, 0, 2*w, 2*h))
				draw.BiLinear.Scale(sample.wbDetail, sample.wbDetail.Bounds(), img, b, draw.Src, nil)
			}
		}
	}
	if m.flowwow && b.Dx() != b.Dy() {
		side := min(b.Dx(), b.Dy())
		x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
		square := catalogPhotoSample{width: side, height: side, pixels: image.NewRGBA(sample.pixels.Bounds())}
		draw.BiLinear.Scale(square.pixels, square.pixels.Bounds(), img, image.Rect(x, y, x+side, y+side), draw.Src, nil)
		sample.square = &square
	}
	// Seller portrait crops are evidence only for a read-only comparison.
	// Never use a cropped match to delete, reorder or overwrite an image.
	if m.readPortrait && m.wildberries {
		w, h := min(b.Dx(), b.Dy()*3/4), min(b.Dy(), b.Dx()*4/3)
		if w > 0 && h > 0 && (w != b.Dx() || h != b.Dy()) {
			x, y := b.Min.X+(b.Dx()-w)/2, b.Min.Y+(b.Dy()-h)/2
			portrait := catalogPhotoSample{width: w, height: h, pixels: image.NewRGBA(sample.pixels.Bounds())}
			draw.BiLinear.Scale(portrait.pixels, portrait.pixels.Bounds(), img, image.Rect(x, y, x+w, y+h), draw.Src, nil)
			sample.portrait = &portrait
		}
	}
	m.cache[source] = sample
	return sample, nil
}

func (a catalogPhotoSample) equivalent(b catalogPhotoSample, wildberries bool) bool {
	// Accept normal resize and recompression, with conservative tolerances
	// for colour and aspect ratio. Cropped/edited photos are distinct.
	crossA, crossB := int64(a.width)*int64(b.height), int64(b.width)*int64(a.height)
	if (max(crossA, crossB)-min(crossA, crossB))*100 > 2*max(crossA, crossB) {
		return false
	}
	var total, outliers int
	for i, x := range a.pixels.Pix {
		y := b.pixels.Pix[i]
		diff := max(int(x), int(y)) - min(int(x), int(y))
		total += diff
		if diff > 12 {
			outliers++
		}
	}
	n := len(a.pixels.Pix)
	if wildberries {
		// WB recompresses to WebP and makes small shifts to the same image.
		// A size/aspect match and a unique pixel match are still required.
		return total <= 5*n && outliers*100 <= 9*n
	}
	return total <= 3*n && outliers*100 <= n
}

// Compare positions directly when the seller API preserves the submitted URLs or order.
func flowwowGalleryIssue(ctx context.Context, matcher *catalogPhotoMatcher, expected, actual []string) string {
	if len(expected) == 0 {
		return "В отправленной галерее Flowwow нет фотографий"
	}
	if len(expected) != len(actual) {
		return fmt.Sprintf("В карточке Flowwow %d фото, ожидалось %d", len(actual), len(expected))
	}

	for i, source := range expected {
		if actual[i] == source {
			continue
		}
		if slices.Contains(expected, actual[i]) {
			return fmt.Sprintf("В карточке Flowwow изменён порядок фото, начиная с №%d", i+1)
		}
		wanted, err := matcher.sample(ctx, source)
		if err != nil {
			return fmt.Sprintf("Не удалось прочитать фото сайта №%d для сверки с Flowwow", i+1)
		}
		returned, err := matcher.sample(ctx, actual[i])
		if err != nil {
			return fmt.Sprintf("Не удалось прочитать фото Flowwow №%d для сверки", i+1)
		}
		if !wanted.equivalent(returned, false) && (wanted.square == nil || !wanted.square.equivalent(returned, false)) {
			return fmt.Sprintf("В карточке Flowwow пока отличается фото №%d", i+1)
		}
	}
	return ""
}

func catalogPhotoWriteConfirmed(ctx context.Context, client *http.Client, actual []string, progress ce.Progress) (bool, error) {
	issue, err := newCatalogPhotoMatcher(client).photoWriteIssue(ctx, actual, progress)
	return issue == "", err
}

func (matcher *catalogPhotoMatcher) photoWriteIssue(ctx context.Context, actual []string, progress ce.Progress) (string, error) {
	if progress.PhotoCount == nil {
		return "", nil
	}
	if len(actual) != *progress.PhotoCount {
		return fmt.Sprintf("В карточке %d фото, ожидалось %d", len(actual), *progress.PhotoCount), nil
	}
	for i, source := range progress.PhotoWrite {
		matches, err := matcher.matches(ctx, source, actual)
		if err != nil {
			return fmt.Sprintf("Не удалось сверить отправленное фото №%d", i+1), err
		}
		if len(matches) == 0 {
			return fmt.Sprintf("В карточке пока не найдено отправленное фото №%d", i+1), nil
		}
	}
	return "", nil
}

func catalogPhotoURLs(raw any) ([]string, bool) {
	var urls []string
	switch value := raw.(type) {
	case string:
		if value != "" {
			urls = append(urls, value)
		}
	case []any:
		for _, item := range value {
			switch photo := item.(type) {
			case string:
				if photo != "" {
					urls = append(urls, photo)
					continue
				}
			case map[string]any:
				for _, key := range []string{"big", "url", "file_name"} {
					if url, ok := photo[key].(string); ok && url != "" {
						urls = append(urls, url)
						break
					}
				}
			}
		}
		return urls, len(urls) == len(value)
	case nil:
	default:
		return nil, false
	}
	return urls, true
}
