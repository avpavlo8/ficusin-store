package integration

import (
	"context"
	"encoding/json"
	"errors"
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

// A temporary upload ID may be replaced during processing. A new ID is
// acceptable only at its own position with the same photo and cover flag.
// A permutation of known IDs is a real order conflict, even for similar photos.
func (p *SabyEditorPublisher) sabyConfirmedOrderedPhotos(ctx context.Context, card *sabyEditorNativeRecord, n sabyEditorPublishState, wanted []string) bool {
	if n.Gallery == nil || n.Gallery.Order == nil || len(*n.Gallery.Order) != len(wanted) || len(n.ImageIDs) != len(wanted) || len(wanted) == 0 {
		return false
	}
	set, e := parseSabyEditorNativeRecordSet(card.value("ImageData"))
	if e != nil || len(set.rows) != len(wanted) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	matcher := newCatalogPhotoMatcher(p.ImageClient)
	seen := map[string]bool{}
	for i := range wanted {
		var id, url string
		var master bool
		if json.Unmarshal(set.cell(i, "id"), &id) != nil || id == "" || seen[id] ||
			string(set.cell(i, "isMaster")) == "null" || json.Unmarshal(set.cell(i, "isMaster"), &master) != nil || master != (i == 0) {
			return false
		}
		seen[id] = true
		if id == n.ImageIDs[i] {
			continue
		}
		if slices.Contains(n.ImageIDs, id) || (*n.Gallery.Order)[i] != "" {
			return false
		}
		_ = json.Unmarshal(set.cell(i, "fullUrl"), &url)
		if !strings.HasPrefix(url, "https://") {
			_ = json.Unmarshal(set.cell(i, "url"), &url)
		}
		if !strings.HasPrefix(url, "https://") {
			return false
		}
		matches, err := matcher.matches(ctx, url, wanted)
		if err != nil || len(matches) != 1 || matches[0] != i {
			return false
		}
	}
	return true
}
