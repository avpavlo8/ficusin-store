package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/photos"
	"github.com/jackc/pgx/v5"
)

// productPhotoStorage is deliberately the tiny slice the HTTP layer needs.
// S3 credentials remain server-side; the browser only sends an image file.
type productPhotoStorage interface {
	Configured() bool
	Put(context.Context, string, []byte, string) error
	PublicURL(string) string
}

type editorUploadRepository interface {
	BeginEditorUpload(context.Context, admin.Actor, int64, string, string, string) (bool, error)
	CompleteEditorUpload(context.Context, admin.Actor, int64, string) error
}

type productMediaRepository interface {
	ListProductMedia(context.Context, int64) ([]admin.ProductMedia, error)
	AddUploadedProductMedia(context.Context, admin.Actor, int64, string, string, string) (admin.ProductMedia, error)
	DeleteProductMedia(context.Context, admin.Actor, int64, int64) error
	SetPrimaryProductMedia(context.Context, admin.Actor, int64, int64) error
}

func listProductMediaHandler(adminAPI adminHandlers) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		_, _, ok := adminAPI.authorize(response, request, admin.PermissionProductsRead)
		if !ok {
			return
		}
		productID, ok := pathID(response, request)
		if !ok {
			return
		}
		provider, ok := adminAPI.repository.(productMediaRepository)
		if !ok {
			adminAPI.failed(response, "product media unavailable", errors.New("product media unavailable"))
			return
		}
		items, err := provider.ListProductMedia(request.Context(), productID)
		if err != nil {
			adminAPI.failed(response, "list product media", err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"media": items})
	}
}

var productUploadSlots = make(chan struct{}, 1)

const maxProductPhotoBytes = 12 << 20

func uploadProductMediaHandler(adminAPI adminHandlers, storage productPhotoStorage) http.HandlerFunc {
	return productPhotoHandler(adminAPI, storage, false)
}
func productPhotoHandler(adminAPI adminHandlers, storage productPhotoStorage, stage bool) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		// Both S3 writes, database calls and slot wait share a budget below the
		// server's 30s WriteTimeout. Leave time to send the failure response.
		started := time.Now()
		ctx, cancel := context.WithTimeout(request.Context(), 22*time.Second)
		defer cancel()
		request = request.WithContext(ctx)
		_, actor, ok := adminAPI.authorize(response, request, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		productID, ok := pathID(response, request)
		if !ok {
			return
		}
		if storage == nil || !storage.Configured() {
			writeJSON(response, http.StatusServiceUnavailable, errorResponse{Error: "Хранилище фотографий не настроено"})
			return
		}
		provider, ok := adminAPI.repository.(productMediaRepository)
		if !ok {
			adminAPI.failed(response, "product media unavailable", errors.New("product media unavailable"))
			return
		}

		select {
		case productUploadSlots <- struct{}{}:
			defer func() { <-productUploadSlots }()
		case <-ctx.Done():
			photoUploadFailure(adminAPI, response, "queue", productID, started, ctx.Err())
			return
		}
		logPhotoMemory(adminAPI, productID, "receive")
		request.Body = http.MaxBytesReader(response, request.Body, maxProductPhotoBytes+1<<20)
		if err := request.ParseMultipartForm(maxProductPhotoBytes); err != nil {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Файл слишком большой или повреждён"})
			return
		}
		file, _, err := request.FormFile("file")
		if err != nil {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Выберите фотографию"})
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxProductPhotoBytes+1))
		if err != nil || len(raw) == 0 || len(raw) > maxProductPhotoBytes {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Фотография должна быть не больше 12 МБ"})
			return
		}
		contentType := http.DetectContentType(raw)
		if contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/gif" {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Поддерживаются JPEG, PNG и GIF"})
			return
		}

		var token string
		var repo editorUploadRepository
		if stage {
			hash := sha256.New()
			fmt.Fprintf(hash, "%d/%d/", productID, actor.CustomerID)
			hash.Write(raw)
			token = hex.EncodeToString(hash.Sum(nil))
			if repo, ok = adminAPI.repository.(editorUploadRepository); !ok {
				adminAPI.failed(response, "stage photo", errors.New("staging unavailable"))
				return
			}
		} else {
			tokenBytes := make([]byte, 16)
			if _, err := rand.Read(tokenBytes); err != nil {
				adminAPI.failed(response, "create product media token", err)
				return
			}
			token = hex.EncodeToString(tokenBytes)
		}
		prefix := fmt.Sprintf("products/%d/%s", productID, token)
		cardKey, largeKey := prefix+"-card.jpg", prefix+"-large.jpg"
		if stage {
			ready, err := repo.BeginEditorUpload(request.Context(), actor, productID, token, storage.PublicURL(cardKey), storage.PublicURL(largeKey))
			if err != nil {
				adminAPI.failed(response, "stage photo", err)
				return
			}
			if ready {
				writeJSON(response, 201, map[string]string{"token": token, "url": storage.PublicURL(largeKey)})
				return
			}
		}
		if ctx.Err() != nil {
			photoUploadFailure(adminAPI, response, "before_resize", productID, started, ctx.Err())
			return
		}
		logPhotoMemory(adminAPI, productID, "resize")
		resizeStarted := time.Now()
		cpuStart := photoProcessMillis()
		card, large, err := photos.ProductCopies(raw)
		resizeMS := time.Since(resizeStarted).Milliseconds()
		cpuResize := photoProcessMillis()
		var cardMS, largeMS int64 = -1, -1
		defer func() {
			cpuEnd := photoProcessMillis()
			resizeCPU, totalCPU := int64(-1), int64(-1)
			if cpuStart >= 0 && cpuResize >= cpuStart && cpuEnd >= cpuResize {
				resizeCPU, totalCPU = cpuResize-cpuStart, cpuEnd-cpuStart
			}
			adminAPI.logger.Info(fmt.Sprintf("product photo timing product=%d resize_ms=%d card_ms=%d large_ms=%d process_resize_cpu_ms=%d process_cpu_ms=%d elapsed_ms=%d", productID, resizeMS, cardMS, largeMS, resizeCPU, totalCPU, time.Since(started).Milliseconds()), "request_id", response.Header().Get("X-Request-ID"))
		}()
		if err != nil {
			writeJSON(response, 400, errorResponse{Error: "Не удалось прочитать фотографию. Проверьте формат и разрешение до 64 Мп."})
			return
		}
		logPhotoMemory(adminAPI, productID, "card")
		cardStart := time.Now()
		err = storage.Put(ctx, cardKey, card, "image/jpeg")
		cardMS = time.Since(cardStart).Milliseconds()
		if err != nil {
			photoUploadFailure(adminAPI, response, "card", productID, started, err)
			return
		}
		logPhotoMemory(adminAPI, productID, "large")
		largeStart := time.Now()
		err = storage.Put(ctx, largeKey, large, "image/jpeg")
		largeMS = time.Since(largeStart).Milliseconds()
		if err != nil {
			photoUploadFailure(adminAPI, response, "large", productID, started, err)
			return
		}
		if stage {
			if err := repo.CompleteEditorUpload(request.Context(), actor, productID, token); err != nil {
				adminAPI.failed(response, "finish photo", err)
				return
			}
			writeJSON(response, http.StatusCreated, map[string]string{"token": token, "url": storage.PublicURL(largeKey)})
			return
		}
		item, err := provider.AddUploadedProductMedia(
			request.Context(), actor, productID, "upload://"+token,
			storage.PublicURL(cardKey), storage.PublicURL(largeKey),
		)
		if err != nil {
			adminAPI.failed(response, "save product media", err)
			return
		}
		writeJSON(response, http.StatusCreated, map[string]any{"media": item})
	}
}

// Emit before each potentially blocking step so that a lost connection
// or a killed process does not erase the last known memory reading.
func logPhotoMemory(api adminHandlers, id int64, stage string) {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}, {Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/gomemlimit:bytes"}}
	metrics.Read(samples)
	const mib = 1 << 20
	api.logger.Info(fmt.Sprintf("product photo product=%d stage=%s go_mib=%d heap_mib=%d limit_mib=%d", id, stage, (samples[0].Value.Uint64()-samples[1].Value.Uint64())/mib, samples[2].Value.Uint64()/mib, samples[3].Value.Uint64()/mib))
}

// The hosting panel shows only the message. Keep URLs, signatures and raw
// storage errors out of it and of the client response.
func photoUploadFailure(api adminHandlers, w http.ResponseWriter, phase string, id int64, started time.Time, err error) {
	category := "storage"
	var dns *net.DNSError
	var n net.Error
	var op *net.OpError
	switch {
	case errors.As(err, &dns):
		category = "dns"
	case errors.Is(err, context.Canceled):
		category = "canceled"
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &n) && n.Timeout()):
		category = "timeout"
	case errors.As(err, &op):
		category = "network"
	}
	api.logger.Error(fmt.Sprintf("product photo failed stage=%s cause=%s product=%d elapsed_ms=%d", phase, category, id, time.Since(started).Milliseconds()), "request_id", w.Header().Get("X-Request-ID"))
	writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Не удалось загрузить фото. Повторите сохранение позже."})
}

func deleteProductMediaHandler(adminAPI adminHandlers) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		_, actor, ok := adminAPI.authorize(response, request, admin.PermissionProductsManage)
		if !ok {
			return
		}
		productID, ok := pathID(response, request)
		if !ok {
			return
		}
		mediaID, err := strconv.ParseInt(strings.TrimSpace(request.PathValue("mediaId")), 10, 64)
		if err != nil || mediaID < 1 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректная фотография"})
			return
		}
		provider, ok := adminAPI.repository.(productMediaRepository)
		if !ok {
			adminAPI.failed(response, "product media unavailable", errors.New("product media unavailable"))
			return
		}
		if err := provider.DeleteProductMedia(request.Context(), actor, productID, mediaID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeJSON(response, http.StatusNotFound, errorResponse{Error: "Фотография не найдена"})
				return
			}
			adminAPI.failed(response, "delete product media", err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]bool{"deleted": true})
	}
}

func primaryProductMediaHandler(adminAPI adminHandlers) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		_, actor, ok := adminAPI.authorize(response, request, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		productID, ok := pathID(response, request)
		if !ok {
			return
		}
		mediaID, err := strconv.ParseInt(strings.TrimSpace(request.PathValue("mediaId")), 10, 64)
		if err != nil || mediaID < 1 {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Некорректная фотография"})
			return
		}
		provider, ok := adminAPI.repository.(productMediaRepository)
		if !ok {
			adminAPI.failed(response, "product media unavailable", errors.New("product media unavailable"))
			return
		}
		if err := provider.SetPrimaryProductMedia(request.Context(), actor, productID, mediaID); err != nil {
			adminAPI.failed(response, "set primary product media", err)
			return
		}
		writeJSON(response, http.StatusOK, map[string]bool{"ok": true})
	}
}
