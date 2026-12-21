package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"github.com/avpavlo8/ficusin-store/backend/internal/auth"
	"github.com/jackc/pgx/v5/pgxpool"
)

type editorTestStorage struct {
	writes int
	files  map[string][]byte
}

func (editorTestStorage) Configured() bool            { return true }
func (editorTestStorage) PublicURL(key string) string { return "https://images.example.test/" + key }
func (s *editorTestStorage) Put(_ context.Context, key string, body []byte, _ string) error {
	s.files[key] = body
	s.writes++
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
	storage := &editorTestStorage{files: map[string][]byte{}}
	deps := adminDependencies(repo, actor.Role, "test@example.invalid")
	deps.Auth = adminAuthStub{user: &auth.User{ID: actor.CustomerID, AdminRole: actor.Role, FullName: "Editor"}}
	deps.ProductPhotos = storage
	var logs bytes.Buffer
	router := NewRouter(slog.New(slog.NewJSONHandler(&logs, nil)), deps)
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
	req.Body = io.NopCloser(bytes.NewReader(data.Bytes()))
	req.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != 201 {
		t.Fatal(response.Code, response.Body.String())
	}
	var upload struct{ Token, URL string }
	if err = json.Unmarshal(response.Body.Bytes(), &upload); err != nil || upload.Token == "" || !strings.HasSuffix(upload.URL, upload.Token+"-large.jpg") || len(storage.files) != 2 || storage.writes != 2 {
		t.Fatal(upload, err)
	}
	req = adminRequest(http.MethodPost, path+"/editor-uploads", "")
	req.Body = io.NopCloser(bytes.NewReader(data.Bytes()))
	req.Header.Set("Content-Type", form.FormDataContentType())
	response = httptest.NewRecorder()
	router.ServeHTTP(response, req)
	var repeated struct{ Token, URL string }
	json.Unmarshal(response.Body.Bytes(), &repeated)
	if response.Code != 201 || repeated != upload || len(storage.files) != 2 || storage.writes != 2 {
		t.Fatal(response.Code, repeated)
	}
	before, err := repo.ListProductMedia(ctx, product.ID)
	if err != nil || len(before) != 0 {
		t.Fatal("prepared upload visible", before, err)
	}
	var saveID string
	if err = pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&saveID); err != nil {
		t.Fatal(err)
	}
	// The third image becomes the cover while its display position stays third.
	var first, second int64
	if err = pool.QueryRow(ctx, `INSERT INTO product_media(product_id,object_key,sort_order,is_primary) VALUES($1,'first',0,1) RETURNING id`, product.ID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `INSERT INTO product_media(product_id,object_key,sort_order) VALUES($1,'second',1) RETURNING id`, product.ID).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE products SET status='published' WHERE id=$1`, product.ID); err != nil {
		t.Fatal(err)
	}
	products, err := repo.ListEditorProducts(ctx, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	var nextID string
	if err = pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&nextID); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"saveId":%q,"baseRevision":%d,"product":{"description":"Published"},"galleries":[{"variantId":0,"before":[%d,%d],"photos":[{"mediaId":%d},{"mediaId":%d},{"upload":%q,"primary":true}]}]}`, saveID, products[0].EditorRevision, first, second, first, second, upload.Token)
	serve := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, adminRequest(method, path, body))
		return w
	}
	// Fail after the product patch was executed; verify the row and its revision were rolled back.
	for _, tc := range []struct{ body, reason, message string }{
		{strings.Replace(payload, upload.Token, "missing-upload", 1), "upload_unavailable variant_id=0 photo=3", "фото №3: загрузка недоступна"},
		{strings.Replace(payload, fmt.Sprintf(`{"mediaId":%d}`, first), fmt.Sprintf(`{"mediaId":%d,"primary":true}`, first), 1), "cover_duplicate variant_id=0 photo=3", "фото №3: уже выбрана другая обложка"},
	} {
		logs.Reset()
		w := serve("POST", path+"/editor-commit", tc.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), tc.message) {
			t.Fatal(w.Code, w.Body.String())
		}
		rid := w.Header().Get("X-Request-ID")
		want := fmt.Sprintf("editor commit rejected request_id=%s product_id=%d reason=%s", rid, product.ID, tc.reason)
		if rid == "" || !strings.Contains(logs.String(), `"msg":"`+want+`"`) || strings.Contains(logs.String(), upload.Token) || strings.Contains(logs.String(), "missing-upload") {
			t.Errorf("missing or unsafe rejection log for %s", tc.reason)
		}
	}
	beforeFailure, err := repo.ListEditorProducts(ctx, product.ID)
	if err != nil || beforeFailure[0].Description == "Published" || beforeFailure[0].EditorRevision != products[0].EditorRevision {
		t.Fatal(beforeFailure, err)
	}
	// A stale draft can repeat saved photos and staged uploads. Only the
	// seventh entry selects the cover. Keep the first occurrence in place.
	payload = strings.Replace(payload, fmt.Sprintf(`{"upload":%q,"primary":true}`, upload.Token),
		fmt.Sprintf(`{"upload":%q},{"mediaId":%d},{"mediaId":%d},{"mediaId":%d},{"upload":%q,"primary":true}`, upload.Token, second, first, second, upload.Token), 1)
	var success []byte
	for range 2 {
		w := serve("POST", path+"/editor-commit", payload)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var result admin.EditorCommitResult
		if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Product.Description != "Published" || result.SaveID != saveID {
			t.Fatal(result, err)
		}
		if success != nil && !bytes.Equal(success, w.Body.Bytes()) {
			t.Fatal("different receipt on replay")
		}
		success = append([]byte(nil), w.Body.Bytes()...)
	}
	if w := serve("GET", path+"/editor-commits/"+saveID, ""); w.Code != 200 || !bytes.Equal(success, w.Body.Bytes()) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := serve("POST", path+"/editor-commit", strings.Replace(payload, "Published", "Different", 1)); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := serve("POST", path+"/editor-commit", strings.Replace(payload, saveID, nextID, 1)); w.Code != 409 {
		t.Fatal(w.Code)
	}
	after, err := repo.ListProductMedia(ctx, product.ID)
	if err != nil || len(after) != 3 || after[0].ID != first || after[1].ID != second || !after[2].Primary || after[0].Primary {
		t.Fatal(after, err)
	}
	detail, err := catalog.NewPostgresRepository(pool).DetailBySlug(ctx, product.ProductCode)
	if err != nil || len(detail.Images) != 3 || detail.Images[0] != after[2].URL || detail.Images[1] != "first" || detail.Images[2] != "second" {
		t.Fatal(detail.Images, err)
	}
	var revision int64
	if err = pool.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", product.ID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	// An obsolete ID can be recovered only from a matching durable URL in this card.
	recover := fmt.Sprintf(`{"saveId":%q,"baseRevision":%d,"product":{},"galleries":[{"variantId":0,"before":[214748364700,%d,%d],"photos":[{"mediaId":214748364700,"source":"first"},{"mediaId":%d},{"upload":%q,"primary":true},{"mediaId":%d,"primary":true}]}]}`, nextID, revision, second, after[2].ID, second, upload.Token, after[2].ID)
	if w := serve("POST", path+"/editor-commit", strings.Replace(recover, `"source":"first"`, `"source":"other product"`, 1)); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := serve("POST", path+"/editor-commit", recover); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	final, err := repo.ListProductMedia(ctx, product.ID)
	if err != nil || len(final) != 3 || final[0].ID != first || final[2].ID != after[2].ID || !final[2].Primary {
		t.Fatal(final, err)
	}

	// Copying one common image twice must create just one variant row.
	var variant int64
	if err = pool.QueryRow(ctx, `SELECT id FROM product_variants WHERE product_id=$1 AND archived_at IS NULL ORDER BY id LIMIT 1`, product.ID).Scan(&variant); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&revision, &nextID); err != nil {
		t.Fatal(err)
	}
	copyPhotos := fmt.Sprintf(`{"saveId":%q,"baseRevision":%d,"product":{},"galleries":[{"variantId":%d,"before":[],"photos":[{"mediaId":%d},{"mediaId":%d},{"mediaId":%d,"primary":true}]}]}`, nextID, revision, variant, first, second, second)
	if w := serve("POST", path+"/editor-commit", copyPhotos); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var correct bool
	if err = pool.QueryRow(ctx, `SELECT count(*)=2 AND count(*) FILTER(WHERE object_key='second' AND is_primary=1 AND sort_order=1)=1
        AND count(*) FILTER(WHERE object_key='first' AND is_primary=0 AND sort_order=0)=1
        FROM product_media WHERE product_id=$1 AND variant_id=$2`, product.ID, variant).Scan(&correct); err != nil || !correct {
		t.Fatal("incorrect variant gallery", err)
	}

	// A tab opened before archiving may still submit the old row and gallery.
	var archive int64
	if err = pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,archived_at)
        VALUES($1,DEFAULT,'Архив',17200,NOW()) RETURNING id`, product.ID).Scan(&archive); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT editor_revision,gen_random_uuid()::text FROM products WHERE id=$1`, product.ID).Scan(&revision, &nextID); err != nil {
		t.Fatal(err)
	}
	preview := fmt.Sprintf(`{"variants":[{"variantId":%d,"sitePriceMinor":-1,"attributes":{"retired":0}}]}`, archive)
	if w := serve("POST", path+"/editor-price-preview", preview); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	withArchive := fmt.Sprintf(`{"saveId":%q,"baseRevision":%d,"product":{"description":"Рабочая правка","variants":[{"id":%d,"priceMinor":-1,"archived":false}]},"remove":[%d],"galleries":[{"variantId":%d,"before":[1],"photos":[]}]}`, nextID, revision, archive, archive, archive)
	if w := serve("POST", path+"/editor-commit", withArchive); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var untouched bool
	if err = pool.QueryRow(ctx, `SELECT v.base_price_minor=17200 AND v.archived_at IS NOT NULL AND p.description='Рабочая правка' FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.id=$1`, archive).Scan(&untouched); err != nil || !untouched {
		t.Fatal("archived variant changed or current changes missing", err)
	}

	if _, err = pool.Exec(ctx, `UPDATE product_variants SET generated_barcode=catalog_editor_barcode() WHERE id=$1`, archive); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint)))) ON CONFLICT(product_id) DO UPDATE SET config=EXCLUDED.config`, product.ID, archive); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,fingerprint,payload,status,message,execution_mode)
		VALUES($1,'saby','test-archive','{}','failed','old archive error','mock')`, archive); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_publications WHERE variant_id=$1", archive)
	view, err := repo.ReadEditorPlan(ctx, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, hasLinks := view.Links[archive]
	_, hasArticles := view.Articles[archive]
	_, hasSaby := view.SabyLinks[archive]
	if hasLinks || hasArticles || hasSaby || view.Barcodes[archive] != "" || len(view.Config.Variants) != 0 {
		t.Fatalf("archived variant in editor plan: %+v", view)
	}
	for _, publication := range view.Publications {
		if publication.VariantID == archive {
			t.Fatal("archived publication visible")
		}
	}
	w := serve("GET", fmt.Sprintf("%s/marketplace-cards?variantId=%d&channel=ozon&article=OLD", path, archive), "")
	if w.Code != 404 {
		t.Fatalf("archive article lookup: %d %s", w.Code, w.Body.String())
	}
	var retained bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$1) AND
		EXISTS(SELECT 1 FROM catalog_editor_plans WHERE product_id=$2 AND config->'variants'->0->>'variantId'=$1::bigint::text)`, archive, product.ID).Scan(&retained); err != nil || !retained {
		t.Fatal("archive history unexpectedly modified", err)
	}

}
