package integration

import (
	"context"
	"encoding/json"
	"errors"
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

// A missing temporary UUID can be replaced only before a save has been
// prepared. The media step checks the full confirmed source prefix again.
func sabyCanResumeTemporaryUpload(card *sabyEditorNativeRecord, n sabyEditorPublishState, r ce.Request, s ce.Progress) bool {
	if r.ProductID <= 0 || r.VariantID <= 0 || !sabyEditorUUID.MatchString(s.IDs.UUID) || s.IDs.OfferID == "" ||
		len(n.PreparedData)+len(n.PreparedRequest)+len(n.ImageIDs) != 0 || n.PreparedHash != "" || n.PreparedID != "" ||
		n.PreparedRequestHash != "" || n.PreparedBaseHash != "" || n.BasePriceIncluded || r.ProcurementMeasurements || r.PackagingOnly ||
		validateSabyEditorRequest(r, !n.Created && r.Action == "update") != nil {
		return false
	}
	if n.Created {
		if !s.CreateAttempted || r.Action != "create" || string(card.value("IsDraft")) != "true" {
			return false
		}
		for field, want := range map[string]string{"Folder": r.Saby.Folder.ID, "Category": r.Saby.Category.ID} {
			if got, err := card.scalarString(field); err != nil || got != want || want == "" {
				return false
			}
		}
	} else if r.Action != "update" || r.SabyID != s.IDs.ProductID || string(card.value("IsDraft")) != "false" {
		return false
	}
	if n.Gallery != nil && n.Gallery.Order != nil {
		if r.Channel.Gallery == nil || len(*n.Gallery.Order) != len(r.Images) {
			return false
		}
		var additions []string
		for i, id := range *n.Gallery.Order {
			if id == "" {
				additions = append(additions, r.Images[i])
			}
		}
		hash, err := sabyGalleryBaseHash(card)
		return err == nil && hash == n.Gallery.BaseHash && slices.Equal(additions, n.Gallery.Added)
	}
	images, err := parseSabyEditorNativeRecordSet(card.value("ImageData"))
	return err == nil && len(images.rows) == 0 && n.Created && n.Gallery == nil && r.Channel.Gallery == nil
}
