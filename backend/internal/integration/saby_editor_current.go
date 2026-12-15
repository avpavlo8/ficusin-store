package integration

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// A stale receipt can never authorize a new Update. A read of the complete
// requested state is independent evidence, only for this exact destination.
// Do not use this path for corrupt snapshots, special-purpose writes or kits.
func sabyCurrentReadProblem(r ce.Request, s ce.Progress, n sabyEditorPublishState) string {
	if r.ProductID <= 0 || r.VariantID <= 0 || s.IDs.OfferID == "" || !sabyEditorUUID.MatchString(s.IDs.UUID) {
		return "Для сверки СБИС не хватает идентификатора товара, размера, кода или UUID."
	}
	if r.ProcurementMeasurements || r.PackagingOnly || r.Price != nil || len(r.SabyBundle) > 0 {
		return "Для этого типа операции СБИС нужна исходная квитанция."
	}
	if n.Created {
		if !s.CreateAttempted || r.Action != "create" && r.Action != "update" {
			return "Не подтверждено создание исходного черновика СБИС."
		}
	} else if r.Action != "update" || r.SabyID != s.IDs.ProductID && r.ExistingID != s.IDs.ProductID {
		return "В задании нет подтверждённой связи с этой карточкой СБИС."
	}
	if err := validateSabyEditorRequest(r, !n.Created); err != nil {
		return err.Error()
	}
	if s.Stage == "saby-check-media" {
		if len(n.PreparedData)+len(n.PreparedRequest)+len(n.ImageIDs) != 0 || n.PreparedHash != "" || n.PreparedID != "" || n.PreparedRequestHash != "" || n.PreparedBaseHash != "" || n.BasePriceIncluded {
			return "У загрузки уже есть данные сохранения СБИС. Повторная отправка остановлена."
		}
		return ""
	}
	if n.PreparedID != s.IDs.ProductID || n.PreparedBaseHash == "" || n.PreparedHash == "" || n.PreparedHash != sabyEditorPayloadHash(n.PreparedData) {
		return "Не подтверждены адресат или контрольная сумма сохранения СБИС."
	}
	digest, ok := strings.CutPrefix(n.PreparedRequestHash, "json-v1:")
	if _, err := hex.DecodeString(digest); !ok || len(digest) != 64 || err != nil {
		return "Повреждена контрольная сумма задания СБИС."
	}
	if len(n.PreparedRequest) > 0 {
		var before ce.Request
		if sabyEditorPayloadHash(n.PreparedRequest) != n.PreparedRequestHash || ce.DecodePublicationRequest("saby", n.PreparedRequest, &before) != nil {
			return "Повреждена сохранённая копия задания СБИС."
		}
		if before.ProductID != r.ProductID || before.VariantID != r.VariantID || before.Action != r.Action ||
			sabyEditorTargetMismatch(before, n.PreparedID) != "" || before.SabyUUID != "" && !strings.EqualFold(before.SabyUUID, s.IDs.UUID) ||
			before.Saby.ExistingCode != "" && before.Saby.ExistingCode != s.IDs.OfferID ||
			before.ProcurementMeasurements || before.PackagingOnly || before.Price != nil || len(before.SabyBundle) > 0 {
			return "Исходное задание относится к другой карточке или операции СБИС."
		}
	}
	sent, err := parseSabyEditorNativeRecord(n.PreparedData)
	if err != nil || sent.value("Name") == nil || sent.value("NameBase") == nil || !n.Created && sent.value("PriceData") != nil {
		return "Набор полей исходного сохранения СБИС не подтверждён."
	}
	for field := range sent.fields {
		switch field {
		case "Name", "NameBase", "Description", "CodeList", "Category", "Folder", "ImageData", "PriceData":
		default:
			return "В исходном сохранении СБИС есть дополнительные поля. Нужна проверка."
		}
	}
	return ""
}

// Identity was verified against the live card by the caller. Read back the
// current request without trusting any old URL, temporary ID or uploaded row.
func (p *SabyEditorPublisher) verifySabyCurrent(ctx context.Context, id int64, card *sabyEditorNativeRecord, r ce.Request, s ce.Progress, n sabyEditorPublishState) (ce.Result, error) {
	stop := func(err error) (ce.Result, error) {
		return ce.Result{Progress: s, Status: "needs_attention", Message: fmt.Sprintf("При сверке карточки СБИС %s: %s. Данные не отправлялись.", s.IDs.OfferID, err)}, nil
	}
	if problem := sabyCurrentReadProblem(r, s, n); problem != "" {
		return stop(errors.New(problem))
	}
	if string(card.value("IsDraft")) != "false" {
		return stop(errors.New("СБИС не подтвердил завершение черновика"))
	}
	// Content-only edits of linked cards do not own prices. Creations must
	// independently confirm both prices, including after a lost media reply.
	if err := p.verifySabyEditorContent(card, r, sabyEditorPublishState{Created: n.Created}); err != nil {
		return stop(err)
	}
	if base, err := card.scalarString("NameBase"); err != nil || ce.SabyReadbackName(base) != ce.SabyReadbackName(r.Name) {
		return stop(fmt.Errorf("базовое название «%.120s», ожидалось «%.120s»", base, r.Name))
	}
	wanted := r.Images
	currentOrder := s.Stage == "verify" && ce.SabySiteOrder(r, s.IDs, s.CheckSitePhotos)
	if currentOrder {
		wanted = s.CheckSitePhotos
	}
	if err := p.sabyComparePhotoPositions(ctx, card, wanted, nil, currentOrder); err != nil {
		return stop(err)
	}
	status := "synced"
	if n.Created {
		merged, err := p.Client.readSabyEditorNativeBasePrice(ctx, id, card)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if match, err := sabyEditorBasePriceMatches(merged, r.PriceMinor); err != nil || !match {
			return stop(errors.New("основная цена отличается от цены в задании"))
		}
		status = "created"
	}
	s.Stage, s.Ambiguous, s.IDs.ImageCount, s.IDs.Barcode = "done", false, len(r.Images), sabyConfirmedBarcode(r)
	return ce.Result{Progress: s, Status: status, Message: "Карточка СБИС совпадает с текущим заданием. Повторная отправка не потребовалась."}, nil
}
