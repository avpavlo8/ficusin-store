package admin

import (
	"encoding/json"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

const flowwowLongDescription = "Flowwow: сократите описание до 5000 символов"

const flowwowLockedProducts = "Flowwow: API вернул HTTP 423 (products)"

func flowwowSellerCorrection(message string) bool {
	return strings.HasPrefix(message, `Flowwow: товар не принят — {"name":"Товар с таким названием уже есть`) || strings.HasPrefix(message, "Flowwow допускает до 6 фото.")
}

func stoppedWBPhotoRead(status, message string, p ce.Progress) bool {
	if status == "needs_attention" && p.Stage == "price" && p.PhotoCount != nil && *p.PhotoCount > 0 &&
		(message == "WB не подтвердил фотографии обновлённой карточки" || message == "Фотографии не обновлены. Связь WB изменилась. Цена не отправлялась") {
		return true
	}
	return status == "needs_attention" && (p.Stage == "price" || p.Stage == "price-readback") &&
		p.Checks > 90 && p.PhotoCount != nil && strings.HasSuffix(message, ". Проверьте галерею в кабинете Wildberries.")
}

// Both the availability hint and the locked retry use the same receipt and current target.
func linkedReadRetry(product, variant int64, channel, status, message, remote, offer string, payload []byte, p ce.Progress) (ce.Progress, bool) {
	var r ce.Request
	if remote == "" || offer == "" || json.Unmarshal(payload, &r) != nil || r.ProductID != product || r.VariantID != variant {
		return p, false
	}
	if channel == "wb" {
		h := p.UpdateRequest
		stoppedAfterPhotos := stoppedWBPhotoRead(status, message, p)
		if status == "needs_attention" && message == ce.WBVideoProtected && p.Stage == "media" && !p.Ambiguous && !p.ReapplyPayload &&
			h != nil && !h.PreserveChannelGallery && p.PhotoCount != nil && *p.PhotoCount > 0 &&
			len(p.WBSubmittedPhotos) == 0 && ((h.Channel.Gallery != nil && *p.PhotoCount == len(h.Images) && slices.Equal(h.Images, p.PhotoWrite)) ||
			(h.Channel.Gallery == nil && len(h.Images) > 0 && len(p.PhotoWrite) > 0 && p.WBPhotoMatching)) {
			p.RequireWBVideo = true
			stoppedAfterPhotos = true
		}
		alreadyReadOnly := (status == "needs_attention" || status == "failed") && p.Stage == ce.WBLinkedGalleryReadback
		if !(stoppedAfterPhotos || alreadyReadOnly) || p.PhotoCount == nil || h == nil || h.Action != "updating" || h.ExistingID != remote || h.SellerArticle("wb") != offer ||
			p.IDs.ProductID != remote || p.IDs.OfferID != offer {
			return p, false
		}
		p.Stage = ce.WBLinkedGalleryReadback
		return p, true
	}
	article := strings.TrimSpace(r.SKU)
	if r.Channel.Article != nil {
		article = strings.TrimSpace(*r.Channel.Article)
	}
	if channel == "flowwow" && flowwowSellerCorrection(message) {
		return p, (status == "failed" || status == "needs_attention") && p.Stage == "update" &&
			!p.Ambiguous && !p.ReapplyPayload && !p.CreateAttempted && r.Price == nil && !r.PackagingOnly && !r.ProcurementMeasurements &&
			!r.ApplySiteName && r.Channel.Name == nil && r.Channel.Gallery == nil && article == offer &&
			p.IDs.ProductID == remote && p.IDs.OfferID == offer &&
			(r.Action == "update" && r.ExistingID == offer || r.Action == "link" && r.Channel.ExistingID == remote)
	}
	if channel == "flowwow" && status == "failed" && message == "Flowwow: API вернул HTTP 423 (products/update)" && p.Stage == "update" &&
		p.FlowwowSubmittedText != nil && p.PhotoCount != nil && *p.PhotoCount > 0 && *p.PhotoCount == len(p.PhotoWrite) &&
		p.IDs.ProductID == remote && p.IDs.OfferID == offer && article == offer && r.Price == nil && !r.PackagingOnly && !r.ProcurementMeasurements &&
		(r.Action == "update" && r.ExistingID == offer || r.Action == "link" && r.Channel.ExistingID == remote) {
		p.Stage, p.Ambiguous = "verify", true
		return p, true
	}
	if channel == "flowwow" && p.Stage == ce.FlowwowRetryObservedGallery {
		const categoryLock = "Flowwow: API вернул HTTP 423 (categories/subCategoryProperties)"
		locked := message == categoryLock || strings.HasPrefix(message, categoryLock+" — ") || message == flowwowLockedProducts || strings.HasPrefix(message, flowwowLockedProducts+" — ")
		_, valid := ce.FlowwowPhotoKeys(p.FlowwowObservedOrder)
		// An inherited seller description can be corrected in the seller UI.
		// Rehydrate it only when the editor did not supply an override.
		corrected := message == flowwowLongDescription && !r.ApplySiteDescription && r.Channel.Description == nil
		return p, status == "failed" && (locked || corrected) && valid && article == offer && !p.Ambiguous && !p.CreateAttempted && !p.ReapplyPayload &&
			p.IDs.ProductID == remote && p.IDs.OfferID == offer && p.PhotoCount != nil && *p.PhotoCount == len(p.FlowwowObservedOrder) &&
			slices.Equal(p.PhotoWrite, p.FlowwowObservedOrder) && r.Price == nil && !r.PackagingOnly && !r.ProcurementMeasurements &&
			(r.Action == "update" && r.ExistingID == offer || r.Action == "link" && r.Channel.ExistingID == remote)
	}
	if channel == "flowwow" && (p.Stage == ce.GalleryConflictStage || p.Stage == ce.FlowwowRetrySavedGallery) {
		stopped := p.Stage == ce.GalleryConflictStage && status == "needs_attention" && message == ce.FlowwowUnknownCover
		locked := p.Stage == ce.FlowwowRetrySavedGallery && status == "failed" && strings.HasPrefix(message, flowwowLockedProducts)
		if stopped && !p.Ambiguous && !p.ReapplyPayload &&
			p.PhotoCount == nil && len(p.PhotoWrite) == 0 && !p.PhotoOrderRepairUsed &&
			!r.PackagingOnly && !r.ProcurementMeasurements && r.Price == nil &&
			r.Action == "update" && r.ExistingID == offer && ce.FlowwowKeepsExistingGallery(r, p.SitePhotos) && p.IDs.ProductID == remote && p.IDs.OfferID == offer {
			p.Stage = "update"
			return p, true
		}
		if (!stopped && !locked) || p.Ambiguous || p.CreateAttempted ||
			p.ReapplyPayload || p.PhotoCount != nil || len(p.PhotoWrite) != 0 || p.PhotoOrderRepairUsed ||
			r.PackagingOnly || r.ProcurementMeasurements || r.Price != nil || p.IDs.ProductID != remote ||
			p.IDs.OfferID != offer || !ce.FrozenFlowwowGallery(r, p.IDs) {
			return p, false
		}
		p.Stage = ce.FlowwowRetrySavedGallery
		return p, true
	}
	locked := status == "failed" && (message == flowwowLockedProducts || strings.HasPrefix(message, flowwowLockedProducts+" — "))
	stoppedGallery := stoppedFlowwowGalleryRead(status, message, p)
	legacyVerification := stoppedGallery && strings.HasPrefix(message, "Flowwow пока не подтвердил все поля и фотографии") && r.Action == "update" && len(r.Images) > 0 && p.PhotoCount == nil && len(p.PhotoWrite) == 0
	if channel != "flowwow" || (!locked && !stoppedGallery) || stoppedGallery && !legacyVerification && len(ce.FlowwowSubmittedGallery(r, p)) == 0 {
		return p, false
	}
	switch r.Action {
	case "update", "link", "create", "resolve":
	default:
		return p, false
	}
	if r.Price != nil || article != offer || (r.Action == "update" && r.ExistingID != offer) || (r.Action == "link" && r.Channel.ExistingID != remote) || r.PackagingOnly || r.ProcurementMeasurements {
		return p, false
	}
	if p.Stage == "verify" {
		return p, p.IDs.ProductID == remote && p.IDs.OfferID == offer
	}
	if p.Ambiguous || p.CreateAttempted || r.Action != "update" || (p.Stage != "update" && p.Stage != "") {
		return p, false
	}
	if p.Stage == "update" || p.IDs.ProductID != "" || p.IDs.OfferID != "" {
		if p.IDs.ProductID != remote || p.IDs.OfferID != offer {
			return p, false
		}
	}
	p.Stage = "update"
	p.IDs.ProductID = remote
	p.IDs.OfferID = offer
	return p, true
}

func stoppedFlowwowGalleryRead(status, message string, p ce.Progress) bool {
	return status == "needs_attention" && p.Stage == "verify" && (p.PhotoOrderRepairUsed || strings.HasPrefix(message, "Flowwow пока не подтвердил все поля и фотографии") ||
		strings.HasPrefix(message, "На витрине Flowwow отличается фото №") ||
		strings.HasPrefix(message, "В Flowwow не подтверждено фото сайта №") ||
		strings.HasPrefix(message, "В карточке Flowwow пока отличается фото №") ||
		strings.HasPrefix(message, "В карточке Flowwow изменён порядок фото, начиная с №"))
}

// The previous encoder included the returned zero rate in a category that
// rejects this field. Only that explicit per-item rejection can be corrected.
func rejectedFlowwowPhotoOrderVAT(status, message string, p ce.Progress) bool {
	if status != "needs_attention" || message != `Flowwow: товар не принят — {"vat":"Поле недопустимо"}` ||
		p.Stage != "verify" || !p.PhotoOrderRepairUsed || p.PhotoOrderVATRetry || p.Ambiguous || p.Checks != 0 {
		return false
	}
	var snapshot struct {
		Before []string `json:"before"`
		Item   struct {
			VAT    string   `json:"vat"`
			Offer  string   `json:"offerId"`
			Images []string `json:"images"`
		} `json:"item"`
	}
	return json.Unmarshal(p.PhotoOrderSnapshot, &snapshot) == nil && snapshot.Item.VAT == "0" && snapshot.Item.Offer == p.IDs.OfferID &&
		len(snapshot.Before) > 1 && len(snapshot.Before) == len(snapshot.Item.Images)
}

func canRestoreFlowwowPhotoOrder(product, variant int64, status, message, remote, offer string, payload []byte, p ce.Progress) bool {
	if status == "failed" && p.Stage == ce.FlowwowRestorePhotoOrder && !p.PhotoOrderRepairUsed {
		p.Stage = "verify"
	}
	vatRejected := rejectedFlowwowPhotoOrderVAT(status, message, p)
	if p.Stage != "verify" || (p.PhotoOrderRepairUsed && !vatRejected) || (status != "failed" && status != "needs_attention" && status != "queued") {
		return false
	}
	if status == "failed" && !(message == flowwowLockedProducts || strings.HasPrefix(message, flowwowLockedProducts+" — ")) {
		return false
	}
	if !vatRejected && status != "failed" && !(strings.Contains(message, "фото №") || strings.Contains(message, "порядок фото") || strings.Contains(message, "фото Flowwow")) {
		return false
	}
	_, linked := linkedReadRetry(product, variant, "flowwow", "failed", flowwowLockedProducts, remote, offer, payload, p)
	var r ce.Request
	return linked && json.Unmarshal(payload, &r) == nil && len(ce.FlowwowSubmittedGallery(r, p)) > 1
}
