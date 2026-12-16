package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	fw "github.com/avpavlo8/ficusin-store/backend/internal/flowwow"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFlowwowPublicationLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	var db string
	if e = pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db); e != nil || db != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", e)
	}
	if e = migrate.Apply(ctx, pool, "../../../timeweb/migrations"); e != nil {
		t.Fatal(e)
	}
	tag := fmt.Sprint(time.Now().UnixNano())
	var customer int64
	if e = pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Flowwow test',NOW()) RETURNING id`, tag+"@example.invalid", "+7"+tag[len(tag)-10:]).Scan(&customer); e != nil {
		t.Fatal(e)
	}
	actor := Actor{CustomerID: customer, Role: RoleOwner}
	client := integration.NewMockFlowwowClient()
	references := fw.Service{Pool: pool, Mode: "mock", Client: client}
	for _, category := range []string{"14", "431", "101"} {
		if _, err := references.Reference(ctx, "attributes", category); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock").WithEditorFlowwowShop(client.ShopID())
	p, e := repo.CreateProduct(ctx, actor, ProductCreate{Name: "Flowwow site " + tag, Description: "Site description", PriceMinor: 123400, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13, "height_cm": 30}})
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, p.ID)
		pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id IN(SELECT id FROM product_variants WHERE product_id=$1)`, p.ID)
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, customer)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, p.ID)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, customer)
	}()
	variants, e := repo.ListProductVariants(ctx, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	id := variants[0].ID
	if _, e = pool.Exec(ctx, `INSERT INTO product_media(product_id,object_key,is_primary) VALUES($1,'https://images.example.test/flowwow.jpg',1)`, p.ID); e != nil {
		t.Fatal(e)
	}
	t.Run("read latest saved Flowwow content without dispatching pending writes", func(t *testing.T) {
		const offer = "195"
		const remote = "77577274"
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := pool.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO product_media(product_id,variant_id,object_key,is_primary) VALUES($1,$2,'https://images.example.test/plant.jpg',0)`, p.ID, id)
		defer exec(`DELETE FROM product_media WHERE product_id=$1 AND variant_id=$2 AND object_key='https://images.example.test/plant.jpg'`, p.ID, id)
		exec(`INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock',$2,$3)`, id, remote, offer)
		defer exec(`DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow'`, id)
		defer exec(`DELETE FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id)
		old := ce.Request{ProductID: p.ID, VariantID: id, Action: "update", ExistingID: offer, Name: "previous"}
		prog := ce.Progress{IDs: ce.RemoteIDs{ProductID: remote, OfferID: offer}, Stage: ce.GalleryConflictStage, PhotoWrite: []string{"obsolete"}}
		exec(`INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,message,payload,progress,fingerprint)
 VALUES($1,'flowwow','mock','needs_attention','Откройте актуальную галерею Flowwow и сохраните новый выбор.',$2,$3,'old')`, id, old, prog)
		next := old
		next.Name = "latest"
		next.Channel.ExistingID = remote
		for _, invalid := range []string{"target", "price", "packaging", "fingerprint", ""} {
			candidate := next
			switch invalid {
			case "target":
				candidate.ExistingID = "another"
			case "price":
				candidate.Price = &ce.PriceRequest{PriceMinor: 50000}
			case "packaging":
				candidate.PackagingOnly = true
			}
			raw, err := json.Marshal(candidate)
			if err != nil {
				t.Fatal(err)
			}
			hash := editorPublicationFingerprint("flowwow", raw)
			if invalid == "fingerprint" {
				hash = "wrong"
			}
			exec(`UPDATE catalog_editor_publications SET pending_payload=$2,pending_fingerprint=$3 WHERE variant_id=$1 AND channel='flowwow'`, id, raw, hash)
			view, err := repo.ReadEditorPlan(ctx, p.ID)
			if err != nil || len(view.Publications) != 1 || view.Publications[0].CanCheckCurrent != (invalid == "") {
				t.Fatalf("%s eligibility %v %v", invalid, view.Publications, err)
			}
			err = repo.VerifyCurrentGallery(ctx, actor, p.ID, id, "flowwow")
			if invalid != "" {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("unsafe %s: %v", invalid, err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			var valid bool
			if err = pool.QueryRow(ctx, `SELECT status='queued' AND pending_payload IS NULL AND pending_fingerprint IS NULL AND fingerprint=$2 AND payload->>'name'='latest'
 AND progress->>'stage'=$3 AND NOT progress ? 'photoWrite' AND jsonb_array_length(progress->'checkSitePhotos')=1
 FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id, hash, ce.CurrentGalleryCheck).Scan(&valid); err != nil || !valid {
				t.Fatalf("pending write escaped read-only check: %v %v", valid, err)
			}
		}
	})
	plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: id, Saby: EditorSaby{Mode: "create", Category: EditorCategory{ID: "local"}, Folder: EditorCategory{ID: "local"}}, Marketplace: EditorMarketplace{Name: "Must not replace site name", Description: "Must not replace site description"}, Flowwow: EditorChannel{Enabled: true, Mode: "create", Category: EditorCategory{ID: "14"}, Attributes: map[string]any{"stock": 3, "height": map[string]any{"val": 30, "measure": 3}}}}}}
	t.Run("required attributes block plans without publishing or changing the site draft", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_references SET payload=jsonb_set(payload,'{data}',(payload->'data') || '[{"name":"Место выращивания","type":"text","field":"place","required":true}]'::jsonb) WHERE channel='flowwow' AND scope=$1`, ce.FlowwowReferenceScope("mock", client.ShopID(), "14")); err != nil {
			t.Fatal(err)
		}
		v := plan.Variants[0]
		v.Flowwow.Attributes = map[string]any{"place": "   "}
		save := func(submit bool) error {
			return repo.saveEditorPlanTx(ctx, tx, actor, p.ID, EditorPlan{Variants: []EditorVariantPlan{v}}, submit, true)
		}
		for _, submit := range []bool{false, true} {
			if err := save(submit); !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "Место выращивания") {
				t.Fatalf("submit=%v: %v", submit, err)
			}
		}
		v.Flowwow.Enabled = false
		if err := save(false); err != nil {
			t.Fatal(err)
		}
		v.Flowwow.Enabled = true
		v.Flowwow.Attributes["place"] = "Теплица"
		if err := save(false); err != nil {
			t.Fatal(err)
		}
		v.Flowwow.Enabled = false
		for _, channel := range []string{"ozon", "wb"} {
			category := "99999"
			ch := EditorChannel{Enabled: true, Mode: "create", Category: EditorCategory{ID: category, TypeID: 123}}
			blank := "  "
			ch.Description = &blank
			v.Marketplace = EditorMarketplace{Brand: "Фикус", TNVED: "0602909900", Article: "test", Model: "Фикус", Units: 1}
			if channel == "ozon" {
				v.Marketplace.Ozon = ch
			} else {
				v.Marketplace.WB = ch
			}
			if _, err := tx.Exec(ctx, `INSERT INTO catalog_editor_references(channel,kind,scope,payload) VALUES ($1,'mock/attributes',$2,'{"data":[{"name":"Описание","required":true,"id":2},{"name":"Высота растения","required":true,"id":3}]}') ON CONFLICT(channel,kind,scope) DO UPDATE SET fetched_at=now(),payload=EXCLUDED.payload`, channel, category+":123:0:"); err != nil {
				t.Fatal(err)
			}
			if err := save(false); !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "Описание") {
				t.Fatalf("%s required blank override: %v", channel, err)
			}
			if channel == "ozon" {
				v.Marketplace.Ozon.Description = nil
			} else {
				v.Marketplace.WB.Description = nil
			}
			if err := save(false); err != nil {
				t.Fatalf("%s fallback: %v", channel, err)
			}
		}
	})
	for _, tc := range []struct {
		name, shop, category, action string
		want                         int64
	}{
		{"new plant", client.ShopID(), "14", "create", 148100},
		{"new replacement", client.ShopID(), "14", "resolve", 148100},
		{"existing card", client.ShopID(), "14", "update", 123400},
		{"ficus", client.ShopID(), "431", "create", 148100},
		{"other category", client.ShopID(), "101", "create", -1},
		{"resolve with unpriced category", client.ShopID(), "101", "resolve", 0},
		{"resolve without category", client.ShopID(), "", "resolve", 0},
		{"invalid resolve category", client.ShopID(), "abc", "resolve", -1},
		{"invalid new category", client.ShopID(), "-9", "create", -1},
		{"other shop", "123456", "14", "create", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			candidate := plan
			candidate.Variants = append([]EditorVariantPlan(nil), plan.Variants...)
			ch := &candidate.Variants[0].Flowwow
			ch.Category.ID = tc.category
			if tc.action != "create" {
				_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock','7123','previous-flowwow-offer')`, id)
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == "resolve" {
				newOffer := "new-" + tag
				ch.Article = &newOffer
				ch.ReplaceLink = true
			}
			scopedRepo := NewPostgresRepository(pool).WithEditorPublicationMode("mock").WithEditorFlowwowShop(tc.shop)
			if tc.want > 0 && tc.action != "update" {
				category, err := strconv.ParseInt(tc.category, 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				service := fw.Service{Pool: pool, Client: integration.NewFlowwowClient("", tc.shop)}
				quoted, err := service.RetailQuote(ctx, category, 123400, true)
				if err != nil || quoted != tc.want {
					t.Fatalf("first price quote %d, expected %d: %v", quoted, tc.want, err)
				}
			}
			var fingerprint string
			for i := 0; i < 2; i++ {
				err = scopedRepo.saveEditorPlanTx(ctx, tx, actor, p.ID, candidate, true, true)
				if tc.want < 0 {
					if !errors.Is(err, ErrInvalidInput) {
						t.Fatalf("invalid category %q accepted: %v", tc.category, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var frozen ce.Request
				var hash string
				if err = tx.QueryRow(ctx, `SELECT payload,fingerprint FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&frozen, &hash); err != nil {
					t.Fatal(err)
				}
				if frozen.PriceMinor != tc.want || frozen.Action != tc.action || i > 0 && hash != fingerprint {
					t.Fatalf("save %d: action=%s, price=%d, fingerprint=%s (previous %s)", i, frozen.Action, frozen.PriceMinor, hash, fingerprint)
				}
				fingerprint = hash
			}
		})
	}
	t.Run("visible shots with independent storefront and Flowwow covers", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		const a = "https://images.example.test/plant.jpg"
		const b = "https://images.example.test/leaf.jpg"
		if _, err := tx.Exec(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,sort_order) VALUES($1,$2,$3,1),($1,$2,$4,2)`, p.ID, id, a, b); err != nil {
			t.Fatal(err)
		}
		candidate := plan
		candidate.Variants = slices.Clone(plan.Variants)
		v := &candidate.Variants[0]
		v.VariantPhotosOnly = true
		v.PhotoOrder = &[]EditorOrderedPhoto{{URL: "https://images.example.test/slide.jpg", MarketplaceOnly: true}, {URL: a}, {URL: b}}
		v.PhotoCovers = map[string]string{"flowwow": b}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, candidate, true, true); err != nil {
			t.Fatal(err)
		}
		for ch, want := range map[string][]string{"flowwow": {b, a}, "saby": {"https://images.example.test/flowwow.jpg", a, b}} {
			var req ce.Request
			if err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2`, id, ch).Scan(&req); err != nil || !slices.Equal(req.Images, want) {
				t.Fatalf("%s %v %v", ch, req.Images, err)
			}
		}
	})
	t.Run("variant gallery freezes only the selected destination", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		const original = "https://images.example.test/flowwow.jpg"
		photos := []string{"https://cdn.example.test/channel-cover.jpg", original}
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_editor_uploads(product_id,actor_id,token,card_url,large_url,ready) VALUES($1,$2,'channel-only','https://cdn.example.test/small.jpg',$3,true)`, p.ID, actor.CustomerID, photos[0]); err != nil {
			t.Fatal(err)
		}
		candidate := plan
		candidate.Variants = append([]EditorVariantPlan(nil), plan.Variants...)
		candidate.Variants[0].Flowwow.Gallery = &photos
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, candidate, true, false); err != nil {
			t.Fatal(err)
		}
		var frozen ce.Request
		if err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&frozen); err != nil {
			t.Fatal(err)
		}
		if frozen.Channel.Gallery == nil || !slices.Equal(frozen.Images, photos) || !slices.Equal(*frozen.Channel.Gallery, photos) {
			t.Fatalf("wrong publication: %+v", frozen)
		}
		var retained bool
		if err := tx.QueryRow(ctx, `SELECT published FROM catalog_editor_uploads WHERE product_id=$1 AND token='channel-only'`, p.ID).Scan(&retained); err != nil || !retained {
			t.Fatalf("marketplace-only upload not retained: %v %v", retained, err)
		}
		var site []string
		if err := tx.QueryRow(ctx, `SELECT array_agg(object_key ORDER BY sort_order,id) FROM product_media WHERE product_id=$1`, p.ID).Scan(&site); err != nil || !slices.Equal(site, []string{original}) {
			t.Fatalf("site changed: %v %v", site, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock','7123',$2)`, id, frozen.SKU); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='synced', progress=jsonb_build_object('ids',jsonb_build_object('productId','7123','offerId',$2::text)) WHERE variant_id=$1 AND channel='flowwow'`, id, frozen.SKU); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET description='Other content' WHERE id=$1`, p.ID); err != nil {
			t.Fatal(err)
		}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, plan, true, false); err != nil {
			t.Fatal(err)
		}
		var update ce.Request
		if err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&update); err != nil {
			t.Fatal(err)
		}
		if update.Action != "update" || !update.PreserveChannelGallery || !slices.Equal(update.Images, photos) {
			t.Fatalf("content save replaced channel photos: %+v", update)
		}
	})
	t.Run("a revised Ozon gallery replaces a stopped pre-import merge", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		offer := "gallery-" + tag
		const productID = "71231"
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'ozon','mock',$2,$3)`, id, productID, offer); err != nil {
			t.Fatal(err)
		}
		selected := plan
		selected.Variants = append([]EditorVariantPlan(nil), plan.Variants...)
		base := &ce.GalleryBaseline{ProductID: productID, OfferID: offer, Photos: []string{"https://remote.example.test/1.jpg"}}
		photos := []string{"https://cdn.example.test/new-ozon.jpg"}
		selected.Variants[0].PriceMode = "auto"
		selected.Variants[0].Marketplace.Ozon = EditorChannel{Enabled: true, Mode: "link", ExistingID: "id:" + productID, Article: &offer, Gallery: &photos, GalleryBase: base}
		prev := ce.Request{Action: "update", ProductID: p.ID, VariantID: id, ExistingID: offer}
		receipt := ce.Progress{Stage: "update", CreateAttempted: true, IDs: ce.RemoteIDs{ProductID: productID, OfferID: offer}, UpdateRequest: &prev}
		const message = "Ozon: после объединения получится 17 фото, максимум 15. На Ozon уже 14 фото. Выберите, какие фотографии оставить."
		if _, err := tx.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,status,payload,progress,fingerprint,message) VALUES($1,'ozon','mock','needs_attention',$2,$3,'previous',$4)`, id, prev, receipt, message); err != nil {
			t.Fatal(err)
		}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, selected, true, true); err != nil {
			t.Fatal(err)
		}
		var job ce.Request
		var stage string
		var cleared bool
		if err := tx.QueryRow(ctx, `SELECT payload,status,pending_payload IS NULL AND progress->>'stage' IS NULL FROM catalog_editor_publications WHERE variant_id=$1 AND channel='ozon'`, id).Scan(&job, &stage, &cleared); err != nil {
			t.Fatal(err)
		}
		if stage != "prepared" || !cleared || !slices.Equal(job.Images, photos) || job.Channel.GalleryBase.ProductID != productID {
			t.Fatalf("corrected selection did not resume: %s %v %+v", stage, cleared, job)
		}
	})
	t.Run("variant photo order survives disconnected channels and feeds only its public subset to Saby", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		photos := []EditorOrderedPhoto{}
		for i := range 7 {
			photos = append(photos, EditorOrderedPhoto{URL: fmt.Sprintf("https://images.example.test/d9-%d.jpg", i), MarketplaceOnly: true})
		}
		first := EditorPlan{Variants: []EditorVariantPlan{{VariantID: id, PhotoOrder: &photos}}}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, first, true, true); err != nil {
			t.Fatal(err)
		}
		var stored EditorPlan
		if err := tx.QueryRow(ctx, `SELECT config FROM catalog_editor_plans WHERE product_id=$1`, p.ID).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored.Variants[0].PhotoOrder == nil || !slices.Equal(*stored.Variants[0].PhotoOrder, photos) {
			t.Fatal("order not persisted")
		}
		next := plan
		next.Variants = append([]EditorVariantPlan(nil), plan.Variants...)
		old := []string{"https://example.test/obsolete.jpg"}
		next.Variants[0].Flowwow.Gallery = &old
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, next, true, true); err != nil {
			t.Fatal(err)
		}
		var sb, fw ce.Request
		if err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&fw); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel='saby'`, id).Scan(&sb); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(fw.Images, editorOrderedURLs(&photos, false)[:6]) || !slices.Equal(sb.Images, []string{"https://images.example.test/flowwow.jpg"}) {
			t.Fatalf("incorrect projection Flowwow=%v Saby=%v", fw.Images, sb.Images)
		}
		var explicit bool
		if err := tx.QueryRow(ctx, `SELECT site_gallery_explicit FROM product_variants WHERE id=$1`, id).Scan(&explicit); err != nil || !explicit {
			t.Fatalf("explicit empty gallery %v %v", explicit, err)
		}
	})
	t.Run("missing plant tariff never schedules the site price", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `DELETE FROM flowwow_retail_markup_categories WHERE shop_id=$1 AND markup_category_id=14`, client.ShopID()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM flowwow_item_tariffs WHERE shop_id=$1 AND category_id=14`, client.ShopID()); err != nil {
			t.Fatal(err)
		}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, plan, true, false); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("missing tariff: %v", err)
		}
		var queued bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow')`, id).Scan(&queued); err != nil || queued {
			t.Fatalf("Flowwow publication exists: %v (%v)", queued, err)
		}
	})
	if _, err := repo.SaveEditorPlan(ctx, Actor{CustomerID: customer}, p.ID, plan, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unprivileged publication: %v", err)
	}
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	sabyID := "flowwow-test-" + tag
	if _, e = pool.Exec(ctx, `INSERT INTO saby_nomenclature(saby_id,name) VALUES($1,'Test source')`, sabyID); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, `DELETE FROM saby_nomenclature WHERE saby_id=$1`, sabyID)
	if _, e = pool.Exec(ctx, `UPDATE products SET status='draft',saby_fields=ARRAY['stock'] WHERE id=$1`, p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET saby_id=$2,is_active=1 WHERE id=$1`, id, sabyID); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO inventory(variant_id,warehouse_id,available_qty,reserved_qty,synced_at) SELECT $1,id,5,0,NOW() FROM warehouses WHERE saby_id='saby-ryazan-main' ON CONFLICT(warehouse_id,variant_id) DO UPDATE SET available_qty=5,reserved_qty=0,synced_at=NOW()`, id); e != nil {
		t.Fatal(e)
	}
	publisher := ce.ChannelPublishers{"flowwow": &fw.Service{Pool: pool, Client: client, Mode: "mock"}}
	// The draft can wait at zero longer than the ordinary retry budget.
	if _, e = pool.Exec(ctx, `UPDATE inventory SET available_qty=0 WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET attempts=260 WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
		t.Fatal(e)
	}
	var waiting bool
	if e = pool.QueryRow(ctx, `SELECT status='prepared' AND message LIKE '%поступления%' AND attempts=0 AND next_attempt_at>NOW() AND progress='{}'::jsonb FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&waiting); e != nil || !waiting {
		t.Fatalf("expected deferred creation: %v %v", waiting, e)
	}
	t.Run("edit or disable while waiting", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		revised := plan
		revised.Variants = append([]EditorVariantPlan(nil), plan.Variants...)
		description := "Updated while waiting"
		revised.Variants[0].Flowwow.Description = &description
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, revised, true, true); err != nil {
			t.Fatal(err)
		}
		var state string
		var text string
		if err := tx.QueryRow(ctx, `SELECT status,payload#>>'{channel,description}' FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&state, &text); err != nil || state != "prepared" || text != description {
			t.Fatalf("revision lost: %s %q %v", state, text, err)
		}
		revised.Variants[0].Flowwow = EditorChannel{PublicationPaused: true}
		if err := repo.saveEditorPlanTx(ctx, tx, actor, p.ID, revised, true, true); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&state); err != nil || state != "cancelled" {
			t.Fatalf("still pending: %s %v", state, err)
		}
	})
	t.Run("upgrade old failure only with unchanged consent and no write", func(t *testing.T) {
		sql, err := os.ReadFile("../../../timeweb/migrations/20261212_flowwow_wait_for_stock.sql")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, progress string
			pause, requeue bool
		}{
			{"unsent", `{"ids":{}}`, false, true}, {"uncertain", `{"stage":"reconcile","ambiguous":true}`, false, false}, {"disabled", `{}`, true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tx, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback(ctx)
				if _, err := tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='failed',execution_mode='live',progress=$2::jsonb,message='Flowwow: у товара нет свежего остатка для создания. Обновите остатки и повторите отправку' WHERE variant_id=$1 AND channel='flowwow'`, id, tc.progress); err != nil {
					t.Fatal(err)
				}
				if tc.pause {
					if _, err := tx.Exec(ctx, `UPDATE catalog_editor_plans SET config=jsonb_set(config,'{variants,0,flowwow,publicationPaused}','true') WHERE product_id=$1`, p.ID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := tx.Exec(ctx, string(sql)); err != nil {
					t.Fatal(err)
				}
				var prepared bool
				if err := tx.QueryRow(ctx, `SELECT status='prepared' AND progress='{}' AND attempts=0 FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&prepared); err != nil || prepared != tc.requeue {
					t.Fatalf("changed: %v %v", prepared, err)
				}
			})
		}
	})
	if rows, _, err := client.Products(ctx, map[string]any{}); err != nil || len(rows) != 0 {
		t.Fatalf("premature creation: %v %v", rows, err)
	}
	if _, e = pool.Exec(ctx, `UPDATE inventory SET available_qty=5,synced_at=now() WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at=now() WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	var status, remote, offer string
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&status); e != nil || status != "synced" {
		t.Fatalf("status %s %v", status, e)
	}
	if e = pool.QueryRow(ctx, `SELECT remote_id,offer_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='mock'`, id).Scan(&remote, &offer); e != nil {
		t.Fatal(e)
	}
	items, _, e := client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Price != "1481.00" || items[0].Stock != 5 || items[0].Name != p.Name || items[0].Description != "Site description" {
		t.Fatalf("site authority %+v %v", items, e)
	}
	t.Run("resolve an existing article at zero stock", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `UPDATE inventory SET available_qty=0 WHERE variant_id=$1`, id); err != nil {
			t.Fatal(err)
		}
		defer pool.Exec(ctx, `UPDATE inventory SET available_qty=5 WHERE variant_id=$1`, id)
		request := ce.Request{VariantID: id, Action: "resolve", SKU: offer}
		found, err := publisher.Advance(ctx, "flowwow", request, ce.Progress{})
		if err != nil || found.AwaitingStock || found.Progress.Stage != "update" || found.Progress.IDs.ProductID != remote {
			t.Fatalf("existing card blocked: %+v %v", found, err)
		}
		request.SKU = "absent-" + tag
		absent, err := publisher.Advance(ctx, "flowwow", request, ce.Progress{})
		if err != nil || !absent.AwaitingStock {
			t.Fatalf("absent card: %+v %v", absent, err)
		}
	})
	// Established links keep updating even if the create checkbox is cleared.
	plan.Variants[0].Flowwow.Enabled = false
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=234567 WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || fmt.Sprint(items[0].ProductID) != remote || items[0].Price != "1481.00" {
		t.Fatalf("linked update %+v %v", items, e)
	}

	// The stored Flowwow connection can be reused after the
	// main branch's permission split, without changing channel identity or price.
	if _, e = pool.Exec(ctx, `UPDATE products SET description='Administrator saved content' WHERE id=$1`, p.ID); e != nil {
		t.Fatal(e)
	}
	syncResult, e := repo.SyncExistingEditorPlan(ctx, Actor{CustomerID: customer, Role: RoleAdministrator}, p.ID)
	if e != nil || syncResult.Queued != 2 {
		t.Fatalf("stored Flowwow sync %+v %v", syncResult, e)
	}
	for i := 0; i < 3; i++ {
		if e = ce.PublicationStep(ctx, pool, publisher, "mock"); e != nil {
			t.Fatal(e)
		}
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Description != "Administrator saved content" || fmt.Sprint(items[0].ProductID) != remote {
		t.Fatalf("stored content sync %+v %v", items, e)
	}
	var leaked int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM product_external_ids WHERE variant_id=$1 AND provider IN ('flowwow','wildberries','ozon')`, id).Scan(&leaked); e != nil || leaked != 0 {
		t.Fatal("mock IDs leaked", leaked, e)
	}

	// Exercise the inventory worker with a network-isolated API adapter and live
	// receipt namespace. Only a fresh warehouse row authorizes a stock or visibility change.
	if _, e = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','live',$2,$3)`, id, remote, offer); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_publications SET execution_mode='live' WHERE variant_id=$1 AND channel='flowwow'`, id); e != nil {
		t.Fatal(e)
	}
	// Upgraded main receipts have an empty synced_remote_id and no managed-price flag.
	if _, e = pool.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,shop_id,offer_id,stock,price_minor,synced_at) VALUES($1,$2,$3,2,9988,NOW())`, id, client.ShopID(), offer); e != nil {
		t.Fatal(e)
	}
	service := &fw.Service{Pool: pool, Client: client, Mode: "live"}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 5 || items[0].Price != "1481.00" {
		t.Fatalf("fresh stock %+v %v", items, e)
	}
	if _, e = pool.Exec(ctx, `UPDATE inventory SET synced_at=NOW()-INTERVAL '3 hours' WHERE variant_id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=345678 WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	if e = service.InventoryStep(ctx); e != nil {
		t.Fatal(e)
	}
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Stock != 5 || items[0].Price != "1481.00" || items[0].IsActive == nil || !*items[0].IsActive {
		t.Fatalf("stale stock/price %+v %v", items, e)
	}
	setQty := func(qty int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE inventory SET available_qty=$2,synced_at=NOW() WHERE variant_id=$1`, id, qty); err != nil {
			t.Fatal(err)
		}
	}
	check := func(qty int, active bool, marker string) {
		t.Helper()
		if err := service.InventoryStep(ctx); err != nil {
			t.Fatal(err)
		}
		result, _, err := client.Products(ctx, map[string]any{"offerIds": []string{offer}})
		var hidden, reason string
		if e := pool.QueryRow(ctx, `SELECT hidden_remote_id,last_error FROM flowwow_inventory_sync WHERE variant_id=$1`, id).Scan(&hidden, &reason); e != nil {
			t.Fatal(e)
		}
		if err != nil || len(result) != 1 || result[0].Stock != qty || result[0].IsActive == nil || *result[0].IsActive != active || hidden != marker || reason != "" {
			t.Fatalf("expected qty=%d active=%v hidden=%q: got %+v %q %q %v", qty, active, marker, result, hidden, reason, err)
		}
	}
	setQty(0)
	check(0, false, remote)
	setQty(7)
	check(7, true, "")
	// This hide happened outside the worker (as if in the seller dashboard).
	if _, err := client.HideOutOfStock(ctx, offer, remote, nil); err != nil {
		t.Fatal(err)
	}
	setQty(0)
	check(0, false, "")
	setQty(3)
	check(3, false, "")
	// A command to follow stock must never override an explicitly protected remote price.
	if _, e = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET preserve_price=true WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='live'`, id); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE product_variants SET base_price_minor=500000 WHERE id=$1`, id); e != nil {
		t.Fatal(e)
	}
	setQty(4)
	check(4, false, "")
	items, _, e = client.Products(ctx, map[string]any{"offerIds": []string{offer}})
	if e != nil || len(items) != 1 || items[0].Price != "1481.00" {
		t.Fatal("overwrote preserved remote price", items, e)
	}
	if e = pool.QueryRow(ctx, `SELECT last_error FROM flowwow_inventory_sync WHERE variant_id=$1`, id).Scan(&status); e != nil || status != "" {
		t.Fatal("inventory failed", status, e)
	}
	if _, e = pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1 AND execution_mode='live'`, id); e != nil {
		t.Fatal(e)
	}
	references.Mode = "disabled"
	if _, err := references.Reference(ctx, "attributes", plan.Variants[0].Flowwow.Category.ID); err != nil {
		t.Fatal(err)
	}
	repo.WithEditorPublicationMode("disabled")
	plan.Variants[0].Flowwow.Enabled = true
	if _, e = repo.SaveEditorPlan(ctx, actor, p.ID, plan, true); e != nil {
		t.Fatal(e)
	}
	if e = ce.PublicationStep(ctx, pool, publisher, "live"); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=$1 AND channel='flowwow'`, id).Scan(&status); e != nil || status != "prepared" {
		t.Fatal("disabled preparation was promoted", status, e)
	}
}
