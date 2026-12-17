package httpapi

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

type stagedPhotoRepo struct {
	*catalogToolRepositoryStub
	completed int
}

func (r *stagedPhotoRepo) BeginEditorUpload(context.Context, admin.Actor, int64, string, string, string) (bool, error) {
	return false, nil
}
func (r *stagedPhotoRepo) CompleteEditorUpload(context.Context, admin.Actor, int64, string) error {
	r.completed++
	return nil
}

type deadlineStore struct {
	editorTestStorage
	deadlines []time.Time
	failAt    int
}

func (s *deadlineStore) Put(ctx context.Context, _ string, _ []byte, _ string) error {
	d, _ := ctx.Deadline()
	s.deadlines = append(s.deadlines, d)
	if len(s.deadlines) == s.failAt {
		return context.DeadlineExceeded
	}
	return nil
}
func TestEditorPhotoDeadline(t *testing.T) {
	for _, failAt := range []int{1, 2, 0} {
		repo := &stagedPhotoRepo{catalogToolRepositoryStub: newCatalogToolRepositoryStub()}
		store := &deadlineStore{failAt: failAt}
		deps := adminDependencies(repo, admin.RoleOwner, "test@example.invalid")
		deps.ProductPhotos = store
		router := NewRouter(discardLogger(), deps)
		var data bytes.Buffer
		form := multipart.NewWriter(&data)
		file, err := form.CreateFormFile("file", "image.png")
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(file, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		req := adminRequest(http.MethodPost, "/api/v1/admin/products/7/editor-uploads", "")
		req.Body = io.NopCloser(&data)
		req.Header.Set("Content-Type", form.FormDataContentType())
		rec := httptest.NewRecorder()
		started := time.Now()
		router.ServeHTTP(rec, req)
		want, writes, completed := 201, 2, 1
		if failAt > 0 {
			want, writes, completed = 503, failAt, 0
		}
		if rec.Code != want || len(store.deadlines) != writes || repo.completed != completed {
			t.Fatalf("failAt %d status %d writes %d commits %d", failAt, rec.Code, len(store.deadlines), repo.completed)
		}
		for _, d := range store.deadlines {
			if d.Before(started) || d.After(started.Add(25*time.Second)) || !d.Equal(store.deadlines[0]) {
				t.Fatalf("missing shared upload deadline: %v", d)
			}
		}
	}
}
