package admin

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"strings"
)

// An unrelated edit is not consent to replay a refused write. Keep the
// unresolved receipt visible and let an explicit retry recheck its target.
func stoppedContentUpdate(channel, status, message string, raw []byte, p ce.Progress) bool {
	if status != "failed" && status != "needs_attention" {
		return false
	}
	var r ce.Request
	if json.Unmarshal(raw, &r) != nil || r.Action != "update" || r.PackagingOnly || r.ProcurementMeasurements || r.Price != nil {
		return false
	}
	switch channel {
	case "wb", "flowwow", "ozon":
		return p.Stage == ce.CurrentGalleryCheck || p.Stage == ce.WBLinkedGalleryReadback || p.Stage == "verify-gallery-on-save" ||
			strings.HasPrefix(message, "Найдено несколько совпадений фотографий") || strings.Contains(message, "нет в текущей схеме подкатегории") ||
			p.Stage == ce.GalleryConflictStage || p.Stage == ce.OzonImportSkipped || p.Stage == ce.OzonPlanRead || p.Stage == "ozon-rejected" || p.Stage == ce.OzonModerationReadback ||
			message == ce.WBVideoProtected || strings.HasPrefix(message, "Flowwow: API вернул HTTP 423 (products/update)") ||
			strings.HasPrefix(message, "Flowwow: товар не принят") || strings.HasPrefix(message, "Flowwow: сократите описание") ||
			strings.HasPrefix(message, "Ozon: после объединения получится ") || strings.Contains(message, "Связь WB изменилась") ||
			strings.HasPrefix(message, "связанная карточка") || strings.HasPrefix(message, "для wb допустимо максимум") ||
			strings.HasPrefix(message, "Flowwow допускает до") || p.Stage == "verify" && status == "needs_attention"
	}
	return false
}

func failedInitialLookup(ch, message string) bool {
	return (ch == "wb" || ch == "ozon") && (message == "связанная карточка не найдена на площадке" || message == "связанная карточка Wildberries не найдена" || message == "не удалось получить характеристики связанной карточки")
}

func retryInitialLookup(product, variant int64, ch, link string, raw []byte, p ce.Progress) bool {
	var r ce.Request
	return link != "" && link != "!ambiguous" && p.Stage == "" && !p.CreateAttempted && !p.Ambiguous && !p.ReapplyPayload && p.TaskID == 0 && p.UpdateRequest == nil &&
		json.Unmarshal(raw, &r) == nil && r.ProductID == product && r.VariantID == variant && r.Action == "update" && r.ExistingID == link && r.Price == nil &&
		!r.PackagingOnly && !r.ProcurementMeasurements && (ch == "wb" && r.SellerArticle(ch) != "" || ch == "ozon" && initialOzonArticleMatches(r, link))
}

// Legacy updates sometimes have only the local SKU in the shared article.
// The caller already checked ExistingID against the unique current link.
// Hydration reads that exact offer and supplies its seller article and barcode.
func initialOzonArticleMatches(r ce.Request, link string) bool {
	if r.SellerArticle("ozon") == link {
		return true
	}
	return r.Channel.Article == nil && r.Marketplace.Ozon.Article == nil &&
		r.Channel.Gallery == nil && r.Channel.GalleryBase == nil && !r.Channel.ReplaceLink &&
		r.Channel.ExistingID == "" && r.Channel.StaleLinkID == "" && r.Channel.ConfirmedNewArticle == "" &&
		(r.SellerArticle("ozon") == "" || r.SellerArticle("ozon") == r.SKU)
}
