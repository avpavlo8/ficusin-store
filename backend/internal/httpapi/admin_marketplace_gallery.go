package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
)

type editorGalleryView struct {
	Cards    map[string]ce.GalleryBaseline `json:"cards"`
	Groups   [][]string                    `json:"groups"`
	Errors   map[string]string             `json:"errors"`
	Warnings []string                      `json:"warnings"`
}

func editorMarketplaceGalleryHandler(h adminHandlers, source editorReferenceSource, flowwow flowwowService, siteURL string, match func(context.Context, map[string][]string) ([][]string, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := h.authorize(w, r, admin.PermissionProductsRead); !ok {
			return
		}
		query := r.URL.Query()
		var id, variant int64
		var plan admin.EditorPlanView
		if r.PathValue("id") != "" {
			var ok bool
			id, ok = pathID(w, r)
			if !ok {
				return
			}
			var e error
			variant, e = strconv.ParseInt(query.Get("variantId"), 10, 64)
			if e != nil || variant <= 0 {
				writeJSON(w, 400, errorResponse{Error: "Укажите вариант товара"})
				return
			}
			repo, ok := h.repository.(editorPlanRepository)
			if !ok {
				writeJSON(w, 503, errorResponse{Error: "Карточки площадок недоступны"})
				return
			}
			plan, e = repo.ReadEditorPlan(r.Context(), id)
			if e != nil {
				h.failed(w, "read marketplace gallery links", e)
				return
			}
			if _, exists := plan.Links[variant]; !exists {
				writeJSON(w, 404, errorResponse{Error: "Рабочий вариант товара не найден"})
				return
			}
		}
		links := plan.Links[variant]
		out := editorGalleryView{Cards: map[string]ce.GalleryBaseline{}, Groups: [][]string{}, Errors: map[string]string{}, Warnings: []string{}}
		var saved admin.EditorVariantPlan
		for _, v := range plan.Config.Variants {
			if v.VariantID == variant {
				saved = v
				break
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
		defer cancel()
		type read struct {
			channel string
			gallery ce.GalleryBaseline
			err     error
		}
		responses := make(chan read, 3)
		count := 0
		for _, ch := range []string{"wb", "ozon", "flowwow"} {
			link := links[ch]
			override := query.Has(ch + "Article")
			article := strings.TrimSpace(query.Get(ch + "Article"))
			if len(article) > 500 {
				writeJSON(w, 400, errorResponse{Error: "Слишком длинный артикул площадки"})
				return
			}
			if override && article == "" || !override && (link == "" || saved.PublicationPaused(ch)) {
				continue
			}
			if !override && link == "!ambiguous" {
				out.Errors[ch] = "Найдено несколько связей. Уточните артикул площадки."
				continue
			}
			count++
			go func() {
				gallery, err := readEditorGallery(ctx, source, flowwow, ch, link, plan.Articles[variant][ch], article)
				responses <- read{ch, gallery, err}
			}()
		}
		sources := map[string][]string{}
		for range count {
			v := <-responses
			if v.err != nil {
				out.Errors[v.channel] = v.err.Error()
				continue
			}
			out.Cards[v.channel] = v.gallery
			sources[v.channel] = v.gallery.Photos
		}
		if len(sources) > 0 && query.Get("galleryMatch") != "skip" {
			aliases := map[string][]string{}
			if id > 0 {
				addGallerySiteSources(ctx, h.repository, id, variant, siteURL, sources, aliases, &out)
			}
			if saved.PhotoOrder != nil {
				for _, photo := range *saved.PhotoOrder {
					sources["site"] = append(sources["site"], photo.URL)
				}
			}
			if plan.PublicationMode != "mock" {
				var complete bool
				out.Groups, complete = match(ctx, sources)
				if !complete {
					out.Warnings = append(out.Warnings, "Часть фотографий не удалось сравнить. Они показаны отдельно.")
				}
			}
			for i, g := range out.Groups {
				for _, url := range g {
					if more := aliases[url]; len(more) > 0 {
						out.Groups[i] = append(out.Groups[i], more...)
						delete(aliases, url)
					}
				}
			}
			for address, more := range aliases {
				out.Groups = append(out.Groups, append([]string{address}, more...))
			}
		}
		writeJSON(w, 200, out)
	}
}

func addGallerySiteSources(ctx context.Context, repo adminRepository, id, variant int64, siteURL string, sources map[string][]string, aliases map[string][]string, out *editorGalleryView) {
	if media, ok := repo.(interface {
		ListProductMedia(context.Context, int64) ([]admin.ProductMedia, error)
	}); ok {
		items, err := media.ListProductMedia(ctx, id)
		if err != nil {
			out.Warnings = append(out.Warnings, "Не удалось сравнить фотографии сайта с фотографиями площадок.")
		}
		base, _ := url.Parse(siteURL)
		for _, item := range items {
			if item.VariantID != nil && *item.VariantID != variant {
				continue
			}
			address := item.URL
			if strings.HasPrefix(address, "/") && !strings.HasPrefix(address, "//") && base != nil && base.Scheme == "https" {
				if relative, err := url.Parse(address); err == nil {
					address = base.ResolveReference(relative).String()
					aliases[address] = append(aliases[address], item.URL)
				}
			}
			sources["site"] = append(sources["site"], address)
		}
	}
}

func readEditorGallery(ctx context.Context, source editorReferenceSource, flowwow flowwowService, ch, link, linkedArticle, override string) (ce.GalleryBaseline, error) {
	var card *ce.RemoteCard
	var err error
	var none ce.GalleryBaseline
	article := override
	if article == "" && (ch == "flowwow" || ch == "wb" && link == linkedArticle) {
		article = link
	}
	// Preserve the saved WB nmID when resolving its own seller article.
	wbID, parseErr := strconv.ParseUint(link, 10, 64)
	pinnedWB := ch == "wb" && parseErr == nil && wbID > 0 && link != linkedArticle && (override == "" || override == linkedArticle)
	if article != "" && !pinnedWB {
		reader, ok := source.(editorArticleCardSource)
		if ch == "flowwow" {
			reader, ok = flowwow.(editorArticleCardSource)
		}
		if !ok {
			return none, errors.New("Подключение площадки недоступно")
		}
		card, err = reader.ReadEditorCardByArticle(ctx, ch, article)
	} else {
		reader, ok := source.(editorCardSource)
		if !ok {
			return none, errors.New("Подключение площадки недоступно")
		}
		var remote ce.RemoteCard
		remote, err = reader.ReadLinkedEditorCard(ctx, ch, link, linkedArticle)
		card = &remote
	}
	if err != nil {
		return none, err
	}
	if card == nil || card.StaleLink != nil || !matchesGalleryIdentity(ch, link, article, linkedArticle, pinnedWB, card.ExternalIDs) {
		return none, errors.New("Площадка не подтвердила связь с выбранной карточкой. Проверьте артикул.")
	}

	if card.Gallery == nil {
		return none, errors.New("Площадка не вернула полный список фотографий. Повторите чтение галереи.")
	}
	for _, photo := range *card.Gallery {
		if !integration.IsEditorGalleryPhotoURL(photo) {
			return none, errors.New("Площадка вернула непригодный адрес фотографии. Повторите чтение галереи.")
		}
	}
	return ce.GalleryBaseline{ProductID: card.ExternalIDs.ProductID, OfferID: card.ExternalIDs.OfferID, Photos: append([]string{}, (*card.Gallery)...)}, nil
}

func matchesGalleryIdentity(channel, link, article, savedArticle string, pinnedWB bool, ids ce.RemoteIDs) bool {
	if ids.ProductID == "" || ids.OfferID == "" || pinnedWB && ids.ProductID != link {
		return false
	}
	if article != "" {
		return ids.OfferID == article
	}
	if channel == "wb" {
		if savedArticle != "" {
			return ids.OfferID == savedArticle
		}
		return ids.ProductID == link || ids.OfferID == link
	}
	return ids.OfferID == link
}
