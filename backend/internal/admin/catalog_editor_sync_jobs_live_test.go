package admin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorSyncJobsLiveDatabase(t *testing.T) {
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
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	var actor Actor
	actor.Role = RoleOwner
	tag := fmt.Sprint(time.Now().UnixNano())
	if err = pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at)
		VALUES($1,'Editor queue test',NOW()) RETURNING id`, "editor-queue-"+tag).Scan(&actor.CustomerID); err != nil {
		t.Fatal(err)
	}
	r := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := r.CreateProduct(ctx, actor, ProductCreate{Name: "Editor queue " + tag, CatalogSection: "plants", PriceMinor: 12345})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		exec(`DELETE FROM catalog_editor_publications WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, product.ID)
		exec(`DELETE FROM catalog_editor_remote_links WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, product.ID)
		exec(`DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actor.CustomerID)
		exec(`DELETE FROM products WHERE id=$1`, product.ID)
		exec(`DELETE FROM customers WHERE id=$1`, actor.CustomerID)
	}()
	variants, err := r.ListProductVariants(ctx, product.ID)
	if err != nil || len(variants) != 1 {
		t.Fatalf("variants: %v, %v", variants, err)
	}
	variant := variants[0].ID
	exec(`UPDATE product_variants SET saby_id=$2 WHERE id=$1`, variant, "saby-"+tag)
	exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id)
		VALUES($1,'wb','mock',$2,$2),($1,'ozon','mock',$3,$3),($1,'flowwow','mock',$4,$4)`, variant, "wb-"+tag, "ozon-"+tag, "flowwow-"+tag)

	const oldPhoto = "https://example.test/old.jpg"
	const keptPhoto = "https://example.test/keep.jpg"
	const addedPhoto = "https://example.test/add.jpg"
	exec(`INSERT INTO product_media(product_id,object_key,is_primary,sort_order) VALUES ($1,$2,1,0),($1,$3,0,1)`, product.ID, oldPhoto, keptPhoto)
	summary := func() *EditorSyncSummary {
		t.Helper()
		all, err := r.EditorSyncSummaries(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range all {
			if item.ProductID == product.ID {
				return &item
			}
		}
		return nil
	}
	queue := func(input EditorSyncJobInput) {
		t.Helper()
		if err := r.QueueEditorSync(ctx, actor, product.ID, input); err != nil {
			t.Fatal(err)
		}
	}
	saveID := func() string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	first := EditorSyncJobInput{SaveID: saveID(), Config: &EditorPlan{
		Variants: []EditorVariantPlan{{VariantID: variant, Marketplace: EditorMarketplace{WB: EditorChannel{
			Article: new(string), ReplaceLink: true,
		}}}},
	}}
	baseSaveID := ""
	abandoned := EditorSiteSaveInput{SaveID: saveID(), BaseSaveID: &baseSaveID, Action: "begin"}
	if err := r.EditorSiteSave(ctx, actor, product.ID, abandoned); err != nil {
		t.Fatal(err)
	}
	queue(EditorSyncJobInput{SaveID: abandoned.SaveID, CaptureGallery: true})
	abandoned.Action = "release"
	if err := r.EditorSiteSave(ctx, actor, product.ID, abandoned); err != nil {
		t.Fatal(err)
	}
	if got := summary(); got != nil {
		t.Fatalf("incomplete site save appeared in the queue: %+v", got)
	}
	fresh, err := r.ReadProduct(ctx, product.ID)
	if err != nil || fresh.EditorSaveID != "" || fresh.EditorSavedAt != nil {
		t.Fatalf("mere gallery capture advanced the editor revision: %+v, %v", fresh, err)
	}
	exec(`DELETE FROM product_media WHERE product_id=$1 AND object_key=$2`, product.ID, oldPhoto)
	exec(`INSERT INTO product_media(product_id,object_key,sort_order) VALUES($1,$2,2)`, product.ID, addedPhoto)
	exec(`UPDATE products SET description='Committed on site' WHERE id=$1`, product.ID)
	// A reload can follow both an uncompleted site save and a completed save
	// whose queue request failed. The original gallery must survive both.
	interrupted := EditorSiteSaveInput{SaveID: saveID(), BaseSaveID: &baseSaveID}
	for _, action := range []string{"begin", "finish", "release"} {
		interrupted.Action = action
		if err := r.EditorSiteSave(ctx, actor, product.ID, interrupted); err != nil {
			t.Fatal(err)
		}
	}
	resumed := EditorSiteSaveInput{SaveID: first.SaveID, BaseSaveID: &interrupted.SaveID, Action: "begin"}
	if err := r.EditorSiteSave(ctx, actor, product.ID, resumed); err != nil {
		t.Fatal(err)
	}
	queue(EditorSyncJobInput{SaveID: resumed.SaveID, CaptureGallery: true})
	resumed.Action = "release"
	if err := r.EditorSiteSave(ctx, actor, product.ID, resumed); err != nil {
		t.Fatal(err)
	}
	queue(first)
	queue(first)
	fresh, err = r.ReadProduct(ctx, product.ID)
	if err != nil || fresh.EditorSaveID != first.SaveID || fresh.EditorSavedAt == nil || fresh.Description != "Committed on site" {
		t.Fatalf("accepted save is missing from the current product: %+v, %v", fresh, err)
	}
	if err := r.QueueEditorSync(ctx, actor, product.ID, EditorSyncJobInput{SaveID: first.SaveID}); !errors.Is(err, ErrEditorSaveIDReused) {
		t.Fatalf("idempotency key accepted a different input: %v", err)
	}
	if got := summary(); got == nil || !got.Updating || got.SaveID != first.SaveID || len(got.UpdatingChannels) != 0 {
		t.Fatalf("queued save: %+v", got)
	}
	if err = r.editorSyncJobStep(ctx); err != nil {
		t.Fatal(err)
	}
	got := summary()
	if got == nil || !got.Updating || len(got.Errors) != 1 || got.Errors[0].Channel != "wb" ||
		!reflect.DeepEqual(got.UpdatingChannels, []string{"flowwow", "ozon", "saby"}) {
		t.Fatalf("a WB setup failure should leave the other channels running: %+v", got)
	}
	for ch, want := range map[string]string{"saby": "saby-" + tag, "ozon": "ozon-" + tag, "flowwow": "flowwow-" + tag} {
		var request ce.Request
		if err = pool.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2`, variant, ch).Scan(&request); err != nil {
			t.Fatalf("%s: %v", ch, err)
		}
		if request.Action != "update" || request.ExistingID != want || request.Description != "Committed on site" ||
			!reflect.DeepEqual(request.Images, []string{keptPhoto, addedPhoto}) {
			t.Fatalf("%s has the wrong update: %+v", ch, request)
		}
		if ch == "flowwow" {
			if request.GalleryBefore != nil {
				t.Fatalf("Flowwow replaces the gallery and should not receive a photo baseline: %+v", request.GalleryBefore)
			}
		} else if request.GalleryBefore == nil || !reflect.DeepEqual(request.GalleryBefore.Before, []string{oldPhoto, keptPhoto}) {
			t.Fatalf("%s should still reconcile against the original photos: %+v", ch, request.GalleryBefore)
		}
	}

	exec(`UPDATE catalog_editor_publications SET status='synced' WHERE variant_id=$1`, variant)
	second := EditorSyncJobInput{SaveID: saveID(), Config: &EditorPlan{Variants: []EditorVariantPlan{{VariantID: variant}}}}
	queue(second)
	if err = r.editorSyncJobStep(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE catalog_editor_publications SET status='failed',message='Фотографии не обновлены. Площадка отклонила файл'
		WHERE variant_id=$1 AND channel='wb'`, variant)
	got = summary()
	if got == nil || got.Updating || got.SaveID != second.SaveID || len(got.Errors) != 1 || len(got.UpdatingChannels) != 0 ||
		got.Errors[0].Channel != "wb" || got.Errors[0].Message != "Фотографии не обновлены. Площадка отклонила файл" {
		t.Fatalf("latest failure details: %+v", got)
	}
	exec(`UPDATE catalog_editor_publications SET status='synced' WHERE variant_id=$1`, variant)
	if got = summary(); got != nil {
		t.Fatalf("completed updates must disappear: %+v", got)
	}

	exec(`UPDATE catalog_editor_publications SET status='processing',progress='{"stage":"media","ids":{"productId":"keep-receipt"}}'
		WHERE variant_id=$1 AND channel='wb'`, variant)
	exec(`UPDATE products SET description='Saved while work was running' WHERE id=$1`, product.ID)
	third := EditorSyncJobInput{SaveID: saveID(), Config: second.Config}
	queue(third)
	if err = r.editorSyncJobStep(ctx); err != nil {
		t.Fatal(err)
	}
	var active, pending ce.Request
	var receipt ce.Progress
	if err = pool.QueryRow(ctx, `SELECT payload,pending_payload,progress
		FROM catalog_editor_publications WHERE variant_id=$1 AND channel='wb'`, variant).Scan(&active, &pending, &receipt); err != nil {
		t.Fatal(err)
	}
	if active.Description != "Committed on site" || pending.Description != "Saved while work was running" ||
		receipt.Stage != "media" || receipt.IDs.ProductID != "keep-receipt" {
		t.Fatalf("new save overwrote in-flight receipt: %+v / %+v / %+v", active, pending, receipt)
	}
	if got = summary(); got == nil || !got.Updating || got.SaveID != third.SaveID || len(got.Errors) != 0 ||
		!reflect.DeepEqual(got.UpdatingChannels, []string{"flowwow", "ozon", "saby", "wb"}) {
		t.Fatalf("pending newer revision: %+v", got)
	}

	// Seasonal packaging work is background metadata, not a change to the editor draft.
	exec(`INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role,queued_at,packaging_only,prepared)
		VALUES($1,gen_random_uuid(),0,'owner',clock_timestamp(),true,true)`, product.ID)
	fresh, err = r.ReadProduct(ctx, product.ID)
	if err != nil || fresh.EditorSaveID != third.SaveID {
		t.Fatalf("seasonal queue invalidated the editor revision: %s, %v", fresh.EditorSaveID, err)
	}

	local := saveID()
	command := EditorSiteSaveInput{SaveID: local, BaseSaveID: &fresh.EditorSaveID, Action: "begin"}
	if err := r.EditorSiteSave(ctx, actor, product.ID, command); err != nil {
		t.Fatal(err)
	}
	if err := r.QueueEditorSync(ctx, actor, product.ID, EditorSyncJobInput{SaveID: local, CaptureGallery: true}); err != nil {
		t.Fatal(err)
	}
	other := EditorSiteSaveInput{SaveID: saveID(), BaseSaveID: &fresh.EditorSaveID, Action: "begin"}
	if err := r.EditorSiteSave(ctx, actor, product.ID, other); !errors.Is(err, ErrEditorSiteSaveBusy) {
		t.Fatalf("two editors acquired the same revision: %v", err)
	}
	command.Action = "finish"
	if err := r.EditorSiteSave(ctx, actor, product.ID, command); err != nil {
		t.Fatal(err)
	}
	command.Action = "release"
	if err := r.EditorSiteSave(ctx, actor, product.ID, command); err != nil {
		t.Fatal(err)
	}
	if err := r.EditorSiteSave(ctx, actor, product.ID, other); !errors.Is(err, ErrEditorSiteSaveChanged) {
		t.Fatalf("obsolete draft was accepted before marketplace registration: %v", err)
	}
	fresh, err = r.ReadProduct(ctx, product.ID)
	if err != nil || fresh.EditorSaveID != local || fresh.EditorSavedAt == nil {
		t.Fatalf("site revision depended on the marketplace queue: %+v, %v", fresh, err)
	}

	next := EditorSiteSaveInput{SaveID: saveID(), BaseSaveID: &local, Action: "begin"}
	if err := r.EditorSiteSave(ctx, actor, product.ID, next); err != nil {
		t.Fatal(err)
	}
	job := EditorSyncJobInput{SaveID: next.SaveID, FinishSiteSave: true, GalleryChanged: true}
	for range 2 {
		if err := r.QueueEditorSync(ctx, actor, product.ID, job); err != nil {
			t.Fatal(err)
		}
	}
	var queued bool
	if err := pool.QueryRow(ctx, `SELECT site_saved_at IS NOT NULL AND queued_at IS NOT NULL AND site_save_started_at IS NULL FROM catalog_editor_sync_jobs WHERE save_id=$1`, next.SaveID).Scan(&queued); err != nil || !queued {
		t.Fatalf("atomic site finish and queue: %v %v", queued, err)
	}
	job.GalleryChanged = false
	if err := r.QueueEditorSync(ctx, actor, product.ID, job); !errors.Is(err, ErrEditorSaveIDReused) {
		t.Fatalf("changed replay: %v", err)
	}

	exec(`INSERT INTO product_media(product_id,variant_id,object_key,is_primary,sort_order)
		VALUES($1,$2,'https://example.test/one.jpg',1,0),($1,$2,'https://example.test/two.jpg',0,1)`, product.ID, variant)
	variantMedia, err := r.ListVariantMedia(ctx, variant)
	if err != nil || len(variantMedia) != 2 {
		t.Fatalf("variant media: %+v, %v", variantMedia, err)
	}
	firstPhoto, secondPhoto := variantMedia[0].ID, variantMedia[1].ID
	if err := r.SetMediaOrder(ctx, actor, variant, true, MediaOrder{MediaIDs: []int64{secondPhoto}, PrimaryID: &secondPhoto}); !errors.Is(err, ErrMediaOrderChanged) {
		t.Fatalf("changed media set should give a conflict: %v", err)
	}
	if err := r.SetMediaOrder(ctx, actor, variant, true, MediaOrder{MediaIDs: []int64{secondPhoto, firstPhoto}, PrimaryID: &secondPhoto}); err != nil {
		t.Fatal(err)
	}
	variantMedia, err = r.ListVariantMedia(ctx, variant)
	if err != nil || len(variantMedia) != 2 || variantMedia[0].ID != secondPhoto || !variantMedia[0].Primary ||
		variantMedia[1].ID != firstPhoto || variantMedia[1].Primary || variantMedia[1].SortOrder != 1 {
		t.Fatalf("gallery order and cover were not saved: %+v, %v", variantMedia, err)
	}

	t.Run("atomic editor", func(t *testing.T) {
		baseline := next.SaveID
		desc := "Atomic update"
		input := EditorCommit{SaveID: saveID(), Base: &baseline, Product: ProductUpdate{Description: &desc},
			Galleries: []EditorGallery{{VariantID: variant, Before: []int64{secondPhoto, firstPhoto}, Photos: []EditorPhotoRef{{Upload: "missing"}}}}}
		if _, err = r.CommitEditor(ctx, actor, product.ID, input); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("missing photo: %v", err)
		}
		fresh, err = r.ReadProduct(ctx, product.ID)
		if err != nil || fresh.Description == desc || fresh.EditorSaveID != baseline {
			t.Fatalf("partial save: %+v %v", fresh, err)
		}
		var count int
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM catalog_editor_sync_jobs WHERE save_id=$1", input.SaveID).Scan(&count); err != nil || count != 0 {
			t.Fatal("failed save queued", count, err)
		}
		token := "test-" + tag
		if err = r.StageEditorUpload(ctx, actor, product.ID, token, "card.jpg", "large.jpg"); err != nil {
			t.Fatal(err)
		}
		input.Galleries[0].Photos = []EditorPhotoRef{{Upload: token}, {MediaID: firstPhoto}}
		input.Collections = map[int64]bool{-1: true}
		if _, err = r.CommitEditor(ctx, actor, product.ID, input); err == nil {
			t.Fatal("invalid collection committed")
		}
		unchanged, err := r.ListVariantMedia(ctx, variant)
		if err != nil || !reflect.DeepEqual(unchanged, variantMedia) {
			t.Fatalf("gallery not rolled back %v %v", unchanged, err)
		}
		input.Collections = nil
		receipt, err := r.CommitEditor(ctx, actor, product.ID, input)
		if err != nil || receipt.Product.Description != desc || receipt.Product.EditorSaveID != input.SaveID {
			t.Fatalf("receipt %+v %v", receipt, err)
		}
		replay, err := r.CommitEditor(ctx, actor, product.ID, input)
		if err != nil || replay.SaveID != receipt.SaveID {
			t.Fatal("replay", err)
		}
		media, err := r.ListVariantMedia(ctx, variant)
		if err != nil || len(media) != 2 || media[0].URL != "large.jpg" || !media[0].Primary || media[1].ID != firstPhoto {
			t.Fatalf("gallery %+v %v", media, err)
		}
		input.SaveID = saveID()
		if _, err = r.CommitEditor(ctx, actor, product.ID, input); !errors.Is(err, ErrEditorSiteSaveChanged) {
			t.Fatal("old draft accepted", err)
		}
		// A settings edit and measured height may still be waiting when the next
		// user saves text. The worker must receive both in the latest revision.
		exec(`UPDATE catalog_editor_sync_jobs SET config=$2,measurement_changes=$3 WHERE save_id=$1`, receipt.SaveID, second.Config, map[int64][]string{variant: {"height_cm"}})
		input.Base = &receipt.SaveID
		input.Galleries = nil
		otherInput := input
		otherInput.SaveID = saveID()
		results := make(chan error, 2)
		secondActor := Actor{Role: RoleManager}
		if err = pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'Second editor',NOW()) RETURNING id`, "atomic-second-"+tag).Scan(&secondActor.CustomerID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			exec("DELETE FROM admin_audit_log WHERE actor_customer_id=$1", secondActor.CustomerID)
			exec("DELETE FROM customers WHERE id=$1", secondActor.CustomerID)
		}()
		go func() { _, err := r.CommitEditor(ctx, actor, product.ID, input); results <- err }()
		go func() { _, err := r.CommitEditor(ctx, secondActor, product.ID, otherInput); results <- err }()
		first, second := <-results, <-results
		if !((first == nil && errors.Is(second, ErrEditorSiteSaveChanged)) || (second == nil && errors.Is(first, ErrEditorSiteSaveChanged))) {
			t.Fatalf("concurrent saves: %v, %v", first, second)
		}
		var plan EditorPlan
		var measurements map[int64][]string
		if err = pool.QueryRow(ctx, `SELECT config,measurement_changes FROM catalog_editor_sync_jobs WHERE product_id=$1 AND queued_at IS NOT NULL AND NOT packaging_only ORDER BY queued_at DESC,id DESC LIMIT 1`, product.ID).Scan(&plan, &measurements); err != nil || len(plan.Variants) == 0 || len(measurements[variant]) == 0 {
			t.Fatalf("pending settings or measurements lost: %+v %+v %v", plan, measurements, err)
		}
		unused := token + "-unused"
		if err = r.StageEditorUpload(ctx, actor, product.ID, unused, "unused-card", "unused-large"); err != nil {
			t.Fatal(err)
		}
		exec("UPDATE catalog_editor_uploads SET created_at=NOW()-INTERVAL '31 days' WHERE product_id=$1", product.ID)
		var cleaner deletedEditorPhotos
		for range 2 {
			if err = r.cleanEditorUpload(ctx, &cleaner); err != nil {
				t.Fatal(err)
			}
		}
		prefix := fmt.Sprintf("products/%d/%s", product.ID, unused)
		if !reflect.DeepEqual([]string(cleaner), []string{prefix + "-card.jpg", prefix + "-large.jpg"}) {
			t.Fatalf("cleaned keys %+v", cleaner)
		}
		exec("DELETE FROM media_mirror WHERE source_url=$1", "upload://"+token)
	})
}

type deletedEditorPhotos []string

func (p *deletedEditorPhotos) Delete(_ context.Context, key string) error {
	*p = append(*p, key)
	return nil
}
