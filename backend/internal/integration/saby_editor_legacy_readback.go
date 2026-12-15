package integration

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Older updates of linked cards could send just these four native fields.
// Site images and prices carried alongside them were never part of that save.
func sabyLegacyTextReceipt(n sabyEditorPublishState, r ce.Request, s ce.Progress) bool {
	if r.Action != "update" || r.SabyID != s.IDs.ProductID || r.ExistingID != s.IDs.ProductID || r.ProductID <= 0 || r.VariantID <= 0 ||
		s.IDs.ProductID == "" || s.IDs.OfferID == "" || !sabyEditorUUID.MatchString(s.IDs.UUID) || n.PreparedID != s.IDs.ProductID ||
		n.Created || n.BasePriceIncluded || n.Gallery != nil || len(n.Images) != 0 || len(n.ImageIDs) != 0 || len(n.PreparedRequest) != 0 ||
		r.Channel.Gallery != nil || r.ProcurementMeasurements || r.PackagingOnly || r.Price != nil || n.PreparedBaseHash == "" {
		return false
	}
	digest, ok := strings.CutPrefix(n.PreparedRequestHash, "json-v1:")
	_, err := hex.DecodeString(digest)
	if !ok || len(digest) != 64 || err != nil || n.PreparedHash != sabyEditorPayloadHash(n.PreparedData) {
		return false
	}
	sent, err := parseSabyEditorNativeRecord(n.PreparedData)
	return err == nil && len(sent.fields) == 4 && sent.value("Category") != nil && sent.value("Name") != nil &&
		sent.value("NameBase") != nil && sent.value("Description") != nil
}

// Bind success to the fields in the actual transmitted Update. The caller has
// just read the exact card and verified its UUID and seller code.
func verifyLegacySabyText(raw json.RawMessage, live *sabyEditorNativeRecord) error {
	sent, err := parseSabyEditorNativeRecord(raw)
	if err != nil {
		return err
	}
	if string(live.value("IsDraft")) != "false" {
		return errors.New("СБИС ещё не подтвердил окончательное сохранение карточки")
	}
	for _, field := range []string{"Name", "NameBase", "Category"} {
		expected, err := sent.scalarString(field)
		actual, readErr := live.scalarString(field)
		if err != nil || readErr != nil || strings.TrimSpace(expected) == "" || actual != expected {
			return errors.New("СБИС не подтвердил " + field + " из прежнего задания")
		}
	}
	if !sabyEditorDescriptionMatches(live.value("Description"), sent.value("Description")) {
		return errors.New("СБИС не подтвердил описание из прежнего задания")
	}
	return nil
}

// A pre-snapshot request hash can change when unrelated marketplace fields
// migrate. Only after the native payload hash and destination passed, compare
// every Saby-owned value with the current request. This is readback-only: the
// normal price, gallery, identity and live content checks still have to pass.
func sabyLegacyContentReceipt(n sabyEditorPublishState, r ce.Request, s ce.Progress, listID int64) bool {
	if len(n.PreparedRequest) != 0 || r.ProductID <= 0 || r.VariantID <= 0 || r.Price != nil || r.PackagingOnly || r.ProcurementMeasurements ||
		len(r.SabyBundle) != 0 || !sabyEditorUUID.MatchString(s.IDs.UUID) || s.IDs.OfferID == "" || n.PreparedBaseHash == "" ||
		n.PreparedID != s.IDs.ProductID || n.PreparedHash != sabyEditorPayloadHash(n.PreparedData) {
		return false
	}
	digest, ok := strings.CutPrefix(n.PreparedRequestHash, "json-v1:")
	if _, err := hex.DecodeString(digest); !ok || len(digest) != 64 || err != nil {
		return false
	}
	sent, err := parseSabyEditorNativeRecord(n.PreparedData)
	if err != nil || validateSabyEditorEAN13(r.Barcode) != nil || verifySabyEditorEAN13(sent.value("CodeList"), r.Barcode) != nil {
		return false
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return false
	}
	fields := map[string]string{"Name": name, "NameBase": name}
	if r.Saby.Category.ID != "" {
		fields["Category"] = r.Saby.Category.ID
	}
	if n.Created {
		if r.Action != "create" || !s.CreateAttempted || r.Saby.Folder.ID == "" {
			return false
		}
		fields["Folder"] = r.Saby.Folder.ID
		if match, e := sabyEditorPriceMatches(sent, listID, r.PriceMinor); e != nil || !match {
			return false
		}
	} else if r.Action != "update" || r.SabyID != n.PreparedID || r.ExistingID != n.PreparedID || n.BasePriceIncluded || sent.value("PriceData") != nil {
		return false
	}
	for key, want := range fields {
		if got, e := sent.scalarString(key); e != nil || got != want {
			return false
		}
	}
	for key := range sent.fields {
		switch key {
		case "Description", "CodeList", "PriceData", "ImageData":
		default:
			if _, ok := fields[key]; !ok {
				return false
			}
		}
	}
	if sabyEditorWritesDescription(r, n) {
		desc, e := sabyEditorDescription(r.Description)
		if e != nil || !sabyEditorDescriptionMatches(sent.value("Description"), desc) {
			return false
		}
	} else if sent.value("Description") != nil {
		return false
	}
	if sent.value("ImageData") == nil {
		return len(n.Images)+len(n.ImageIDs) == 0 && r.Channel.Gallery == nil &&
			(n.Gallery != nil && !n.Gallery.changed() && s.SitePhotos != nil && slices.Equal(s.SitePhotos.Before, r.Images) ||
				n.Created && len(r.Images) == 0)
	}
	set, err := parseSabyEditorNativeRecordSet(sent.value("ImageData"))
	if err != nil || len(set.rows) != len(n.ImageIDs) || len(n.ImageIDs) != len(r.Images) {
		return false
	}
	if n.Gallery != nil && n.Gallery.Order == nil && (r.Channel.Gallery != nil || !slices.Equal(n.Gallery.Added, r.Images)) {
		return false
	}
	var uploaded int
	for i, source := range r.Images {
		var id string
		if json.Unmarshal(set.cell(i, "id"), &id) != nil || id == "" || id != n.ImageIDs[i] {
			return false
		}
		if n.Gallery != nil && n.Gallery.Order != nil {
			if len(*n.Gallery.Order) != len(r.Images) || r.Channel.Gallery == nil || len(*r.Channel.Gallery) != len(r.Images) || (*r.Channel.Gallery)[i] != source {
				return false
			}
			if old := (*n.Gallery.Order)[i]; old != "" {
				if old != id {
					return false
				}
				continue
			}
		}
		if uploaded >= len(n.Images) || n.Images[uploaded].Source != source {
			return false
		}
		uploaded++
	}
	return len(n.Images) == uploaded
}
