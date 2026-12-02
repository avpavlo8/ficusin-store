package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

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

type productMediaRepository interface {
	ListProductMedia(context.Context, int64) ([]admin.ProductMedia, error)
	AddUploadedProductMedia(context.Context, admin.Actor, int64, string, string, string) (admin.ProductMedia, error)
	DeleteProductMedia(context.Context, admin.Actor, int64, int64) error
	SetPrimaryProductMedia(context.Context, admin.Actor, int64, int64) error
}

func readAdminProductHandler(h adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := h.authorize(w, r, admin.PermissionProductsRead); !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		repo, ok := h.repository.(interface {
			ReadProduct(context.Context, int64) (admin.Product, error)
		})
		if !ok {
			h.failed(w, "read editor product", errors.New("product reader unavailable"))
			return
		}
		product, err := repo.ReadProduct(r.Context(), id)
		if err != nil {
			h.failed(w, "read editor product", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"product": product})
	}
}

func mediaOrderHandler(h adminHandlers, variant bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.authorize(w, r, admin.PermissionProductsEdit)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var input admin.MediaOrder
		if decodeJSONWithLimit(r, &input, 12000) != nil || input.MediaIDs == nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Укажите порядок фотографий"})
			return
		}
		repo, ok := h.repository.(interface {
			SetMediaOrder(context.Context, admin.Actor, int64, bool, admin.MediaOrder) error
		})
		if !ok {
			h.failed(w, "save gallery order", errors.New("gallery order unavailable"))
			return
		}
		if err := repo.SetMediaOrder(r.Context(), actor, id, variant, input); err != nil {
			if errors.Is(err, admin.ErrMediaOrderChanged) {
				writeJSON(w, http.StatusConflict, errorResponse{Error: "Состав галереи изменился. Откройте карточку заново."})
				return
			}
			h.failed(w, "save gallery order", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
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

var productUploadSlots = make(chan struct{}, 2)

const maxProductPhotoBytes = 12 << 20

func uploadProductMediaHandler(adminAPI adminHandlers, storage productPhotoStorage) http.HandlerFunc {
	return productPhotoHandler(adminAPI, storage, false)
}
func productPhotoHandler(adminAPI adminHandlers, storage productPhotoStorage, stage bool) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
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
		case <-request.Context().Done():
			return
		}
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

		card, large, err := photos.ProductCopies(raw)
		if err != nil {
			writeJSON(response, http.StatusBadRequest, errorResponse{Error: "Не удалось прочитать фотографию. Проверьте формат и разрешение до 64 Мп."})
			return
		}
		tokenBytes := make([]byte, 16)
		if _, err := rand.Read(tokenBytes); err != nil {
			adminAPI.failed(response, "create product media token", err)
			return
		}
		token := hex.EncodeToString(tokenBytes)
		prefix := fmt.Sprintf("products/%d/%s", productID, token)
		cardKey := prefix + "-card.jpg"
		largeKey := prefix + "-large.jpg"
		if stage {
			repo, ok := adminAPI.repository.(interface {
				StageEditorUpload(context.Context, admin.Actor, int64, string, string, string) error
			})
			if !ok {
				adminAPI.failed(response, "stage photo", errors.New("staging unavailable"))
				return
			}
			if err := repo.StageEditorUpload(request.Context(), actor, productID, token, storage.PublicURL(cardKey), storage.PublicURL(largeKey)); err != nil {
				adminAPI.failed(response, "stage photo", err)
				return
			}
		}
		if err := storage.Put(request.Context(), cardKey, card, "image/jpeg"); err != nil {
			adminAPI.failed(response, "upload product card image", err)
			return
		}
		if err := storage.Put(request.Context(), largeKey, large, "image/jpeg"); err != nil {
			adminAPI.failed(response, "upload product large image", err)
			return
		}
		if stage {
			writeJSON(response, http.StatusCreated, map[string]string{"token": token})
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
