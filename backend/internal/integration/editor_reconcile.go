package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type EditorReconciler struct {
	Markets *MarketplaceExecutor
	Flowwow *FlowwowClient
	Saby    *SabyClient
}

func (s *EditorReconciler) Compare(ctx context.Context, in ce.ReconcileInput) (ce.ReconcileView, map[string]func(context.Context) error, error) {
	var view ce.ReconcileView
	writes := map[string]func(context.Context) error{}
	if in.Mode != "live" && in.Mode != "mock" {
		return view, nil, errors.New("обмен с площадкой выключен")
	}
	r := in.Request
	ch := in.Channel
	article := r.SellerArticle(ch)
	_, description := catalogContent(r)
	var actualArticle, actualDescription string
	var gallery *ce.RemoteGallery
	var descWrite func(context.Context) error
	publisher := CatalogPublisher{Executor: s.Markets, Mock: in.Mode == "mock"}
	switch ch {
	case "wb", "ozon":
		if !s.Markets.Configured(ch) {
			return view, nil, errors.New("подключение площадки не настроено")
		}
		remote, ids, err := publisher.hydrateCatalogUpdate(ctx, ch, ce.Request{ExistingID: in.Link})
		if err != nil {
			return view, nil, err
		}
		view.RemoteID, actualArticle, actualDescription, gallery = ids.ProductID, ids.OfferID, remote.Description, ids.Gallery
	case "flowwow":
		card, err := s.Flowwow.find(ctx, in.Link, in.BoundID)
		if err != nil {
			return view, nil, err
		}
		if card == nil || card.IsArchived {
			return view, nil, errors.New("активная карточка Flowwow по сохранённой связи не найдена")
		}
		view.RemoteID, actualArticle, actualDescription = fmt.Sprint(card.ProductID), card.OfferID, card.Description
		if r.Channel.Article == nil {
			article = r.SKU
		}
		if r.Channel.Content == nil {
			description = r.Description
		}
		if flowwowPlainText(description) == flowwowPlainText(actualDescription) {
			actualDescription = description
		}
		r.Images = flowwowImages(r.Images)
		gallery = &ce.RemoteGallery{Photos: card.Images}
	case "saby":
		if in.Mode != "live" {
			return view, nil, errors.New("чтение СБИС доступно в рабочем кабинете")
		}
		id, err := strconv.ParseInt(in.Link, 10, 64)
		if err != nil || id < 1 {
			return view, nil, errors.New("проверьте ID карточки СБИС")
		}
		card, err := s.Saby.readSabyEditorNativeCard(ctx, id)
		if err != nil {
			return view, nil, err
		}
		view.RemoteID, err = card.scalarString("Id")
		if err != nil || view.RemoteID != in.Link {
			return view, nil, errors.New("СБИС не подтвердил ID карточки")
		}
		actualArticle, _ = card.scalarString("Number")
		article = r.Saby.ExistingCode
		description = sabyEditorContentDescription(r)
		var readable bool
		actualDescription, readable = sabyDescriptionText(card.value("Description"))
		desired, err := sabyEditorDescription(description)
		if err != nil {
			return view, nil, err
		}
		if sabyEditorDescriptionMatches(card.value("Description"), desired) {
			actualDescription = description
		}
		if !readable {
			actualDescription = "Формат описания СБИС не распознан"
		} else if validateSabyEditorNativeIdentity(card, r, ce.RemoteIDs{}) == nil {
			data, err := card.selectFields(map[string]json.RawMessage{"Description": desired})
			if err != nil {
				return view, nil, err
			}
			descWrite = func(c context.Context) error {
				return s.Saby.sabyEditorWriteRPCOnce(c, "Nomenclature.Update", map[string]any{"Id": id, "Data": data, "Option": sabyRecord(map[string]any{})}, nil)
			}
		}
		if set, e := parseSabyEditorNativeRecordSet(card.value("ImageData")); e == nil {
			gallery = &ce.RemoteGallery{}
			for i := range set.rows {
				var u string
				_ = json.Unmarshal(set.cell(i, "fullUrl"), &u)
				if strings.HasPrefix(u, "https://") {
					gallery.Photos = append(gallery.Photos, u)
				} else {
					gallery.Incomplete = true
				}
			}
		}
	default:
		return view, nil, errors.New("неизвестная площадка")
	}
	if in.BoundID != "" && view.RemoteID != in.BoundID {
		return view, nil, errors.New("ID площадки отличается от подтверждённой привязки")
	}
	add := func(key, label, want, got, action string) {
		f := ce.FieldDifference{Field: key, Label: label, Expected: want, Actual: got, Status: "equal"}
		if want != got {
			f.Status = "different"
			f.Action = action
			if action == "" {
				f.Note = "Проверьте поле в кабинете площадки"
			}
		}
		view.Fields = append(view.Fields, f)
	}
	local := "adopt"
	if ch == "saby" {
		local = ""
	}
	add("article", "Артикул", article, actualArticle, local)
	descAction := local
	if descWrite != nil {
		descAction = "send"
		writes["description"] = descWrite
	}
	add("description", "Описание", description, actualDescription, descAction)
	if gallery == nil || gallery.Incomplete {
		view.Fields = append(view.Fields, ce.FieldDifference{Field: "gallery", Label: "Фотографии", Status: "unknown", Note: "Площадка вернула неполную галерею"})
		return view, writes, nil
	}
	m := newCatalogPhotoMatcher(nil)
	m.flowwow = ch == "flowwow"
	m.wildberries = ch == "wb"
	seen := map[int]bool{}
	for i, u := range r.Images {
		key := fmt.Sprintf("photo-%d", i+1)
		f := ce.FieldDifference{Field: key, Label: fmt.Sprintf("Фото %d", i+1), Expected: u}
		matches, err := m.matches(ctx, u, gallery.Photos, true)
		switch {
		case err != nil || len(matches) > 1:
			f.Status = "unknown"
			f.Note = "Не удалось однозначно сопоставить изображение"
		case len(matches) == 1:
			j := matches[0]
			seen[j] = true
			f.Actual = gallery.Photos[j]
			f.Status = "equal"
			if ch == "flowwow" && i != j {
				f.Status = "different"
				f.Note = fmt.Sprintf("На площадке позиция %d", j+1)
			}
		default:
			f.Status = "different"
			f.Note = "Фото отсутствует на площадке"
			list := append(slices.Clone(gallery.Photos), u)
			if write := publisher.singleGalleryWrite(ch, view.RemoteID, actualArticle, gallery, list); write != nil {
				f.Action = "send"
				writes[key] = write
			}

		}
		view.Fields = append(view.Fields, f)
	}
	removed, _ := catalogSitePhotoDelta(in.Baseline, r.Images)
	owned := map[int]bool{}
	for _, source := range removed {
		indices, e := m.matches(ctx, source, gallery.Photos, false)
		if e == nil && len(indices) == 1 {
			owned[indices[0]] = true
		}
	}
	for i, u := range gallery.Photos {
		if seen[i] {
			continue
		}
		f := ce.FieldDifference{Field: fmt.Sprintf("remote-%d", i), Label: fmt.Sprintf("Фото площадки %d", i+1), Actual: u, Status: "remote", Note: "Нет подтверждённого совпадения с фото сайта"}
		if owned[i] {
			f.Status = "different"
			f.Note = "Ранее отправленное фото удалено из каталога"
			// A failed match against another current photo cannot establish that this file is obsolete.
			safe := true
			for _, row := range view.Fields {
				if strings.HasPrefix(row.Field, "photo-") && row.Status == "unknown" {
					safe = false
				}
			}
			if safe {
				list := slices.Delete(slices.Clone(gallery.Photos), i, i+1)
				if write := publisher.singleGalleryWrite(ch, view.RemoteID, actualArticle, gallery, list); write != nil {
					f.Action = "send"
					writes[f.Field] = write
				}
			}
		}
		view.Fields = append(view.Fields, f)
	}

	return view, writes, nil
}
func safeWBVideo(raw string) bool {
	if raw == "" {
		return true
	}
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && (strings.HasSuffix(strings.ToLower(u.Path), ".mp4") || strings.HasSuffix(strings.ToLower(u.Path), ".mov"))
}

func (p *CatalogPublisher) singleGalleryWrite(ch, target, offer string, observed *ce.RemoteGallery, next []string) func(context.Context) error {
	if ch != "wb" && ch != "ozon" || validateCatalogPhotos(ch, next, p.Mock) != nil || (ch == "wb" && !safeWBVideo(observed.Video)) || (ch == "ozon" && !observed.OzonAuxKnown) {
		return nil
	}
	id, err := strconv.ParseInt(target, 10, 64)
	if err != nil || id < 1 {
		return nil
	}
	return func(ctx context.Context) error {
		key := target
		if ch == "ozon" {
			key = "id:" + target
		}
		current, e := p.lookup(ctx, ch, key, false)
		if e != nil {
			return e
		}
		if current.ProductID != target || current.OfferID != offer || !reflect.DeepEqual(current.Gallery, observed) {
			return errors.New("состав галереи изменился, повторите сверку")
		}
		if ch == "ozon" {
			payload := map[string]any{"product_id": id, "images": next}
			if len(observed.Ozon360) > 0 {
				payload["images360"] = observed.Ozon360
			}
			if observed.OzonColor != "" {
				payload["color_image"] = observed.OzonColor
			}
			var out struct{ Result json.RawMessage }
			if e = p.write(ctx, ch, "/v1/product/pictures/import", payload, &out); e != nil {
				return e
			}
			if len(out.Result) == 0 {
				return errors.New("Ozon не подтвердил приём фотографий")
			}
			return nil
		}
		list := slices.Clone(next)
		if observed.Video != "" {
			list = append(list, observed.Video)
		}
		var out struct {
			Error     bool
			ErrorText string
		}
		if e = p.write(ctx, ch, "/content/v3/media/save", map[string]any{"nmId": id, "data": list}, &out); e != nil {
			return e
		}
		if out.Error {
			return errors.New(safeRemoteMessage(out.ErrorText))
		}
		return nil
	}
}
