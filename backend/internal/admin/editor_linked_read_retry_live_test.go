package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestLinkedCardReadRetryLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var db string
	must(pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db))
	if db != "ficusin_local_publisher_test" {
		t.Skip("requires isolated publisher fixture database")
	}
	must(migrate.Apply(ctx, pool, "../../../timeweb/migrations"))
	tag := fmt.Sprint(time.Now().UnixNano())
	var actorID, productID, variantID int64
	must(pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Read retry fixture',NOW()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&actorID))
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, variantID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actorID)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	}()
	actor := Actor{CustomerID: actorID, Role: RoleOwner}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Read retry " + tag, Description: "Описание", PriceMinor: 10000, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13, "height_cm": 28}})
	must(err)
	productID = product.ID
	variants, err := repo.ListProductVariants(ctx, productID)
	must(err)
	if len(variants) != 1 {
		t.Fatal("fixture variant missing")
	}
	variantID = variants[0].ID
	offer := fmt.Sprintf("silver-%d", variantID)
	remote := fmt.Sprint(variantID)
	for _, channel := range []string{"flowwow", "wb"} {
		request := ce.Request{Action: "update", ProductID: productID, VariantID: variantID, ExistingID: offer, SKU: offer, Channel: ce.Channel{Article: &offer}}
		ids := ce.RemoteIDs{ProductID: remote, OfferID: offer}
		progress := ce.Progress{Stage: "verify", IDs: ids, Ambiguous: true}
		status, message := "failed", flowwowLockedProducts
		if channel == "wb" {
			status, message = "needs_attention", "В карточке пока не найдено отправленное фото №1. Проверьте галерею в кабинете Wildberries."
			request.ExistingID = remote
			h := request
			h.Action = "updating"
			progress.UpdateRequest = &h
			n := 1
			progress.PhotoCount = &n
			progress.PhotoWrite = []string{"https://example.test/a.jpg"}
			progress.Stage = "price"
			progress.Checks = 91
		}
		raw, err := json.Marshal(request)
		must(err)
		_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,$2,'mock',$3,$4)`, variantID, channel, remote, offer)
		must(err)
		_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,message,payload,progress,fingerprint,pending_payload,pending_fingerprint) VALUES($1,$2,'mock',$3,$4,$5,$6,$7,'{"name":"pending"}','pending')`, variantID, channel, status, message, raw, progress, editorPublicationFingerprint(channel, raw))
		must(err)
		plan, err := repo.ReadEditorPlan(ctx, productID)
		must(err)
		eligible := false
		for _, entry := range plan.Publications {
			if entry.Channel == channel {
				eligible = entry.CanRetryRead
				if entry.Stage != progress.Stage || channel == "wb" && (len(entry.SentPhotos) != 1 || entry.SentPhotos[0] != progress.PhotoWrite[0]) {
					t.Fatalf("wrong stored %s stage or photo order: %s %v", channel, entry.Stage, entry.SentPhotos)
				}
			}
		}
		if !eligible {
			t.Fatalf("%s receipt not offered for retry", channel)
		}
		_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET remote_id=remote_id || '0' WHERE variant_id=$1 AND channel=$2`, variantID, channel)
		must(err)
		if err = repo.RetryEditorPublication(ctx, actor, productID, variantID, channel); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("changed link %s: %v", channel, err)
		}
		_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET remote_id=$3 WHERE variant_id=$1 AND channel=$2`, variantID, channel, remote)
		must(err)
		if channel == "flowwow" {
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET progress=jsonb_set(progress,'{lockedReads}','3'),next_attempt_at=NOW()+interval '10 minutes' WHERE variant_id=$1 AND channel=$2`, variantID, channel)
			must(err)
		}
		must(repo.RetryEditorPublication(ctx, actor, productID, variantID, channel))
		expectedStage := progress.Stage
		if channel == "wb" {
			expectedStage = ce.WBLinkedGalleryReadback
		}
		var preserved bool
		must(pool.QueryRow(ctx, `SELECT status='queued' AND progress->>'stage'=$3 AND progress#>>'{ids,productId}'=$4 AND payload=$5::jsonb AND pending_fingerprint='pending' AND (channel<>'flowwow' OR next_attempt_at>NOW()+interval '9 minutes') FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2`, variantID, channel, expectedStage, remote, raw).Scan(&preserved))
		if !preserved {
			t.Fatalf("%s retry replaced frozen receipt or pending edit", channel)
		}
		if err = repo.RetryEditorPublication(ctx, actor, productID, variantID, channel); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("queued %s accepted again: %v", channel, err)
		}
		if channel == "flowwow" {
			request.Images = []string{"https://example.test/a.jpg", "https://example.test/b.jpg"}
			for i, link := range request.Images {
				_, err = pool.Exec(ctx, `INSERT INTO product_media (product_id,variant_id,sort_order,object_key) VALUES($1,$2,$3,$4)`, productID, variantID, i, link)
				must(err)
			}
			raw, err = json.Marshal(request)
			must(err)
			n := len(request.Images)
			progress.PhotoWrite = request.Images
			progress.PhotoCount = &n
			progress.Stage = "verify"
			progress.Ambiguous = false
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='failed',message=$2,progress=$3,payload=$4,pending_payload='{}'::jsonb WHERE variant_id=$1 AND channel='flowwow'`, variantID, flowwowLockedProducts, progress, raw)
			must(err)
			if err = repo.RestoreFlowwowPhotoOrder(ctx, actor, productID, variantID); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("restored despite pending revision: %v", err)
			}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=NULL,pending_fingerprint=NULL WHERE variant_id=$1 AND channel='flowwow'`, variantID)
			must(err)
			plan, err := repo.ReadEditorPlan(ctx, productID)
			must(err)
			var offered bool
			for _, pub := range plan.Publications {
				if pub.Channel == "flowwow" {
					offered = pub.CanRestorePhotoOrder
				}
			}
			if !offered {
				t.Fatal("confirmed repair missing in editor")
			}
			must(repo.RestoreFlowwowPhotoOrder(ctx, actor, productID, variantID))
			if err = repo.RestoreFlowwowPhotoOrder(ctx, actor, productID, variantID); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("duplicate restore accepted: %v", err)
			}
			var stage string
			must(pool.QueryRow(ctx, `SELECT progress->>'stage' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, variantID).Scan(&stage))
			if stage != ce.FlowwowRestorePhotoOrder {
				t.Fatal(stage)
			}
			progress.Stage = "verify"
			progress.PhotoOrderRepairUsed = true
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,message='В карточке Flowwow пока отличается фото №1. Проверьте карточку в кабинете Flowwow.' WHERE variant_id=$1 AND channel='flowwow'`, variantID, progress)
			must(err)
			plan, err = repo.ReadEditorPlan(ctx, productID)
			must(err)
			for _, pub := range plan.Publications {
				if pub.Channel == "flowwow" && (!pub.CanRetryRead || pub.CanRestorePhotoOrder) {
					t.Fatalf("already attempted repair should only offer readback: %+v", pub)
				}
			}
			must(repo.RetryEditorPublication(ctx, actor, productID, variantID, channel))
			must(pool.QueryRow(ctx, `SELECT progress->>'stage' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, variantID).Scan(&stage))
			if stage != "verify" {
				t.Fatalf("retried the mutation after one attempt: %s", stage)
			}
			// A prior version sent the zero VAT field, and Flowwow explicitly rejected
			// exactly that field. Only a manager's fresh command may amend that receipt.
			const rejectedVAT = `Flowwow: товар не принят — {"vat":"Поле недопустимо"}`
			progress.PhotoOrderSnapshot, err = json.Marshal(map[string]any{"active": true, "before": []string{"b", "a"}, "item": map[string]any{"vat": "0", "offerId": offer, "images": []string{"a", "b"}}})
			must(err)
			for _, ambiguous := range []bool{true, false} {
				progress.Ambiguous = ambiguous
				_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,message=$3 WHERE variant_id=$1 AND channel='flowwow'`, variantID, progress, rejectedVAT)
				must(err)
				err = repo.RestoreFlowwowPhotoOrder(ctx, actor, productID, variantID)
				if ambiguous {
					if !errors.Is(err, ErrInvalidInput) {
						t.Fatalf("ambiguous response authorized mutation: %v", err)
					}
				} else {
					must(err)
				}
			}
			var resumed ce.Progress
			must(pool.QueryRow(ctx, `SELECT progress FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, variantID).Scan(&resumed))
			if resumed.Stage != ce.FlowwowSendPhotoOrder || !resumed.PhotoOrderVATRetry || !resumed.PhotoOrderRepairUsed || len(resumed.PhotoOrderSnapshot) == 0 {
				t.Fatalf("lost original VAT rejection: %+v", resumed)
			}
			resumed.Stage = "verify"
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,message=$3 WHERE variant_id=$1 AND channel='flowwow'`, variantID, resumed, rejectedVAT)
			must(err)
			if err = repo.RestoreFlowwowPhotoOrder(ctx, actor, productID, variantID); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("VAT correction may only run once: %v", err)
			}
		}

		if channel == "flowwow" {
			gallery := request.Images
			request.Channel.Gallery = &gallery
			request.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: remote, OfferID: offer, Photos: gallery}
			request.PreserveChannelGallery = true
			payload, err := json.Marshal(request)
			must(err)
			progress = ce.Progress{Stage: ce.GalleryConflictStage, IDs: ids}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,message=$3,payload=$4,pending_payload=null,pending_fingerprint=null WHERE variant_id=$1 AND channel='flowwow'`, variantID, progress, ce.FlowwowUnknownCover, payload)
			must(err)
			if err = repo.RetryEditorPublication(ctx, actor, productID, variantID, channel); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("missing current selection: %v", err)
			}
			_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES ($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint,'flowwow',$3::jsonb)))) ON CONFLICT (product_id) DO UPDATE SET config=EXCLUDED.config`, productID, variantID, request.Channel)
			must(err)
			plan, err := repo.ReadEditorPlan(ctx, productID)
			must(err)
			for _, entry := range plan.Publications {
				if entry.Channel == channel && !entry.CanRetryRead {
					t.Fatal("missing Flowwow saved gallery retry")
				}
			}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=payload,pending_fingerprint=fingerprint WHERE variant_id=$1 AND channel='flowwow'`, variantID)
			must(err)
			if err = repo.RetryEditorPublication(ctx, actor, productID, variantID, channel); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("replayed with pending changes: %v", err)
			}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=null,pending_fingerprint=null WHERE variant_id=$1 AND channel='flowwow'`, variantID)
			must(err)
			must(repo.RetryEditorPublication(ctx, actor, productID, variantID, channel))
			var stage string
			must(pool.QueryRow(ctx, `SELECT progress->>'stage' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, variantID).Scan(&stage))
			if stage != ce.FlowwowRetrySavedGallery {
				t.Fatal(stage)
			}
		}

		if channel == "wb" {
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,message='Проверьте цену в кабинете Wildberries' WHERE variant_id=$1 AND channel='wb'`, variantID, progress)
			must(err)
			plan, err := repo.ReadEditorPlan(ctx, productID)
			must(err)
			for _, entry := range plan.Publications {
				if entry.Channel == "wb" && entry.CanRetryRead {
					t.Fatal("price issue advertised as a photo readback")
				}
			}
			must(repo.RetryEditorPublication(ctx, actor, productID, variantID, channel))
			var stage string
			must(pool.QueryRow(ctx, `SELECT progress->>'stage' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='wb'`, variantID).Scan(&stage))
			if stage != progress.Stage {
				t.Fatalf("unrelated price retry changed from %s to %s", progress.Stage, stage)
			}
			progress.Ambiguous = false
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=$2,pending_payload=NULL,pending_fingerprint=NULL,message='Связь WB изменилась. Цена не отправлялась' WHERE variant_id=$1 AND channel='wb'`, variantID, progress)
			must(err)
			_, err = pool.Exec(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,sort_order) VALUES($1,$2,'https://images.example.test/current.jpg',99)`, productID, variantID)
			must(err)
			must(repo.VerifyCurrentGallery(ctx, actor, productID, variantID, "wb"))
			var saved ce.Progress
			must(pool.QueryRow(ctx, `SELECT progress FROM catalog_editor_publications WHERE variant_id=$1 AND channel='wb'`, variantID).Scan(&saved))
			if saved.Stage != ce.CurrentGalleryCheck || len(saved.CheckSitePhotos) == 0 || saved.CheckSitePhotos[len(saved.CheckSitePhotos)-1] != "https://images.example.test/current.jpg" {
				t.Fatal("current site photos not queued")
			}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='failed',progress='{}',pending_payload=NULL,pending_fingerprint=NULL,message='связанная карточка Wildberries не найдена' WHERE variant_id=$1 AND channel='wb'`, variantID)
			must(err)
			plan, err = repo.ReadEditorPlan(ctx, productID)
			must(err)
			found := false
			for _, entry := range plan.Publications {
				if entry.Channel == "wb" {
					found = entry.CanRetryRead
				}
			}
			if !found {
				t.Fatal("missing initial read retry")
			}
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET remote_id=remote_id||'7' WHERE variant_id=$1 AND channel='wb'`, variantID)
			must(err)
			if err = repo.RetryEditorPublication(ctx, actor, productID, variantID, "wb"); !errors.Is(err, ErrInvalidInput) {
				t.Fatal("relinked initial lookup retried")
			}

		}
	}
}

func TestFlowwowRetryKeepsReadsOnTheirOriginalSideOfTheWrite(t *testing.T) {
	const remote, offer = "21", "silver"
	ids := ce.RemoteIDs{ProductID: remote, OfferID: offer}
	r := ce.Request{ProductID: 1, VariantID: 2, Action: "update", ExistingID: offer, SKU: offer}
	payload, _ := json.Marshal(r)
	for _, tc := range []struct {
		name, stage, operation, next string
		ids                          ce.RemoteIDs
		ambiguous, allowed           bool
	}{
		{"before first lookup", "", "products", "update", ce.RemoteIDs{}, false, true},
		{"found before update", "update", "products", "update", ids, false, true},
		{"post-write lookup", "verify", "products", "verify", ids, true, true},
		{"unknown write", "update", "products", "", ids, true, false},
		{"lock in mutation", "update", "products/update", "", ids, false, false},
		{"changed remote", "verify", "products", "", ce.RemoteIDs{ProductID: "33", OfferID: offer}, true, false},
		{"receipt without offer", "verify", "products", "", ce.RemoteIDs{ProductID: remote}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := linkedReadRetry(1, 2, "flowwow", "failed", "Flowwow: API вернул HTTP 423 ("+tc.operation+")", remote, offer, payload, ce.Progress{IDs: tc.ids, Stage: tc.stage, Ambiguous: tc.ambiguous})
			if ok != tc.allowed || ok && (p.Stage != tc.next || p.IDs.ProductID != remote || p.IDs.OfferID != offer || p.Ambiguous != tc.ambiguous) {
				t.Fatalf("eligible=%v, progress=%+v", ok, p)
			}
		})
	}
}

func TestProtectedWBPhotosOnlyReadCompleteSelection(t *testing.T) {
	h := ce.Request{ProductID: 1, VariantID: 2, Action: "updating", ExistingID: "42", Images: []string{"first", "second"}}
	h.Channel.Gallery = &h.Images
	h.Marketplace.Article = "sku"
	raw, _ := json.Marshal(h)
	n := len(h.Images)
	p := ce.Progress{Stage: "media", UpdateRequest: &h, PhotoCount: &n, PhotoWrite: h.Images, IDs: ce.RemoteIDs{ProductID: "42", OfferID: "sku"}}
	check := func(remote string) (ce.Progress, bool) {
		return linkedReadRetry(1, 2, "wb", "needs_attention", ce.WBVideoProtected, remote, "sku", raw, p)
	}
	if got, ok := check("42"); !ok || !got.RequireWBVideo || got.Stage != ce.WBLinkedGalleryReadback {
		t.Fatal(got)
	}
	if _, ok := check("43"); ok {
		t.Fatal("changed target")
	}
	h.Channel.Gallery = nil
	p.WBPhotoMatching = true
	if got, ok := check("42"); !ok || !got.RequireWBVideo || got.Stage != ce.WBLinkedGalleryReadback {
		t.Fatal(got)
	}
	h.Channel.Gallery = &h.Images
	p.PhotoWrite = h.Images[:1]
	if _, ok := check("42"); ok {
		t.Fatal("partial selection")
	}
}

func TestObservedFlowwowLockedBeforeWrite(t *testing.T) {
	raw, _ := json.Marshal(ce.Request{ProductID: 1, VariantID: 2, Action: "update", SKU: "209", ExistingID: "209"})
	order := []string{"https://content2.flowwow-images.com/data/flowers/524x524/17/detail.jpg"}
	n := len(order)
	receipt := ce.Progress{Stage: ce.FlowwowRetryObservedGallery, IDs: ce.RemoteIDs{OfferID: "209", ProductID: "33"}, PhotoCount: &n, PhotoWrite: order, FlowwowObservedOrder: order}
	check := func(operation, remote string, want bool) {
		t.Helper()
		p, ok := linkedReadRetry(1, 2, "flowwow", "failed", "Flowwow: API вернул HTTP 423 ("+operation+")", remote, "209", raw, receipt)
		if ok != want || p.Stage != receipt.Stage {
			t.Fatalf("retry %s remote %s = %v", operation, remote, ok)
		}
	}
	if _, ok := linkedReadRetry(1, 2, "flowwow", "failed", flowwowLongDescription, "33", "209", raw, receipt); !ok {
		t.Fatal("seller correction blocked")
	}
	explicit, _ := json.Marshal(ce.Request{ProductID: 1, VariantID: 2, Action: "update", SKU: "209", ExistingID: "209", ApplySiteDescription: true})
	if _, ok := linkedReadRetry(1, 2, "flowwow", "failed", flowwowLongDescription, "33", "209", explicit, receipt); ok {
		t.Fatal("site override retried")
	}
	const op = "categories/subCategoryProperties"
	check(op, "33", true)
	check("products", "33", true)
	check("products/update", "33", false)
	check(op, "34", false)
	receipt.Ambiguous = true
	check(op, "33", false)
	receipt.Ambiguous = false
	receipt.PhotoWrite = nil
	check(op, "33", false)
}

func TestRefreshOzonSelectionSameDestinationOnly(t *testing.T) {
	article := "same"
	p := ce.Progress{IDs: ce.RemoteIDs{OfferID: article, Barcode: "123", ProductID: "33"}}
	old := ce.Request{ProductID: 1, VariantID: 2, Action: "update", ExistingID: article, Barcode: "123", Images: []string{"a"}}
	old.Channel.Article = &article
	next := old
	next.Images = []string{"b"}
	if !canRefreshOzonSelection(old, next, p, "") {
		t.Fatal("new site photo blocked")
	}
	local := next
	local.Barcode = "site"
	p.UpdateRequest = &old
	if !canRefreshOzonSelection(local, local, p, "site") || canRefreshOzonSelection(local, local, p, "other") || canRefreshOzonSelection(old, local, p, "site") {
		t.Fatal("local and seller barcode ownership")
	}
	for i, change := range []func(*ce.Request){
		func(r *ce.Request) { r.ExistingID = "other" }, func(r *ce.Request) { r.VariantID++ }, func(r *ce.Request) { r.Barcode = "456" },
		func(r *ce.Request) { r.Channel.Gallery = &r.Images }, func(r *ce.Request) { r.PackagingOnly = true }, func(r *ce.Request) { r.ProcurementMeasurements = true },
		func(r *ce.Request) { r.PreserveChannelGallery = true }, func(r *ce.Request) { r.Action = "create" },
	} {
		r := next
		change(&r)
		if canRefreshOzonSelection(old, r, p, "") {
			t.Fatalf("unsafe revision %d", i)
		}
	}
}

func TestOldReadbackCannotWriteOrChangeTarget(t *testing.T) {
	r := ce.Request{ProductID: 1, VariantID: 2, Action: "update", ExistingID: "sku", SKU: "sku"}
	raw, _ := json.Marshal(r)
	p := ce.Progress{Stage: "update", IDs: ce.RemoteIDs{ProductID: "42", OfferID: "sku"}, FlowwowSubmittedText: &ce.FlowwowSubmittedText{Name: "name"}, PhotoWrite: []string{"photo"}}
	n := 1
	p.PhotoCount = &n
	for _, remote := range []string{"42", "99"} {
		out, ok := linkedReadRetry(1, 2, "flowwow", "failed", "Flowwow: API вернул HTTP 423 (products/update)", remote, "sku", raw, p)
		if ok != (remote == "42") || ok && out.Stage != "verify" {
			t.Fatalf("linked verification %v %+v", ok, out)
		}
	}
}

func TestUnrelatedSaveDoesNotReplayStoppedUpdate(t *testing.T) {
	raw := []byte(`{"action":"update","existingId":"44","name":"Фикус","priceMinor":100}`)
	after := []byte(`{"action":"update","existingId":"44","name":"Фикус","priceMinor":200}`)
	if !stoppedContentUpdate("wb", "needs_attention", ce.WBVideoProtected, raw, ce.Progress{Stage: "media"}) || !sameEditorUpdate("wb", raw, after) {
		t.Fatal("price edit would replay blocked media")
	}
	if stoppedContentUpdate("wb", "synced", ce.WBVideoProtected, raw, ce.Progress{}) || stoppedContentUpdate("wb", "failed", "timeout", raw, ce.Progress{}) {
		t.Fatal("ordinary retry disabled")
	}
}

func TestWBDefaultArticleScope(t *testing.T) {
	a := "97"
	ch := EditorChannel{Mode: "create", Article: &a, ExistingID: "1234"}
	if !wbDefaultArticle(ch, "97", "1234") || wbDefaultArticle(ch, "98", "1234") || wbDefaultArticle(ch, "97", "3456") {
		t.Fatal("wrong article scope")
	}
	ch.ReplaceLink = true
	if wbDefaultArticle(ch, "97", "1234") {
		t.Fatal("changed explicit selection")
	}
}
