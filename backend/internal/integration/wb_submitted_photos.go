package integration

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type wbPhotoStorage interface {
	Configured() bool
	Put(context.Context, string, []byte, string) error
	PublicURL(string) string
}

func wbPhotoSlotURL(source string) bool {
	u, err := url.Parse(source)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, domain := range []string{"wbbasket.ru", "wbcontent.net", "wbstatic.net", "wbbasket.net"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// A WB CDN URL identifies a numbered slot. After a reorder it can serve a
// different image. Give WB an immutable source and persist it before the POST.
func (p *CatalogPublisher) prepareWBSubmittedPhotos(ctx context.Context, media, remote []string, s *ce.Progress) (bool, error) {
	submitted := slices.Clone(media)
	for i, source := range media {
		if copy := s.WBPhotoCopies[source]; copy != "" {
			submitted[i] = copy
			continue
		}
		if p.Mock || !wbPhotoSlotURL(source) && !slices.Contains(remote, source) {
			continue
		}
		if p.WBPhotoStorage == nil || !p.WBPhotoStorage.Configured() {
			return false, errors.New("Для сохранения исходных фото Wildberries требуется хранилище фотографий")
		}
		raw, ext, err := downloadSabyEditorImage(ctx, p.photoClient, source)
		if err != nil {
			return false, fmt.Errorf("Не удалось сохранить исходное фото Wildberries №%d: %w", i+1, err)
		}
		key := fmt.Sprintf("marketplace/wb/photos/%x.%s", sha256.Sum256(raw), ext)
		target := p.WBPhotoStorage.PublicURL(key)
		publicURL, err := url.Parse(target)
		if err != nil || validateSabyEditorImageURL(publicURL) != nil {
			return false, errors.New("Хранилище не вернуло публичную HTTPS-ссылку на исходное фото Wildberries")
		}
		if err := p.WBPhotoStorage.Put(ctx, key, raw, http.DetectContentType(raw)); err != nil {
			return false, err
		}
		if s.WBPhotoCopies == nil {
			s.WBPhotoCopies = map[string]string{}
		}
		submitted[i] = target
		s.WBPhotoCopies[source] = submitted[i]
	}
	if len(s.WBSubmittedPhotos) > 0 && !slices.Equal(s.WBSubmittedPhotos, submitted) {
		return false, errors.New("Состав фотографий Wildberries изменился перед отправкой. Откройте актуальную галерею")
	}
	prepared := len(s.WBSubmittedPhotos) == 0 && len(s.WBPhotoCopies) > 0
	s.WBSubmittedPhotos = submitted
	return prepared, nil
}
