package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/jackc/pgx/v5/pgxpool"
)

type editorTestStorage map[string][]byte

func (editorTestStorage) Configured() bool            { return true }
func (editorTestStorage) PublicURL(key string) string { return "https://images.example.test/" + key }
func (s editorTestStorage) Put(_ context.Context, key string, body []byte, _ string) error {
	s[key] = body
	return nil
}

func TestEditorCommitPhotoLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	actor := admin.Actor{Role: admin.RoleOwner}
	if err = pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Editor test',NOW()) RETURNING id`, fmt.Sprintf("http-editor-%d", time.Now().UnixNano())).Scan(&actor.CustomerID); err != nil {
		t.Fatal(err)
	}
	repo := admin.NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, admin.ProductCreate{Name: "Photo HTTP test", CatalogSection: "plants", PriceMinor: 20000})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, job := range []struct {
			query string
			id    int64
		}{
			{"DELETE FROM media_mirror WHERE source_url IN (SELECT object_key FROM product_media WHERE product_id=$1)", product.ID},
			{"DELETE FROM catalog_editor_uploads WHERE product_id=$1", product.ID},
			{"DELETE FROM products WHERE id=$1", product.ID}, {"DELETE FROM admin_audit_log WHERE actor_customer_id=$1", actor.CustomerID}, {"DELETE FROM customers WHERE id=$1", actor.CustomerID},
		} {
			if _, e := pool.Exec(ctx, job.query, job.id); e != nil {
				t.Error(e)
			}
		}
	}()
	storage := editorTestStorage{}
	deps := adminDependencies(repo, actor.Role, "test@example.invalid")
	deps.Auth = adminAuthStub{user: &auth.User{ID: actor.CustomerID, AdminRole: actor.Role, FullName: "Editor"}}
	deps.ProductPhotos = storage
	router := NewRouter(discardLogger(), deps)
	path := fmt.Sprintf("/api/v1/admin/products/%d", product.ID)
	var data bytes.Buffer
	form := multipart.NewWriter(&data)
	file, err := form.CreateFormFile("file", "new.png")
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(file, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	req := adminRequest(http.MethodPost, path+"/editor-uploads", "")
	req.Body = io.NopCloser(&data)
	req.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body.String())
	}
	var upload struct{ Token string }
	if err = json.Unmarshal(response.Body.Bytes(), &upload); err != nil || upload.Token == "" || len(storage) != 2 {
		t.Fatal(upload, err)
	}
	before, err := repo.ListProductMedia(ctx, product.ID)
	if err != nil || len(before) != 0 {
		t.Fatal("prepared upload visible", before, err)
	}
	var saveID string
	if err = pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&saveID); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"saveId":%q,"baseSaveId":"","product":{"description":"Published"},"galleries":[{"variantId":0,"before":[],"photos":[{"upload":%q}]}]}`, saveID, upload.Token)
	for range 2 {
		response = httptest.NewRecorder()
		router.ServeHTTP(response, adminRequest(http.MethodPost, path+"/editor-commit", payload))
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		var result admin.EditorCommitResult
		if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Product.Description != "Published" || result.Product.EditorSaveID != saveID {
			t.Fatal(result, err)
		}
	}
	after, err := repo.ListProductMedia(ctx, product.ID)
	if err != nil || len(after) != 1 || !after[0].Primary {
		t.Fatal(after, err)
	}
}
