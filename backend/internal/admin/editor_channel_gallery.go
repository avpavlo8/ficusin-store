package admin

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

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

// Keep the relative order of every non-cover photo, including marketplace-only
// images. The editor's common order and other channels remain independent.
func (v EditorVariantPlan) publicationGallery(channel string, ch EditorChannel) *[]string {
	gallery := ch.Gallery
	if v.PhotoOrder != nil {
		urls := editorOrderedURLs(v.PhotoOrder, channel == "saby")
		if channel == "flowwow" && len(urls) > ce.FlowwowGalleryLimit {
			urls = urls[:ce.FlowwowGalleryLimit]
		}
		gallery = &urls
	}
	if gallery == nil || v.PhotoCovers[channel] == "" {
		return gallery
	}
	index := slices.Index(*gallery, v.PhotoCovers[channel])
	if index <= 0 {
		return gallery
	}
	urls := slices.Clone(*gallery)
	copy(urls[1:index+1], urls[:index])
	urls[0] = v.PhotoCovers[channel]
	return &urls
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
		if v.PhotoOrder == nil && old.PhotoOrder != nil {
			v.PhotoOrder = old.PhotoOrder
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
		if v.PhotoCovers == nil && len(old.PhotoCovers) > 0 {
			for channel, cover := range old.PhotoCovers {
				if channel != "ozon" && channel != "wb" {
					continue
				}
				ch := v.galleryChannel(channel)
				gallery := v.publicationGallery(channel, *ch)
				if gallery == nil || !slices.Contains(*gallery, cover) {
					continue
				}
				if v.PhotoCovers == nil {
					v.PhotoCovers = map[string]string{}
				}
				v.PhotoCovers[channel] = cover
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
	if err := validateEditorPhotoURLs(*ch.Gallery); err != nil {
		return err
	}
	if b := ch.GalleryBase; b != nil {
		n, err := strconv.ParseInt(b.ProductID, 10, 64)
		if err != nil || n <= 0 || strings.TrimSpace(b.OfferID) == "" || b.Photos == nil || len(b.Photos) > 100 {
			return fmt.Errorf("%w: перечитайте действующую галерею %s", ErrInvalidInput, channel)
		}
		if b.PhotoSources != nil {
			if channel != "wb" || len(b.PhotoSources) > 30 || len(b.PhotoSources) != len(b.Photos) {
				return fmt.Errorf("%w: перечитайте исходные фото Wildberries", ErrInvalidInput)
			}
			for _, source := range b.PhotoSources {
				if err := validateEditorPhotoURL(source); err != nil {
					return err
				}
			}
		}
	}
	return nil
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
		return channel != "wb" || previous.UpdateRequest == nil || !ch.SameGallery(previous.UpdateRequest.Channel)
	}
	// Older workers stopped Ozon updates at this exact pre-import check.
	return channel == "ozon" && previous.Stage == "update" && previous.TaskID == 0 &&
		strings.HasPrefix(message, "Ozon: после объединения получится ") && strings.Contains(message, " фото, максимум 15. На Ozon уже ") &&
		strings.HasSuffix(message, " фото. Выберите, какие фотографии оставить.")
}

func validateEditorPhotoURLs(photos []string) error {
	seen := map[string]bool{}
	for _, image := range photos {
		if err := validateEditorPhotoURL(image); err != nil {
			return err
		}
		if seen[image] {
			return fmt.Errorf("%w: в галерее повторяется фотография", ErrInvalidInput)
		}
		seen[image] = true
	}
	return nil
}

func validateEditorPhotoURL(image string) error {
	u, err := url.Parse(image)
	if err != nil || len(image) > 8192 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || editorVideoURL(u.Path) {
		return fmt.Errorf("%w: нужна публичная HTTPS-ссылка на фотографию", ErrInvalidInput)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip := net.ParseIP(host)
	if !strings.Contains(host, ".") && ip == nil || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local") || ip != nil && (!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		return fmt.Errorf("%w: локальная фотография недоступна на площадке", ErrInvalidInput)
	}
	return nil
}

func editorOrderedURLs(order *[]EditorOrderedPhoto, siteOnly bool) []string {
	out := make([]string, 0, len(*order))
	for _, photo := range *order {
		if !siteOnly || !photo.MarketplaceOnly {
			out = append(out, photo.URL)
		}
	}
	return out
}

// The separate media mutation and plan must describe one site gallery. Otherwise
// old clients could silently publish a photo marked exclusively for marketplaces.
func editorPhotoAlias(siteURL, alias string) string {
	if !strings.HasPrefix(alias, "/") || strings.HasPrefix(alias, "//") {
		return alias
	}
	base, err := url.Parse(siteURL)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return alias
	}
	ref, err := url.Parse(alias)
	if err != nil || ref.Host != "" {
		return alias
	}
	return base.ResolveReference(ref).String()
}

func checkEditorPhotoProjection(ctx context.Context, tx pgx.Tx, productID int64, v EditorVariantPlan, siteURL string) error {
	rows, err := tx.Query(ctx, `SELECT p.object_key,COALESCE(m.large_url,''),COALESCE(m.card_url,'') FROM product_media p LEFT JOIN media_mirror m ON m.source_url=p.object_key WHERE p.product_id=$1 AND p.variant_id=$2 ORDER BY p.sort_order,p.id`, productID, v.VariantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	wanted := editorOrderedURLs(v.PhotoOrder, true)
	index := 0
	for rows.Next() {
		var raw, large, card string
		if err := rows.Scan(&raw, &large, &card); err != nil {
			return err
		}
		if editorVideoURL(raw) || editorVideoURL(large) {
			continue
		}
		if index >= len(wanted) || wanted[index] != editorPhotoAlias(siteURL, raw) && wanted[index] != editorPhotoAlias(siteURL, large) && wanted[index] != editorPhotoAlias(siteURL, card) {
			return fmt.Errorf("%w: список фотографий размера изменился; откройте его заново", ErrEditorConflict)
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if index != len(wanted) {
		return fmt.Errorf("%w: видимые фотографии размера должны совпадать с галереей сайта", ErrEditorConflict)
	}
	_, err = tx.Exec(ctx, `UPDATE product_variants SET site_gallery_explicit=true WHERE product_id=$1 AND id=$2 AND NOT site_gallery_explicit`, productID, v.VariantID)
	return err
}
