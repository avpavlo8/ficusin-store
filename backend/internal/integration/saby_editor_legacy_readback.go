package integration

import (
	"encoding/hex"
	"encoding/json"
	"errors"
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
