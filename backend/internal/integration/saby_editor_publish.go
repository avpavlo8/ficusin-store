package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// SabyEditorPublisher is exclusively the catalogue editor's write capability.
// It must only be invoked by the durable worker, whose committed create lease
// distinguishes the first Stage=create call from a resumed Stage=reconcile.
// No method of this provider is used by inbound stock synchronization.
type SabyEditorPublisher struct {
	Client      *SabyClient
	ImageClient *http.Client
}
type sabyEditorUploadedImage struct {
	Source string          `json:"source"`
	Result json.RawMessage `json:"result"`
}
type sabyEditorPublishState struct {
	KitRejection        string                    `json:"kitRejection,omitempty"`
	Gallery             *sabyEditorGalleryDelta   `json:"gallery,omitempty"`
	BasePriceIncluded   bool                      `json:"basePriceIncluded,omitempty"`
	Created             bool                      `json:"created"`
	Images              []sabyEditorUploadedImage `json:"images,omitempty"`
	ImageIDs            []string                  `json:"imageIds,omitempty"`
	PreparedData        json.RawMessage           `json:"preparedData,omitempty"`
	PreparedHash        string                    `json:"preparedHash,omitempty"`
	PreparedRequest     json.RawMessage           `json:"preparedRequest,omitempty"`
	PreparedRequestHash string                    `json:"preparedRequestHash,omitempty"`
	PreparedBaseHash    string                    `json:"preparedBaseHash,omitempty"`
	PreparedID          string                    `json:"preparedId,omitempty"`
}

func (p *SabyEditorPublisher) Advance(ctx context.Context, ch string, r ce.Request, s ce.Progress) (ce.Result, error) {
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	if ce.SabyArchivePaused(ch, r.VariantID) {
		return result("cancelled", ce.SabyArchiveMessage)
	}
	if ch != "saby" || p == nil || !p.Client.Configured() {
		return ce.Result{}, errors.New("Подключение публикации СБИС не настроено")
	}
	var native sabyEditorPublishState
	if len(s.Native) > 0 {
		if json.Unmarshal(s.Native, &native) != nil {
			return result("needs_attention", "Повреждён сохранённый результат СБИС. Повторное создание не выполнялось.")
		}
	}
	if native.BasePriceIncluded && !native.Created && len(r.SabyBundle) == 0 {
		return result("needs_attention", "Подтверждение начальной цены СБИС не относится к созданию карточки")
	}
	saveState := func() { s.Native, _ = json.Marshal(native) }
	if r.VariantID == sabyRetainedVariant && !r.ProcurementMeasurements &&
		(s.Stage == "create" || s.IDs.ProductID == "" && r.ExistingID == "" && r.SabyID == "") {
		return result("needs_attention", "У артикула 882 есть карточка СБИС. Восстановите существующую связь вместо повторного создания.")
	}
	if s.Stage == "reconcile" && s.IDs.ProductID == "" {
		return result("needs_attention", "Результат создания в СБИС неизвестен. Проверьте карточку вручную: повторное создание запрещено.")
	}
	if s.Stage == "" {
		if r.Action == "update" && r.SabyID == "" && r.ExistingID == "" && s.IDs.ProductID == "" {
			return result("needs_attention", "Для обновления СБИС не найден идентификатор существующей карточки. Создание не выполнялось.")
		}
		if r.SabyID != "" || r.ExistingID != "" || s.IDs.ProductID != "" {
			if s.IDs.ProductID == "" {
				s.IDs.ProductID = r.SabyID
				if s.IDs.ProductID == "" {
					s.IDs.ProductID = r.ExistingID
				}
			}
			s.Stage = "hydrate"
			return result("queued", "Проверяем существующую карточку СБИС.")
		}
		if r.Saby.Mode == "link" {
			return result("needs_attention", "Не найден однозначный числовой идентификатор выбранной карточки СБИС.")
		}
		if err := validateSabyEditorPublishRequest(r); err != nil {
			return ce.Result{Progress: s}, err
		}
		// Resolve both native namespaces before an irreversible server draft exists.
		refs := &SabyEditorHierarchySource{Client: p.Client}
		if _, err := refs.ResolveSabyEditorHierarchy(ctx, "category", r.Saby.Category.ID); err != nil {
			return ce.Result{Progress: s}, err
		}
		if _, err := refs.ResolveSabyEditorHierarchy(ctx, "folder", r.Saby.Folder.ID); err != nil {
			return ce.Result{Progress: s}, err
		}
		s.Stage = "create"
		return result("queued", "Данные проверены. Подготовлено создание карточки СБИС.")
	}
	if s.Stage == "create" {
		if !s.CreateAttempted || s.IDs.ProductID != "" || r.SabyID != "" || r.ExistingID != "" || r.Action == "update" {
			return result("needs_attention", "Создание СБИС остановлено: нет однозначного разрешения новой операции. Проверьте сохранённую связь.")
		}
		if err := validateSabyEditorPublishRequest(r); err != nil {
			return ce.Result{Progress: s}, err
		}
		category, _ := strconv.ParseInt(r.Saby.Category.ID, 10, 64)
		folder, _ := strconv.ParseInt(r.Saby.Folder.ID, 10, 64)
		values := map[string]any{"Name": strings.TrimSpace(r.Name), "Category": category, "Folder": folder, "IsDraft": true}
		if len(r.SabyBundle) > 0 {
			values["Type"] = sabyKitType
		}
		data := sabyRecord(values)
		var response json.RawMessage
		if err := p.Client.sabyEditorWriteRPCOnce(ctx, "Nomenclature.Create", map[string]any{"Data": data, "Option": sabyRecord(map[string]any{}), "AdditionalFields": sabyEditorCardFields()}, &response); err != nil {
			s.Stage = "reconcile"
			s.Ambiguous = true
			return result("needs_attention", "СБИС не подтвердил результат создания. Нужна ручная проверка; повторная карточка не отправлялась.")
		}
		card, err := parseSabyEditorSingleNativeRecord(response)
		if err != nil {
			s.Stage = "reconcile"
			s.Ambiguous = true
			return result("needs_attention", "СБИС вернул неизвестный результат создания. Повторное создание запрещено.")
		}
		id, e := card.scalarString("Id")
		n, parseErr := strconv.ParseInt(id, 10, 64)
		if e != nil || parseErr != nil || n <= 0 {
			s.Stage = "reconcile"
			s.Ambiguous = true
			return result("needs_attention", "СБИС не вернул идентификатор созданной карточки. Нужна ручная проверка.")
		}
		s.IDs.ProductID = id
		s.IDs.UUID, _ = card.scalarString("Identifier")
		s.IDs.OfferID, _ = card.scalarString("Number")
		s.IDs.SKU = r.SKU
		native.Created = true
		saveState()
		s.Stage = "hydrate"
		return result("queued", "Черновик создан в СБИС. Идентификатор сохранён; заполняем карточку.")
	}
	id, err := strconv.ParseInt(s.IDs.ProductID, 10, 64)
	if err != nil || id <= 0 {
		return result("needs_attention", "Нет сохранённого идентификатора карточки СБИС. Создание не повторялось.")
	}
	if problem := sabyEditorTargetMismatch(r, s.IDs.ProductID); problem != "" {
		return result("needs_attention", problem)
	}
	if s.Stage == "hydrate" || s.Stage == "update" || s.Stage == "reconcile" {
		card, err := p.Client.readSabyEditorNativeCard(ctx, id, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if len(r.SabyBundle) > 0 {
			if _, e := parseBundle(card, r.Action == "update" && !native.Created); e != nil {
				return result("needs_attention", e.Error())
			}
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		s.IDs.UUID, _ = card.scalarString("Identifier")
		s.IDs.OfferID, _ = card.scalarString("Number")
		s.IDs.SKU = r.SKU
		if r.ProcurementMeasurements {
			if r.Action != "update" || native.Created || strings.TrimSpace(r.Name) == "" {
				return result("needs_attention", "Для изменения размеров нужна существующая карточка СБИС с подтверждённой связью.")
			}
			s.Stage = "save"
			return result("queued", "Подготавливаем обновление размеров в названии карточки СБИС.")
		}
		if r.Saby.Mode == "link" && r.Action != "update" && !native.Created {
			s.Stage = "done"
			return result("linked", "Карточка СБИС найдена и связана. Данные площадки не изменялись.")
		}
		if err = validateSabyEditorRequest(r, !native.Created && r.Action == "update"); err != nil {
			return ce.Result{Progress: s}, err
		}
		// A queued create can inherit a verified card ID from the previous
		// revision. Its gallery then follows the same rules as any linked card.
		if r.Channel.Gallery != nil {
			gallery, err := p.sabyOrderedGallery(ctx, card, r.Images)
			if err != nil {
				return result("needs_attention", err.Error())
			}
			native.Gallery = &gallery
		} else if !native.Created {
			gallery, err := p.sabyEditorGalleryChanges(ctx, card.value("ImageData"), s.SitePhotos, r.Images)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			native.Gallery = &gallery
		}
		folder, _ := card.scalarString("Folder")
		if r.Saby.Folder.ID != "" && folder != r.Saby.Folder.ID && !native.Created {
			s.Stage = "move"
			saveState()
			return result("queued", "Подготовлен перенос карточки СБИС в выбранный раздел.")
		}
		s.Stage = "media"
		saveState()
		return result("queued", "Связь проверена. Подготавливаем фотографии СБИС.")
	}

	if s.Stage == "move" || s.Stage == "move-verify" {
		card, err := p.Client.readSabyEditorNativeCard(ctx, id, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		current, _ := card.scalarString("Folder")
		if current == r.Saby.Folder.ID {
			s.Stage = "media"
			return result("queued", "Раздел карточки СБИС проверен.")
		}
		if s.Stage == "move-verify" {
			return result("needs_attention", "СБИС не подтвердил перенос в выбранный раздел. Повторный перенос не отправлялся.")
		}
		folder, _ := strconv.ParseInt(r.Saby.Folder.ID, 10, 64)
		if _, err := (&SabyEditorHierarchySource{Client: p.Client}).ResolveSabyEditorHierarchy(ctx, "folder", r.Saby.Folder.ID); err != nil {
			return ce.Result{Progress: s}, err
		}
		s.Stage = "move-verify"
		if err = p.Client.moveSabyEditorFolder(ctx, id, folder); err != nil {
			return result("needs_attention", err.Error())
		}
		return result("queued", "Перенос отправлен в СБИС. Проверяем выбранный раздел.")
	}
	if s.Stage == "saby-check-media" {
		// Only an explicit retry with a checked local link reaches this stage.
		// UploadTemporary has no effect on the published gallery until Update.
		card, err := p.Client.readSabyEditorNativeCard(ctx, id, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		if problem := sabyCurrentReadProblem(r, s, native); problem != "" {
			return result("needs_attention", problem)
		}
		switch string(card.value("IsDraft")) {
		case "false":
			if native.Created || sabyCheckMediaPlan(card, native.Gallery, r) != nil {
				return p.verifySabyCurrent(ctx, id, card, r, s, native)
			}
		case "true":
			if !native.Created {
				return result("needs_attention", "СБИС вернул черновик без подтверждения создания этим заданием. Загрузка остановлена.")
			}
			if err := p.sabyResumeDraftPhotos(ctx, card, &native, r); err != nil {
				return result("needs_attention", err.Error())
			}
			saveState()
		default:
			return result("needs_attention", "СБИС не вернул признак черновика. Загрузка остановлена.")
		}
		s.Stage, s.Ambiguous = "media", false
		return result("queued", "Карточка и галерея СБИС проверены. Продолжаем загрузку с первого неподтверждённого фото.")
	}
	if s.Stage == "media" {
		sources := r.Images
		if native.Gallery != nil {
			sources = native.Gallery.Added
		}
		if len(native.Images) > len(sources) {
			return result("needs_attention", "Состав фотографий изменился во время публикации СБИС. Нужна проверка.")
		}
		for i, image := range native.Images {
			if image.Source != sources[i] {
				return result("needs_attention", "Порядок фотографий изменился во время публикации СБИС. Нужна проверка.")
			}
		}
		if len(native.Images) < len(sources) {
			source := sources[len(native.Images)]
			data, ext, err := downloadSabyEditorImage(ctx, p.ImageClient, source)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			upload, err := p.Client.uploadSabyEditorImage(ctx, id, data, ext)
			if err != nil {
				s.Stage = "media-unknown"
				return result("needs_attention", "СБИС не подтвердил загрузку фотографии. Карточка сохранена в черновике; нужна проверка.")
			}
			raw, _ := json.Marshal(upload.raw)
			native.Images = append(native.Images, sabyEditorUploadedImage{Source: source, Result: raw})
			saveState()
			return result("queued", "Фотография загружена в СБИС. Продолжаем заполнение карточки.")
		}
		s.Stage = "save"
		saveState()
		return result("queued", "Фотографии подготовлены. Сохраняем сведения карточки СБИС.")
	}
	if s.Stage == "save" {
		native.BasePriceIncluded = native.Created || len(r.SabyBundle) > 0
		card, err := p.readSabyEditorPublishCard(ctx, id, native.BasePriceIncluded, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		if legacyKitGroup(native) && len(r.SabyBundle) > 0 {
			// Keep the original optimistic lock even across the recheck/save lease boundary.
			baseline, e := sabyEditorBaselineHash(card, native.PreparedData)
			if e != nil || baseline != native.PreparedBaseHash || native.Created && string(card.value("IsDraft")) != "true" {
				return result("needs_attention", "Карточка СБИС изменилась после проверки комплекта.")
			}
		}
		var fields map[string]json.RawMessage
		var imageIDs []string
		if r.ProcurementMeasurements {
			name, _ := json.Marshal(strings.TrimSpace(r.Name))
			fields = map[string]json.RawMessage{"Name": name, "NameBase": name}
		} else {
			fields, imageIDs, err = p.buildSabyEditorFields(card, r, native)
			if err == nil && len(r.SabyBundle) > 0 {
				fields["Modifiers"], err = p.bundleFields(ctx, card, r.SabyBundle, r.Action == "update" && !native.Created)
				if typ, e := sabyEditorNativeInt(card.value("TypeCategory")); err == nil && e == nil && typ == 0 {
					fields["Type"], err = json.Marshal(sabyKitType)
					fields["TypeCategory"] = fields["Type"]
				}
			}
			if err != nil {
				return ce.Result{Progress: s}, err
			}
		}
		data, err := card.selectFields(fields)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		native.ImageIDs = imageIDs
		native.KitRejection = ""
		native.PreparedData = data
		native.PreparedHash = sabyEditorPayloadHash(data)
		native.PreparedRequest, err = json.Marshal(r)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		native.PreparedRequestHash = sabyEditorPayloadHash(native.PreparedRequest)
		native.PreparedBaseHash, err = sabyEditorBaselineHash(card, data)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		native.PreparedID = s.IDs.ProductID
		saveState()
		s.Stage = "send-save"
		// No external mutation in this advance. The worker must commit this
		// exact payload and all expected photo IDs before leasing send-save.
		return result("queued", "Данные сохранения СБИС подготовлены. Отправляем после сохранения подтверждения операции.")
	}
	if s.Stage == "send-save" {
		problem, reprepare := sabyEditorSaveReview(native, r, s, p.Client.priceListID)
		if problem != "" && !reprepare {
			return result("needs_attention", problem+" Запрос в СБИС не отправлен.")
		}
		card, err := p.readSabyEditorPublishCard(ctx, id, native.BasePriceIncluded, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		if r.VariantID == sabyRetainedVariant {
			sent, parseErr := parseSabyEditorNativeRecord(native.PreparedData)
			if parseErr != nil || sent.value("CodeList") != nil {
				return result("needs_attention", "Старое задание меняет штрихкоды артикула 882. Отправка в СБИС остановлена.")
			}
		}
		baseline, err := sabyEditorBaselineHash(card, native.PreparedData)
		if err != nil || baseline != native.PreparedBaseHash {
			return result("needs_attention", "Карточка СБИС изменилась после подготовки. Сначала проверьте изменения на площадке.")
		}
		if reprepare {
			// This receipt was stopped before Update. Keep the verified native
			// identity and rebuild the request without replacing its gallery.
			s.Stage, s.Native = "hydrate", nil
			return result("queued", "Связь с карточкой СБИС проверена. Заново готовим изменения с сохранением её фотографий.")
		}
		s.Stage = "verify"
		// The committed send-save receipt already includes every expected
		// image ID. A crash after POST recovers by readback without repeating it.
		// UI Update finalizes the draft; no invented IsDraft=false is sent.
		if err = p.Client.sabyEditorWriteRPCOnce(ctx, "Nomenclature.Update", map[string]any{"Id": id, "Data": native.PreparedData, "Option": sabyRecord(map[string]any{})}, nil); err != nil {
			if len(r.SabyBundle) > 0 && strings.HasPrefix(err.Error(), "Saby RPC ") {
				native.KitRejection = safeRemoteMessage(err.Error())
				saveState()
			}
			s.Ambiguous = true
			return result("queued", "Ответ сохранения СБИС не получен. Проверяем фактические данные без повторного создания.")
		}
		if r.ProcurementMeasurements {
			return result("queued", "Проверяем новые размеры в названии карточки СБИС.")
		}
		return result("queued", "СБИС принял сохранение. Сверяем отправленные данные с карточкой.")
	}
	if s.Stage == ce.SabyKitRecheck {
		s.Stage = "verify"
		if len(r.SabyBundle) > 0 && legacyKitGroup(native) && native.BasePriceIncluded &&
			sabyEditorPreparedProblem(native, r, s.IDs.ProductID, p.Client.priceListID) == "" && s.IDs.UUID != "" && s.IDs.OfferID != "" {
			card, e := p.readSabyEditorPublishCard(ctx, id, true, true)
			if e != nil {
				return ce.Result{Progress: s}, e
			}
			if e = sabyContentIdentity(card, r, s.IDs); e != nil {
				return result("needs_attention", e.Error())
			}
			if native.Created && string(card.value("IsDraft")) == "true" || !native.Created && r.Action == "update" && string(card.value("TypeCategory")) == "0" {
				baseline, e := sabyEditorBaselineHash(card, native.PreparedData)
				if e == nil && baseline == native.PreparedBaseHash {
					s.Stage, s.Ambiguous = "save", false
					return result("queued", "СБИС подтвердил исходную карточку без состава. Готовим исправленную группу для той же карточки.")
				}
			}
		}
	}
	if s.Stage == "verify" || s.Stage == "verify-main-price" || s.Stage == ce.SabyKitPriceReadback {
		// Requalify the handoff on every read. Any failed receipt, identity or
		// content check must restore exclusive ownership of the content lane.
		s.Stage = "verify"
		problem := sabyEditorReceiptProblem(native, r, s.IDs.ProductID, p.Client.priceListID, true)
		if problem == sabyEditorRequestMismatch && sabyLegacyContentReceipt(native, r, s, p.Client.priceListID) {
			problem = sabyEditorReceiptContentProblem(native, r, p.Client.priceListID)
		}
		legacyText := (problem == sabyEditorRequestMismatch || problem == sabyEditorGalleryMismatch) && sabyLegacyTextReceipt(native, r, s)
		currentRead := problem == sabyEditorRequestMismatch && !legacyText
		if currentRead {
			if reason := sabyCurrentReadProblem(r, s, native); reason != "" {
				return result("needs_attention", reason)
			}
		}
		if problem != "" && !legacyText && !currentRead {
			return result("needs_attention", problem+" Повторный запрос в СБИС не отправлен.")
		}
		card, err := p.Client.readSabyEditorNativeCard(ctx, id, len(r.SabyBundle) > 0)
		if err != nil {
			return ce.Result{Progress: s}, err
		}
		if err = sabyContentIdentity(card, r, s.IDs); err != nil {
			return result("needs_attention", err.Error())
		}
		// If another editor save corrected the text while verify was waiting,
		// the original receipt is unchanged. Check every current field, not just
		// the paragraph that differed. The comparison cannot authorize a write.
		if text := strings.TrimSpace(s.CurrentSabyDescription); text != "" && text != strings.TrimSpace(r.Description) {
			fresh := r
			fresh.Description = text
			return p.verifySabyCurrent(ctx, id, card, fresh, s, native)
		}
		if currentRead {
			return p.verifySabyCurrent(ctx, id, card, r, s, native)
		}
		if legacyText {
			if err := verifyLegacySabyText(native.PreparedData, card); err != nil {
				return result("needs_attention", err.Error())
			}
			s.Stage, s.Ambiguous = ce.SabyVerifiedText, false
			return result("synced", "СБИС подтвердил название, категорию и описание ранее отправленной карточки.")
		}
		if r.ProcurementMeasurements {
			for _, field := range []string{"Name", "NameBase"} {
				name, err := card.scalarString(field)
				if err != nil || name != strings.TrimSpace(r.Name) {
					return result("needs_attention", "СБИС ещё не подтвердил новые размеры в названии карточки. Повторный запрос не отправлялся.")
				}
			}
			s.Stage, s.Ambiguous = "done", false
			return result("synced", "СБИС подтвердил размеры в названии карточки.")
		}
		// First prove every content field and configured-list price from the
		// frozen Update, including legacy receipts which did not send a main
		// price. Only the remaining main-price check may yield to the separate
		// explicitly approved price lane. Never replay or rewrite that Update.
		content := native
		content.BasePriceIncluded = false
		currentOrder := ce.SabySiteOrder(r, s.IDs, s.CheckSitePhotos)
		if currentOrder {
			err = p.verifySabyEditorContent(card, r, content)
			if err == nil {
				err = p.sabyComparePhotoPositions(ctx, card, s.CheckSitePhotos, nil, true)
			}
		} else {
			err = p.verifySabyEditorFields(card, r, content)
		}
		if errors.Is(err, errSabyPhotoOrder) && s.Checks >= 3 && r.Channel.Gallery != nil && native.Gallery != nil &&
			native.Gallery.Order != nil && len(*native.Gallery.Order) == len(r.Images) && len(native.ImageIDs) == len(r.Images) && len(r.Images) > 0 {
			err = p.sabyPhotoPositions(ctx, card, r.Images, native.ImageIDs)
		}
		if err != nil {
			if native.KitRejection != "" && len(r.SabyBundle) > 0 {
				return result("needs_attention", err.Error()+". Ответ СБИС: "+native.KitRejection)
			}
			s.Stage = "verify" // Revoke the price-only exception on content drift.
			if errors.Is(err, errSabyPhotoOrder) && s.Checks < 3 {
				s.Checks++
				return result("queued", "Сверяем обложку и порядок фотографий после обработки в СБИС")
			}
			if errors.Is(err, errSabyDescriptionMismatch) && native.Created {
				// The frozen save and native identity, finalization and EAN have
				// passed readback. Keep the content discrepancy open independently.
				s.IDs.Barcode = sabyConfirmedBarcode(r)
				return ce.Result{Progress: s, Status: "needs_attention", Message: err.Error(), VerifiedSabyIdentity: true}, nil
			}
			return result("needs_attention", err.Error())
		}
		if native.Created || len(r.SabyBundle) > 0 {
			want := r.PriceMinor
			if len(r.SabyBundle) > 0 && s.KitReadbackPrice > 0 {
				want = s.KitReadbackPrice
			}
			merged, readErr := p.Client.readSabyEditorNativeBasePrice(ctx, id, card)
			if len(r.SabyBundle) > 0 {
				if readErr != nil {
					return ce.Result{Progress: s}, readErr
				}
				base, e := sabyEditorBasePriceMatches(merged, want)
				if e != nil {
					return result("needs_attention", e.Error())
				}
				list, e := sabyEditorPriceMatches(merged, p.Client.priceListID, want)
				if e != nil {
					return result("needs_attention", e.Error())
				}
				if !base || !list {
					s.Stage = ce.SabyKitPriceReadback
					return result("needs_attention", "Состав комплекта подтверждён. Ожидается сверка основной цены и прайс-листа СБИС с текущей ценой сайта.")
				}
			} else {
				matched := false
				if readErr == nil {
					matched, readErr = sabyEditorBasePriceMatches(merged, want)
				}
				if readErr != nil || !matched {
					s.Stage = "verify-main-price"
					return result("needs_attention", "Контент СБИС проверен, основная цена — нет. Повторите проверку или отдельно подтвердите изменение цены. Сохранение повторно не отправлялось.")
				}
			}
		}
		s.IDs.Barcode = sabyConfirmedBarcode(r)
		if currentOrder {
			s.IDs.ImageCount = len(s.CheckSitePhotos)
		} else if native.Gallery == nil || native.Gallery.changed() {
			s.IDs.ImageCount = len(native.ImageIDs)
		}
		s.Stage = "done"
		s.Ambiguous = false
		if native.Created {
			return result("created", "Карточка создана в СБИС. Все переданные данные проверены чтением с площадки.")
		}
		return result("synced", "Изменения карточки СБИС сохранены и проверены.")
	}
	if s.Stage == "done" {
		if native.Created {
			return result("created", "Карточка СБИС уже проверена.")
		}
		return result("synced", "Карточка СБИС уже проверена.")
	}
	return result("needs_attention", "Операция СБИС остановлена для проверки. Повторное создание не выполняется.")
}

func sabyEditorCardFields() []string {
	return []string{"CodeList", "Images", "ImageData", "PriceData", "Category", "CategoryName", "CategoryObject", "Number", "Name", "NameBase", "Description", "Identifier", "IsDraft", "VAT", "MeasureUnit", "Path"}
}
func validateSabyEditorPublishRequest(r ce.Request) error {
	return validateSabyEditorRequest(r, false)
}

func validateSabyEditorRequest(r ce.Request, preserveMissingHierarchy bool) error {
	if e := validateBundle(r.SabyBundle); e != nil {
		return e
	}
	if _, err := sabyEditorDescription(r.Description); err != nil {
		return err
	}
	if strings.TrimSpace(r.Name) == "" || r.PriceMinor <= 0 {
		return errors.New("Заполните название и цену сайта для СБИС")
	}
	for _, id := range []string{r.Saby.Category.ID, r.Saby.Folder.ID} {
		if preserveMissingHierarchy && id == "" {
			continue
		}
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 {
			return errors.New("Выберите действительные категорию и раздел СБИС")
		}
	}
	if err := validateSabyEditorEAN13(r.Barcode); err != nil {
		return err
	}
	if r.Channel.Gallery != nil && !slices.Equal(*r.Channel.Gallery, r.Images) {
		return errors.New("Заказанный состав фотографий СБИС отличается от публичной галереи размера")
	}
	if r.Action != "update" && len(r.Images) > 30 {
		return errors.New("Для СБИС можно добавить до 30 фотографий")
	}
	for _, image := range r.Images {
		u, err := url.Parse(image)
		if err != nil || validateSabyEditorImageURL(u) != nil {
			return errors.New("Для СБИС нужны публичные HTTPS-фотографии")
		}
	}
	return nil
}

func sabyEditorPayloadHash(data []byte) string {
	canonical, err := canonicalSabyEditorJSON(data)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(canonical)
	// Existing byte hashes cannot prove a normalized receipt. They remain
	// rejected until explicitly re-prepared from a fresh verified native read.
	return "json-v1:" + hex.EncodeToString(sum[:])
}

// StoredSabySaveProblem explains a stopped send-save using only its durable
// request and receipt. It never leases the job or contacts Saby.
func StoredSabySaveProblem(payloadRaw, progressRaw []byte, priceListID int64) string {
	var s ce.Progress
	if json.Unmarshal(progressRaw, &s) != nil || s.Stage != "send-save" {
		return ""
	}
	var r ce.Request
	if err := ce.DecodePublicationRequest("saby", payloadRaw, &r); err != nil {
		return "Не удалось прочитать сохранённое задание обмена СБИС."
	}
	var native sabyEditorPublishState
	if err := json.Unmarshal(s.Native, &native); err != nil {
		return "Не удалось прочитать подтверждение подготовки данных СБИС."
	}
	if problem := sabyEditorTargetMismatch(r, s.IDs.ProductID); problem != "" {
		return problem
	}
	if native.BasePriceIncluded && !native.Created && len(r.SabyBundle) == 0 {
		return "Подтверждение начальной цены СБИС не относится к созданию карточки."
	}
	if native.BasePriceIncluded && priceListID <= 0 {
		return ""
	}
	problem, reprepare := sabyEditorSaveReview(native, r, s, priceListID)
	if reprepare {
		return "Для уже связанной карточки была подготовлена замена галереи пустым списком. Повторите обмен, чтобы обновить эту карточку с сохранением фотографий."
	}
	return problem
}

func sabyEditorTargetMismatch(r ce.Request, id string) string {
	if (r.SabyID != "" && r.SabyID != id) || (r.ExistingID != "" && r.ExistingID != id) {
		return "Идентификатор карточки СБИС отличается от сохранённой связи. Отправка остановлена."
	}
	return ""
}

func sabyEditorSaveReview(native sabyEditorPublishState, r ce.Request, s ce.Progress, priceListID int64) (problem string, reprepare bool) {
	problem = sabyEditorPreparedProblem(native, r, s.IDs.ProductID, priceListID)
	return problem, problem == sabyEditorGalleryMismatch && sabyEditorLegacyEmptyGallery(native, r, s)
}

const sabyEditorRequestMismatch = "Задание сайта изменилось после подготовки обновления СБИС."

const sabyEditorGalleryMismatch = "Состав фотографий в подготовленном обновлении отличается от сохранённого задания."

func sabyEditorPreparedProblem(native sabyEditorPublishState, r ce.Request, id string, priceListID int64) string {
	return sabyEditorReceiptProblem(native, r, id, priceListID, false)
}

func sabyEditorReceiptProblem(native sabyEditorPublishState, r ce.Request, id string, priceListID int64, readback bool) string {
	switch {
	case native.PreparedID == "" || native.PreparedID != id:
		return "Идентификатор карточки в подготовленном обновлении отличается от сохранённой связи."
	case len(native.PreparedData) == 0 || native.PreparedHash == "" || native.PreparedRequestHash == "":
		return "В задании обмена отсутствует сохранённое подтверждение подготовки данных."
	case sabyEditorPayloadHash(native.PreparedData) != native.PreparedHash:
		return "Данные, подготовленные для СБИС, отличаются от сохранённой копии."
	}
	requestData, _ := json.Marshal(r)
	if sabyEditorPayloadHash(requestData) != native.PreparedRequestHash && !(readback && sabyCompatibleReadback(native, r)) {
		return sabyEditorRequestMismatch
	}

	return sabyEditorReceiptContentProblem(native, r, priceListID)
}

func sabyEditorReceiptContentProblem(native sabyEditorPublishState, r ce.Request, priceListID int64) string {
	if !native.BasePriceIncluded && sabyEditorPreparedContainsBasePrice(native.PreparedData) {
		return "В обновление попала основная цена СБИС без подтверждения её отправки."
	}
	if native.BasePriceIncluded {
		if problem := sabyEditorPreparedPriceProblem(native.PreparedData, priceListID, r.PriceMinor); problem != "" {
			return problem
		}
	}
	photosPrepared := len(r.Images) > 0 && len(native.ImageIDs) >= len(r.Images)
	if native.Created && len(r.Images) == 0 {
		prepared, err := parseSabyEditorNativeRecord(native.PreparedData)
		photosPrepared = err == nil && prepared.value("ImageData") == nil && len(native.Images) == 0
	}
	if native.Gallery != nil {
		photosPrepared = len(native.Images) == len(native.Gallery.Added) && len(native.ImageIDs) >= len(native.Images)
	}
	if r.Channel.Gallery != nil && !r.ProcurementMeasurements {
		photosPrepared = native.Gallery != nil && native.Gallery.Order != nil &&
			len(native.ImageIDs) == len(r.Images) && len(native.Images) == len(native.Gallery.Added)
	}
	if r.ProcurementMeasurements {
		prepared, err := parseSabyEditorNativeRecord(native.PreparedData)
		if err != nil || len(prepared.fields) != 2 || native.Created || native.BasePriceIncluded {
			return "Набор полей в подготовленном обновлении размеров СБИС изменился."
		}
		name, nameErr := prepared.scalarString("Name")
		base, baseErr := prepared.scalarString("NameBase")
		if nameErr != nil || baseErr != nil || name != strings.TrimSpace(r.Name) || base != name {
			return "Название с размерами отличается от подготовленного для СБИС."
		}
		return ""
	}
	if !photosPrepared {
		return sabyEditorGalleryMismatch
	}
	return ""
}

// A create intent could inherit an existing card and freeze an empty ImageData
// replacement despite having no site photos. Recognize only that unsent form.
// The caller checks both hashes, destination, live identity and baseline before
// discarding the prepared data. Readback of a possibly sent save never uses it.
func sabyEditorLegacyEmptyGallery(native sabyEditorPublishState, r ce.Request, s ce.Progress) bool {
	if r.Action != "create" || r.Saby.Mode != "create" || r.ProcurementMeasurements || len(r.Images) != 0 ||
		native.Created || native.BasePriceIncluded || native.Gallery != nil || len(native.Images) != 0 || len(native.ImageIDs) != 0 ||
		s.Ambiguous || !s.CreateAttempted || s.IDs.OfferID == "" || !sabyEditorUUID.MatchString(s.IDs.UUID) {
		return false
	}
	prepared, err := parseSabyEditorNativeRecord(native.PreparedData)
	if err != nil || prepared.value("PriceData") != nil {
		return false
	}
	gallery, err := parseSabyEditorNativeRecordSet(prepared.value("ImageData"))
	return err == nil && len(gallery.rows) == 0
}

// Only semantically stable owned values participate. Saby may rotate gallery
// URLs or price/cache metadata between reads without any catalogue edit.
func sabyEditorBaselineHash(card *sabyEditorNativeRecord, prepared json.RawMessage) (string, error) {
	owned, err := parseSabyEditorNativeRecord(prepared)
	if err != nil {
		return "", err
	}
	semantic := map[string]any{}
	if owned.value("Type") != nil {
		category, e := sabyEditorNativeInt(card.value("TypeCategory"))
		if e != nil {
			return "", e
		}
		semantic["TypeCategory"] = category
	}
	for _, name := range []string{"Name", "NameBase", "Category", "Folder", "Description", "Type"} {
		if _, ok := owned.fields[name]; !ok {
			continue
		}
		var value any
		decoder := json.NewDecoder(strings.NewReader(string(card.value(name))))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil {
			return "", errors.New("СБИС не вернул поле исходной карточки")
		}
		semantic[name] = value
	}
	for field, names := range map[string][]string{
		"CodeList":  {"Id", "Code", "Type", "Order", "Packing", "PartyCode", "AccountCode"},
		"PriceData": {"Id", "PriceList", "Price", "MeasureUnit"},
		"Modifiers": {"@Modifier", "Group@", "Group", "GroupType", "Nomenclature", "BaseQty", "IsKitComposition", "Type", "OrdinalNumber", "IsLinked"},
		"ImageData": {"id", "isMaster", "canEdit", "canDelete", "isMarketImage"},
	} {
		if _, ok := owned.fields[field]; !ok {
			continue
		}
		set, e := parseSabyEditorNativeRecordSet(card.value(field))
		if e != nil {
			return "", e
		}
		rows := []map[string]any{}
		for i := range set.rows {
			row := map[string]any{}
			for _, name := range names {
				raw := set.cell(i, name)
				if len(raw) == 0 {
					continue
				}
				var value any
				decoder := json.NewDecoder(strings.NewReader(string(raw)))
				decoder.UseNumber()
				if decoder.Decode(&value) != nil {
					return "", errors.New("СБИС вернул неподдерживаемое поле таблицы")
				}
				row[name] = value
			}
			rows = append(rows, row)
		}
		semantic[field] = rows
	}
	baseline, err := json.Marshal(semantic)
	if err != nil {
		return "", err
	}
	return sabyEditorPayloadHash(baseline), nil
}

func (p *SabyEditorPublisher) readSabyEditorPublishCard(ctx context.Context, id int64, basePrice bool, kit bool) (*sabyEditorNativeRecord, error) {
	if basePrice {
		return p.Client.readSabyEditorNativeCardWithBasePrice(ctx, id, kit)
	}
	return p.Client.readSabyEditorNativeCard(ctx, id, kit)
}
