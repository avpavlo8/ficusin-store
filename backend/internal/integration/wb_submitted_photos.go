package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"golang.org/x/sync/errgroup"
)

type wbPhotoStorage interface {
	Configured() bool
	Put(context.Context, string, []byte, string) error
	PublicURL(string) string
}

// IsWBPhotoSlotURL reports whether a URL can be reused for a different frame.
func IsWBPhotoSlotURL(source string) bool {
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
		if p.Mock || !IsWBPhotoSlotURL(source) && !slices.Contains(remote, source) {
			continue
		}
		target, err := p.storeWBPhoto(ctx, source)
		if err != nil {
			return false, fmt.Errorf("Фото Wildberries №%d: %w", i+1, err)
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

// Store the exact bytes before returning an immutable editor/publisher reference.
func (p *CatalogPublisher) storeWBPhoto(ctx context.Context, source string) (string, error) {
	if p.WBPhotoStorage == nil || !p.WBPhotoStorage.Configured() {
		return "", errors.New("Для сохранения исходных фото Wildberries требуется хранилище фотографий")
	}
	raw, ext, err := downloadSabyEditorImage(ctx, p.photoClient, source)
	if err != nil {
		return "", fmt.Errorf("Не удалось сохранить исходное фото Wildberries: %w", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 25_000_000/cfg.Height {
		return "", errors.New("Wildberries вернул повреждённое или слишком большое фото")
	}
	if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
		return "", errors.New("Не удалось прочитать изображение Wildberries")
	}
	key := wbSnapshotKey(raw, ext)
	target := p.WBPhotoStorage.PublicURL(key)
	publicURL, err := url.Parse(target)
	if err != nil || validateSabyEditorImageURL(publicURL) != nil {
		return "", errors.New("Хранилище не вернуло публичную HTTPS-ссылку на исходное фото Wildberries")
	}
	if err := p.WBPhotoStorage.Put(ctx, key, raw, http.DetectContentType(raw)); err != nil {
		return "", errors.New("Не удалось записать исходное фото в хранилище. Повторите загрузку")
	}
	return target, nil
}

func wbSnapshotKey(raw []byte, ext string) string {
	return fmt.Sprintf("products/wb/photos/%x.%s", sha256.Sum256(raw), ext)
}

// ImportWBPhotos returns the snapshot in seller order. If any frame fails the
// caller cannot use this gallery as a baseline. Objects already written are
// content-addressed, so concurrent editors and retries use the same keys.
func (p *CatalogPublisher) ImportWBPhotos(ctx context.Context, sources []string) ([]string, error) {
	if len(sources) > 30 {
		return nil, errors.New("Wildberries вернул больше 30 фотографий")
	}
	if p.photoClient == nil {
		reader := *p
		reader.photoClient = newSabyEditorImageClient()
		defer reader.photoClient.CloseIdleConnections()
		p = &reader
	}
	copies := make([]string, len(sources))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(3)
	for i, source := range sources {
		group.Go(func() error {
			if err := gallerySampleSlots.Acquire(ctx, 1); err != nil {
				return err
			}
			defer gallerySampleSlots.Release(1)
			target, err := p.storeWBPhoto(ctx, source)
			if err != nil {
				return fmt.Errorf("Не удалось импортировать фото Wildberries №%d: %w", i+1, err)
			}
			copies[i] = target
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return copies, nil
}

// Compare exact source bytes while the card still points to the same numbered
// slots. A visually similar replacement can contain different product text.
func (m *catalogPhotoMatcher) changedWBPhoto(ctx context.Context, sources, slots []string) (int, error) {
	if m.wbStorage == nil || !m.wbStorage.Configured() || len(sources) != len(slots) {
		return 0, errors.New("не удалось проверить сохранённые исходники Wildberries")
	}
	changed := make([]bool, len(slots))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(3)
	for i, slot := range slots {
		group.Go(func() error {
			if err := gallerySampleSlots.Acquire(ctx, 1); err != nil {
				return err
			}
			defer gallerySampleSlots.Release(1)
			raw, ext, err := downloadSabyEditorImage(ctx, m.client, slot)
			if err != nil {
				return fmt.Errorf("не удалось прочитать фото Wildberries №%d: %w", i+1, err)
			}
			changed[i] = m.wbStorage.PublicURL(wbSnapshotKey(raw, ext)) != sources[i]
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return 0, err
	}
	return slices.Index(changed, true) + 1, nil
}
