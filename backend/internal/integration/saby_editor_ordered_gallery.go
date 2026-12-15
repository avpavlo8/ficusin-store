package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func sabyGalleryBaseHash(card *sabyEditorNativeRecord) (string, error) {
	selected, err := card.selectFields(map[string]json.RawMessage{"ImageData": card.value("ImageData")})
	if err != nil {
		return "", err
	}
	return sabyEditorBaselineHash(card, selected)
}

func (p *SabyEditorPublisher) sabyOrderedGallery(ctx context.Context, card *sabyEditorNativeRecord, wanted []string) (sabyEditorGalleryDelta, error) {
	var plan sabyEditorGalleryDelta
	set, err := parseSabyEditorNativeRecordSet(card.value("ImageData"))
	if err != nil {
		return plan, err
	}
	plan.BaseHash, err = sabyGalleryBaseHash(card)
	if err != nil {
		return plan, err
	}
	order := make([]string, len(wanted))
	plan.Order = &order
	ids, urls := make([]string, len(set.rows)), make([]string, len(set.rows))
	for i := range set.rows {
		if json.Unmarshal(set.cell(i, "id"), &ids[i]) != nil || ids[i] == "" || slices.Contains(ids[:i], ids[i]) {
			return plan, errors.New("СБИС не вернул уникальные идентификаторы фотографий")
		}
		_ = json.Unmarshal(set.cell(i, "fullUrl"), &urls[i])
		if !strings.HasPrefix(urls[i], "https://") {
			_ = json.Unmarshal(set.cell(i, "url"), &urls[i])
		}
	}
	// CDN matching is optional. Give the entire gallery a single budget;
	// definitive source uploads happen in the worker's separate media steps.
	compare, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	matcher := newCatalogPhotoMatcher(p.ImageClient)
	for i, id := range ids {
		if sabyEditorImageEditable(set, i) {
			continue
		}
		var master bool
		if i >= len(wanted) || json.Unmarshal(set.cell(i, "isMaster"), &master) != nil || master != (i == 0) {
			return plan, errors.New("СБИС запретил изменение защищённой фотографии. Проверьте галерею карточки в СБИС")
		}
		// Reserve protected rows at their existing positions first, even if
		// an earlier editable row contains a copy of the same photograph.
		if wanted[i] != urls[i] {
			hits, err := matcher.matches(compare, wanted[i], []string{urls[i]})
			if err != nil || len(hits) == 0 {
				return plan, errors.New("Не удалось подтвердить защищённую фотографию в нужной позиции. Проверьте галерею в СБИС")
			}
		}
		order[i] = id
	}
	for i, source := range wanted {
		if order[i] != "" {
			continue
		}
		for k, remote := range urls {
			if source == remote && !slices.Contains(order, ids[k]) {
				order[i] = ids[k]
				break
			}
		}
	}
	for i, source := range wanted {
		if order[i] != "" {
			continue
		}
		if compare.Err() == nil {
			candidates, err := matcher.matches(compare, source, urls)
			if err != nil {
				// A failed preview is not cached by the matcher. Avoid retrying
				// the same unavailable remote for each subsequent site photo.
				cancel()
			} else {
				for _, k := range candidates {
					if !slices.Contains(order, ids[k]) {
						order[i] = ids[k]
						break
					}
				}
			}
		}
		if ctx.Err() != nil {
			return plan, ctx.Err()
		}
		if order[i] == "" {
			plan.Added = append(plan.Added, source)
		}
	}
	return plan, nil
}

// Reuse native rows (including titles and vendor metadata). Fresh uploads use
// exactly the same schema conversion as conventional card creation.
func sabyOrderedImageData(raw json.RawMessage, uploads []sabyEditorUploadedImage, order []string) (json.RawMessage, []string, error) {
	set, err := parseSabyEditorNativeRecordSet(raw)
	if err != nil {
		return nil, nil, err
	}
	existing := make(map[string][]json.RawMessage, len(set.rows))
	for i, row := range set.rows {
		var id string
		if err := json.Unmarshal(set.cell(i, "id"), &id); err != nil {
			return nil, nil, err
		}
		existing[id] = row
	}
	set.rows = [][]json.RawMessage{}
	empty, err := set.marshal()
	if err != nil {
		return nil, nil, err
	}
	encoded, added, err := sabyEditorImageData(empty, uploads)
	if err != nil {
		return nil, nil, err
	}
	fresh, err := parseSabyEditorNativeRecordSet(encoded)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(order))
	next := 0
	for i, id := range order {
		var row []json.RawMessage
		if id == "" {
			if next >= len(added) {
				return nil, nil, errors.New("Не все фотографии загружены в СБИС")
			}
			id, row = added[next], fresh.rows[next]
			next++
		} else {
			row = existing[id]
		}
		if row == nil || slices.Contains(ids, id) {
			return nil, nil, errors.New("СБИС не подтвердил уникальный состав галереи")
		}
		ids = append(ids, id)
		set.rows = append(set.rows, row)
		if err = set.set(i, "isMaster", i == 0); err != nil {
			return nil, nil, err
		}
	}
	if next != len(uploads) {
		return nil, nil, errors.New("Набор загруженных фотографий СБИС изменился")
	}
	encoded, err = set.marshal()
	return encoded, ids, err
}

// Saby can store the cover last while presenting it first. Normalize
// only the read projection, never the rows used to prepare an Update.
// A rotated cover or recycled ID makes every position require pixel proof.
func (p *SabyEditorPublisher) sabyPhotoPositions(ctx context.Context, card *sabyEditorNativeRecord, wanted, known []string) error {
	return p.sabyComparePhotoPositions(ctx, card, wanted, known, false)
}
func (p *SabyEditorPublisher) sabyComparePhotoPositions(ctx context.Context, card *sabyEditorNativeRecord, wanted, known []string, requirePixels bool) error {
	set, e := parseSabyEditorNativeRecordSet(card.value("ImageData"))
	if e != nil {
		return errors.New("СБИС не вернул галерею для проверки")
	}
	if len(set.rows) != len(wanted) {
		return fmt.Errorf("В СБИС %d фото, в задании %d", len(set.rows), len(wanted))
	}
	if len(wanted) == 0 {
		return nil
	}
	masterIndex := -1
	seen := map[string]bool{}
	for i := range wanted {
		var id string
		var master *bool
		if json.Unmarshal(set.cell(i, "id"), &id) != nil || id == "" || seen[id] {
			return fmt.Errorf("СБИС не вернул уникальный идентификатор фото №%d", i+1)
		}
		seen[id] = true
		if json.Unmarshal(set.cell(i, "isMaster"), &master) != nil || master == nil {
			return fmt.Errorf("СБИС не вернул признак обложки фото №%d", i+1)
		}
		if *master {
			if masterIndex >= 0 {
				return errors.New("В СБИС указано несколько обложек")
			}
			masterIndex = i
		}
		if k := slices.Index(known, id); k >= 0 && k != i {
			requirePixels = true
		}
	}
	switch masterIndex {
	case 0:
	case len(wanted) - 1:
		if string(card.value("IsDraft")) != "false" {
			return errors.New("В черновике СБИС обложка не на первом месте")
		}
		last := set.rows[masterIndex]
		copy(set.rows[1:], set.rows[:masterIndex])
		set.rows[0] = last
		requirePixels = true
	default:
		return errors.New("В СБИС неверно указана обложка фотогалереи")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	matcher := newCatalogPhotoMatcher(p.ImageClient)
	for i := range wanted {
		if err := sabyMatchPhotoAt(ctx, matcher, set, i, wanted, requirePixels); err != nil {
			if masterIndex > 0 && i == 0 {
				return fmt.Errorf("В СБИС обложка отличается от первой фотографии сайта. %w", err)
			}
			return err
		}
	}
	return nil
}

// URLs alone cannot resolve conflicting Saby IDs. Check each sample against
// the entire requested gallery to reject lookalikes and duplicate matches.
func sabyPixelMatches(ctx context.Context, matcher *catalogPhotoMatcher, url string, wanted []string) ([]int, error) {
	actual, err := matcher.sample(ctx, url)
	if err != nil {
		return nil, err
	}
	var matches []int
	for i, source := range wanted {
		site, err := matcher.sample(ctx, source)
		if err != nil {
			return nil, err
		}
		if site.equivalent(actual, false) {
			matches = append(matches, i)
		}
	}
	return matches, nil
}

// Some Saby projections return only a relative fullUrl or an expired URL.
// A second public HTTPS rendition may be used if the first is unreadable,
// never to overturn a successfully observed mismatch.
func sabyMatchPhotoAt(ctx context.Context, matcher *catalogPhotoMatcher, set *sabyEditorNativeRecordSet, i int, wanted []string, requirePixels bool) error {
	var last string
	for _, field := range []string{"fullUrl", "url"} {
		var url string
		if json.Unmarshal(set.cell(i, field), &url) != nil || !strings.HasPrefix(url, "https://") || url == last {
			continue
		}
		last = url
		var matches []int
		var err error
		if requirePixels {
			matches, err = sabyPixelMatches(ctx, matcher, url, wanted)
		} else {
			matches, err = matcher.matches(ctx, url, wanted)
		}
		if err != nil {
			continue
		}
		switch len(matches) {
		case 0:
			return fmt.Errorf("Фото СБИС №%d отличается от фотографий сайта", i+1)
		case 1:
			if matches[0] != i {
				return fmt.Errorf("На месте №%d в СБИС находится фото сайта №%d", i+1, matches[0]+1)
			}
			return nil
		default:
			return fmt.Errorf("Для фото СБИС №%d найдено несколько совпадений на сайте", i+1)
		}
	}
	if last == "" {
		return fmt.Errorf("СБИС не вернул доступную HTTPS-ссылку на фото №%d", i+1)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("Не хватило времени на сверку фото СБИС №%d", i+1)
	}
	return fmt.Errorf("Не удалось прочитать фото №%d для сверки с СБИС", i+1)
}
