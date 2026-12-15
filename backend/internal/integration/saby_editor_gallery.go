package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type sabyEditorGalleryDelta struct {
	Order      *[]string `json:"order,omitempty"` // Existing image IDs, or empty slots filled by Added uploads.
	BaseHash   string    `json:"baseHash,omitempty"`
	Added      []string  `json:"added,omitempty"`
	RemovedIDs []string  `json:"removedIds,omitempty"`
}

func (d sabyEditorGalleryDelta) changed() bool {
	return d.Order != nil || len(d.RemovedIDs)+len(d.Added) > 0
}

func (p *SabyEditorPublisher) sabyEditorGalleryChanges(ctx context.Context, raw json.RawMessage, baseline *ce.SitePhotoBaseline, after []string) (sabyEditorGalleryDelta, error) {
	delta := sabyEditorGalleryDelta{}
	removed, added := catalogSitePhotoDelta(baseline, after)
	if len(removed)+len(added) == 0 {
		return delta, nil
	}
	set, err := parseSabyEditorNativeRecordSet(raw)
	if err != nil {
		return delta, err
	}
	var candidates, ids []string
	for i := range set.rows {
		if !sabyEditorImageEditable(set, i) {
			continue
		}
		var id, source string
		_ = json.Unmarshal(set.cell(i, "id"), &id)
		_ = json.Unmarshal(set.cell(i, "fullUrl"), &source)
		if !strings.HasPrefix(source, "https://") {
			_ = json.Unmarshal(set.cell(i, "url"), &source)
		}
		if id != "" && strings.HasPrefix(source, "https://") {
			candidates = append(candidates, source)
			ids = append(ids, id)
		}
	}
	// Legacy edits carry only a site delta. Similar photos in Saby may
	// belong to the seller. Retain every ambiguous match, including its
	// cover flag, and append only photos missing from the retained set.
	matcher := newCatalogPhotoMatcher(p.ImageClient)
	var indices []int
	ambiguous := false
	for _, source := range removed {
		matches, err := matcher.matches(ctx, source, candidates)
		if err != nil {
			return delta, err
		}
		if len(matches) > 1 || len(matches) == 1 && slices.Contains(indices, matches[0]) {
			ambiguous = true
			break
		}
		indices = append(indices, matches...)
	}
	if ambiguous {
		for _, source := range added {
			matches, err := matcher.matches(ctx, source, candidates)
			if err != nil {
				return delta, err
			}
			if len(matches) == 0 {
				delta.Added = append(delta.Added, source)
			}
		}
		return delta, nil
	}
	for _, i := range indices {
		delta.RemovedIDs = append(delta.RemovedIDs, ids[i])
	}
	for _, source := range added {
		i := slices.Index(candidates, source)
		if i < 0 || slices.Contains(indices, i) {
			delta.Added = append(delta.Added, source)
		}
	}
	return delta, nil
}

func sabyEditorImageEditable(set *sabyEditorNativeRecordSet, i int) bool {
	var canDelete, canEdit, isMarket bool
	deleteKnown := json.Unmarshal(set.cell(i, "canDelete"), &canDelete) == nil
	editKnown := json.Unmarshal(set.cell(i, "canEdit"), &canEdit) == nil
	_ = json.Unmarshal(set.cell(i, "isMarketImage"), &isMarket)
	return deleteKnown && editKnown && canDelete && canEdit && !isMarket
}

func (d sabyEditorGalleryDelta) retainedRows(set *sabyEditorNativeRecordSet) ([][]json.RawMessage, error) {
	rows := make([][]json.RawMessage, 0, len(set.rows))
	for i, row := range set.rows {
		var id string
		_ = json.Unmarshal(set.cell(i, "id"), &id)
		if slices.Contains(d.RemovedIDs, id) {
			if !sabyEditorImageEditable(set, i) {
				return nil, errors.New("Фото СБИС больше недоступно для удаления. Проверьте галерею")
			}
			continue
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// A recovered draft may already contain the first uploads. Reuse those
// rows only after independently proving the entire live prefix. No unknown
// photo is removed and a later save still compares the gallery baseline.
func (p *SabyEditorPublisher) sabyResumeDraftPhotos(ctx context.Context, card *sabyEditorNativeRecord, n *sabyEditorPublishState, r ce.Request) error {
	for field, want := range map[string]string{"Folder": r.Saby.Folder.ID, "Category": r.Saby.Category.ID} {
		if got, e := card.scalarString(field); e != nil || got != want || want == "" {
			return fmt.Errorf("У черновика СБИС отличается поле %s. Получено %.40s, ожидалось %.40s", field, got, want)
		}
	}
	set, err := parseSabyEditorNativeRecordSet(card.value("ImageData"))
	if err != nil {
		return errors.New("СБИС не вернул галерею черновика")
	}
	count := len(set.rows)
	if count > len(r.Images) {
		return fmt.Errorf("В черновике СБИС уже %d фотографий, в задании %d. Удаление остановлено", count, len(r.Images))
	}
	if n.Gallery != nil && n.Gallery.Order != nil {
		if err := sabyCheckMediaPlan(card, n.Gallery, r); err == nil {
			return nil
		}
	}
	if name, err := card.scalarString("Name"); err != nil || ce.SabyReadbackName(name) != ce.SabyReadbackName(r.Name) {
		return fmt.Errorf("Название черновика СБИС «%.120s» отличается от «%.120s»", name, r.Name)
	}
	if err := p.sabyPhotoPositions(ctx, card, r.Images[:count], nil); err != nil {
		return err
	}
	// Rebuilding a plan is safe only when the old temporary files still
	// represent the same site photos. They need no extra upload or Create.
	if len(n.Images) > len(r.Images) {
		return errors.New("Число временных фото СБИС превышает размер галереи сайта")
	}
	for i, upload := range n.Images {
		if upload.Source != r.Images[i] {
			return fmt.Errorf("Временная фотография СБИС №%d не соответствует заданию", i+1)
		}
	}
	hash, err := sabyGalleryBaseHash(card)
	if err != nil {
		return err
	}
	order := make([]string, len(r.Images))
	for i := range set.rows {
		if err := json.Unmarshal(set.cell(i, "id"), &order[i]); err != nil || order[i] == "" {
			return fmt.Errorf("Не определён идентификатор фото черновика №%d", i+1)
		}
	}
	n.Images = n.Images[min(count, len(n.Images)):]
	n.Gallery = &sabyEditorGalleryDelta{BaseHash: hash, Order: &order, Added: r.Images[count:]}
	return nil
}

func sabyCheckMediaPlan(card *sabyEditorNativeRecord, g *sabyEditorGalleryDelta, r ce.Request) error {
	if g == nil || g.Order == nil || r.Channel.Gallery == nil || len(*g.Order) != len(r.Images) {
		return errors.New("Нет полного исходного порядка фотографий СБИС")
	}
	var additions []string
	for i, id := range *g.Order {
		if id == "" {
			additions = append(additions, r.Images[i])
		}
	}
	if !slices.Equal(additions, g.Added) {
		return errors.New("Список добавляемых фото СБИС изменился")
	}
	if hash, err := sabyGalleryBaseHash(card); err != nil || hash != g.BaseHash {
		return errors.New("Галерея СБИС изменилась после подготовки загрузки")
	}
	return nil
}
