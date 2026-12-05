package admin

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func (v *EditorVariantPlan) galleryChannel(channel string) *EditorChannel {
	switch channel {
	case "wb":
		return &v.Marketplace.WB
	case "ozon":
		return &v.Marketplace.Ozon
	default:
		return &v.Flowwow
	}
}

// An omitted gallery from an older client cannot clear a saved channel override.
func inheritEditorChannelGalleries(next *EditorPlan, saved EditorPlan) {
	byID := make(map[int64]EditorVariantPlan, len(saved.Variants))
	for _, v := range saved.Variants {
		byID[v.VariantID] = v
	}
	for i := range next.Variants {
		v := &next.Variants[i]
		old, ok := byID[v.VariantID]
		if !ok {
			continue
		}
		for _, channel := range []string{"wb", "ozon", "flowwow"} {
			to, from := v.galleryChannel(channel), old.galleryChannel(channel)
			if to.Gallery != nil || to.GalleryBase != nil || from.Gallery == nil || to.ReplaceLink || to.PublicationPaused {
				continue
			}
			article := func(ch *EditorChannel) string {
				if ch.Article == nil {
					return ""
				}
				return strings.TrimSpace(*ch.Article)
			}
			if article(to) == article(from) && (to.ExistingID == "" || from.ExistingID == "" || to.ExistingID == from.ExistingID) {
				to.Gallery, to.GalleryBase = from.Gallery, from.GalleryBase
			}
		}
	}
}

func validateEditorChannelGallery(channel string, ch EditorChannel) error {
	if ch.Gallery == nil {
		if ch.GalleryBase != nil {
			return fmt.Errorf("%w: отсутствует итоговая галерея %s", ErrInvalidInput, channel)
		}
		return nil
	}
	limit := 30
	switch channel {
	case "flowwow":
		limit = ce.FlowwowGalleryLimit
	case "ozon":
		limit = 15
	}
	if len(*ch.Gallery) == 0 || len(*ch.Gallery) > limit {
		return fmt.Errorf("%w: выберите от 1 до %d фотографий для %s", ErrInvalidInput, limit, channel)
	}
	seen := map[string]bool{}
	for _, image := range *ch.Gallery {
		u, err := url.Parse(image)
		if err != nil || len(image) > 8192 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || editorVideoURL(u.Path) {
			return fmt.Errorf("%w: для %s нужна публичная HTTPS-ссылка на фотографию", ErrInvalidInput, channel)
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		ip := net.ParseIP(host)
		if !strings.Contains(host, ".") && ip == nil || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local") || ip != nil && (!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			return fmt.Errorf("%w: локальная фотография недоступна на %s", ErrInvalidInput, channel)
		}
		if seen[image] {
			return fmt.Errorf("%w: в галерее %s повторяется фотография", ErrInvalidInput, channel)
		}
		seen[image] = true
	}
	if b := ch.GalleryBase; b != nil {
		n, err := strconv.ParseInt(b.ProductID, 10, 64)
		if err != nil || n <= 0 || strings.TrimSpace(b.OfferID) == "" || b.Photos == nil || len(b.Photos) > 100 {
			return fmt.Errorf("%w: перечитайте действующую галерею %s", ErrInvalidInput, channel)
		}
	}
	return nil
}

func sameEditorGallery(a, b EditorChannel) bool {
	if a.Gallery == nil || b.Gallery == nil || !slices.Equal(*a.Gallery, *b.Gallery) {
		return false
	}
	x, y := a.GalleryBase, b.GalleryBase
	if x == nil || y == nil {
		return x == y
	}
	return x.ProductID == y.ProductID && x.OfferID == y.OfferID && slices.Equal(x.Photos, y.Photos)
}

func verifyEditorGalleryTarget(channel, action, linked string, ch EditorChannel) error {
	b := ch.GalleryBase
	if action == "create" || action == "resolve" {
		if b != nil {
			return fmt.Errorf("%w: привязка для галереи %s изменилась, перечитайте карточку", ErrInvalidInput, channel)
		}
		return nil
	}
	if b != nil && (ch.Article == nil || strings.TrimSpace(*ch.Article) == b.OfferID) {
		if action == "link" && strings.TrimPrefix(ch.ExistingID, "id:") == b.ProductID {
			return nil
		}
		if action == "update" && (linked == b.OfferID || channel == "wb" && linked == b.ProductID) {
			return nil
		}
	}
	return fmt.Errorf("%w: для изменения фотографий %s перечитайте галерею связанной карточки", ErrInvalidInput, channel)
}

func canReviseEditorGallery(channel, status, message string, previous ce.Progress, ch EditorChannel) bool {
	b := ch.GalleryBase
	if ch.Gallery == nil || b == nil || status != "needs_attention" || previous.Ambiguous || previous.ReapplyPayload || b.ProductID != previous.IDs.ProductID || b.OfferID != previous.IDs.OfferID {
		return false
	}
	if previous.Stage == ce.GalleryConflictStage {
		return true
	}
	// Older workers stopped Ozon updates at this exact pre-import check.
	return channel == "ozon" && previous.Stage == "update" && previous.TaskID == 0 &&
		strings.HasPrefix(message, "Ozon: после объединения получится ") && strings.Contains(message, " фото, максимум 15. На Ozon уже ") &&
		strings.HasSuffix(message, " фото. Выберите, какие фотографии оставить.")
}
