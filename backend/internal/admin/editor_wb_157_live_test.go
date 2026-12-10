package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Replays the D6 catalogue incident against isolated PostgreSQL and the WB
// emulator, through Save, the actual publication worker, and seller readback.
func TestWBMissing157EditorSaveCreatesOnceOrAdoptsReplacement(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local publisher database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var db string
	if err = pool.QueryRow(ctx, "SELECT current_database()").Scan(&db); err != nil || db != "ficusin_local_publisher_test" {
		t.Skip("requires isolated local publisher database")
	}
	if err = migrate.Apply(ctx, pool, "../../../timeweb/migrations"); err != nil {
		t.Fatal(err)
	}
	const name = "Нефролепис Коттон Кэнди"
	const previous = "1029203068"
	const retail = int64(59000)
	for _, scenario := range []string{"absent", "manual_price", "replacement"} {
		manualCard := scenario == "replacement"
		t.Run(scenario, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			exec := func(q string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, q, args...); must(err) }
			tr := fmt.Sprint(time.Now().UnixNano())
			actor := Actor{Role: RoleManager}
			must(pool.QueryRow(ctx, `INSERT INTO customers(phone,full_name,consent_at) VALUES($1,'157 fixture',now()) RETURNING id`, tr).Scan(&actor.CustomerID))
			repo := NewPostgresRepository(pool).WithEditorPublicationMode("mock")
			product, err := repo.CreateProduct(ctx, actor, ProductCreate{Name: name, Description: "Комнатное растение", PriceMinor: retail, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 6}})
			must(err)
			variants, err := repo.ListProductVariants(ctx, product.ID)
			must(err)
			v := variants[0].ID
			defer func() {
				for _, table := range []string{"catalog_editor_price_publications", "catalog_editor_publications", "catalog_editor_remote_links"} {
					exec("delete from "+table+" where variant_id=$1", v)
				}
				exec("delete from admin_audit_log where actor_customer_id=$1", actor.CustomerID)
				exec("delete from products where id=$1", product.ID)
				exec("delete from customers where id=$1", actor.CustomerID)
			}()
			article := "нефролепис коттон кэнди"
			exec("update products set category_id=(select id from categories where name='Растения' order by id limit 1) where id=$1", product.ID)
			for _, code := range []string{"package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm", "package_weight_grams"} {
				exec(`insert into variant_attribute_values(variant_id,attribute_id,value) select $1,id,'20'::jsonb from attribute_definitions where code=$2 on conflict(variant_id,attribute_id) do update set value=excluded.value`, v, code)
			}
			const photo = "https://images.example.test/editor-157.jpg"
			const cover = "https://images.example.test/editor-157-site.jpg"
			exec("insert into product_media(product_id,object_key,is_primary,sort_order) values($1,$2,1,0),($1,$3,0,1)", product.ID, cover, photo)
			exec(`insert into catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) values($1,'wb','mock',$2,$3)`, v, previous, article)
			wb := integration.NewMockCatalog()
			seller := &integration.EditorPricePublisher{Marketplaces: wb.Executor, Mock: true}
			repo.WithEditorPriceReader(seller)
			raw, err := wb.Executor.ReadEditorReference(ctx, "wb", "attributes", 900003, 0, 0, "")
			must(err)
			must(repo.CacheEditorReference(ctx, "wb", "attributes", "900003:0:0:", raw))
			cacheWBPublicationReferences(t, ctx, repo, wb.Executor)
			var schema struct{ Data []ce.Attribute }
			must(json.Unmarshal(raw, &schema))
			ch := EditorChannel{Mode: "create", Enabled: true, Category: EditorCategory{ID: "900003"}, Article: &article, Attributes: map[string]any{"15000001": "Россия", "15000002": "6"}}
			m := EditorMarketplace{Name: name, Description: "Карточка D6", Article: article, Brand: "Фикусин", TNVED: "0602909900", WB: ch}
			var adopted string
			if manualCard {
				remote := ce.Request{Action: "create", ProductID: product.ID, VariantID: v, SKU: "157", Barcode: "4601234567013", Name: "Ручная карточка", Description: "Создана в кабинете WB", Marketplace: m, Channel: ch, Schema: schema.Data, WBPrice: "1900", SiteAttributes: map[string]any{"pot_diameter_cm": 6, "height_cm": 20}, Images: []string{photo}, Packaging: ce.Packaging{Length: 20, Width: 20, Height: 20, Weight: 20}}
				var state ce.Progress
				for i := 0; i < 20; i++ {
					res, err := wb.Advance(ctx, "wb", remote, state)
					must(err)
					state = res.Progress
					if res.Status == "created" {
						adopted = state.IDs.ProductID
						break
					}
				}
				if adopted == "" {
					t.Fatal("manual card was not created")
				}
			}
			calculated, compare, ok, err := ce.PriceFormula(ctx, pool, v, "wb", retail)
			must(err)
			if !ok || calculated <= 0 {
				t.Fatal("fixture is missing a real WB formula")
			}
			intent := &WBPriceRecovery{PreviousID: previous, Article: article, TargetID: adopted}
			changes := []RetailPriceChange{{VariantID: v, SitePriceMinor: retail, CheckWBPrice: true, WBRecovery: intent, ExcludedChannels: []string{"wb"}}}
			priceMode, displayPrice := "auto", "1"
			expected := calculated
			if scenario == "manual_price" {
				manual := int64(123456)
				changes[0].WBPriceMinor = &manual
				priceMode, displayPrice, expected = "manual", "1234.56", manual
				var markup float64
				must(pool.QueryRow(ctx, "SELECT marketplace_strike_markup::float8 FROM procurement_pricing_settings WHERE id=1").Scan(&markup))
				compare = procurement.CompareAtPrice((manual+99)/100, markup) * 100
			}
			preview, err := repo.PreviewEditorPrices(ctx, actor, product.ID, changes)
			must(err)
			if preview.Fingerprint == "" || len(preview.Prices) != 1 {
				t.Fatalf("missing price approval: %+v", preview)
			}
			line := preview.Prices[0]
			base, discount := procurement.WildberriesPriceFields(expected, compare)
			if line.NextMinor != base*(100-discount) || !manualCard && line.PreviousMinor != 0 || manualCard && line.PreviousMinor != 190000 {
				t.Fatalf("wrong price preview %+v, formula %d", line, calculated)
			}
			m.WB.StaleLinkID, m.WB.ReplaceLink = previous, true
			if manualCard {
				m.WB.Mode, m.WB.ExistingID = "link", adopted
			}
			plan := EditorPlan{Variants: []EditorVariantPlan{{VariantID: v, PriceMode: priceMode, WBPrice: displayPrice, Marketplace: m}}}
			command := func() EditorCommit {
				var rev int64
				var save string
				must(pool.QueryRow(ctx, "select editor_revision,gen_random_uuid()::text from products where id=$1", product.ID).Scan(&rev, &save))
				return EditorCommit{SaveID: save, Base: &rev, Config: &plan}
			}
			cmd := command()
			if _, err = repo.CommitEditor(ctx, actor, product.ID, cmd); err == nil {
				t.Fatal("recovery without price approval was accepted")
			}
			cmd.PriceApproval = preview.Fingerprint
			_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
			must(err)
			_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
			must(err)
			var wrong int
			must(pool.QueryRow(ctx, "select count(*) from catalog_editor_price_publications where variant_id=$1 and (target_id=$2 or $3='')", v, previous, adopted).Scan(&wrong))
			if wrong != 0 {
				t.Fatal("price job on old or absent WB target")
			}
			worker := &integration.EditorPublisher{Cards: wb, Prices: seller}
			createCalls := 0
			pub := editorPublisherFunc(func(ctx context.Context, channel string, r ce.Request, p ce.Progress) (ce.Result, error) {
				if p.Stage == "create" {
					if len(r.Images) != 1 || r.Images[0] != photo {
						t.Fatalf("WB creation gallery = %v, want the marketplace frame only", r.Images)
					}
					createCalls++
				}
				return worker.Advance(ctx, channel, r, p)
			})
			drive := func() {
				t.Helper()
				for i := 0; i < 35; i++ {
					exec("update catalog_editor_publications set next_attempt_at=now() where variant_id=$1 and channel='wb' and status='queued'", v)
					exec("update catalog_editor_price_publications set next_attempt_at=now() where variant_id=$1 and channel='wb' and status='queued'", v)
					must(ce.PricePublicationStep(ctx, pool, worker, "mock"))
					must(ce.PublicationStep(ctx, pool, pub, "mock"))
					var status, msg string
					must(pool.QueryRow(ctx, "select status,message from catalog_editor_publications where variant_id=$1 and channel='wb'", v).Scan(&status, &msg))
					if status == "failed" || status == "needs_attention" {
						t.Fatalf("WB content %s: %s", status, msg)
					}
					var remaining int
					must(pool.QueryRow(ctx, "select count(*) from catalog_editor_price_publications where variant_id=$1 and status != 'synced'", v).Scan(&remaining))
					if (status == "created" || status == "linked" || status == "synced") && remaining == 0 {
						return
					}
				}
				t.Fatal("price/content did not reach successful readback")
			}
			drive()
			read := func() string {
				t.Helper()
				card, err := wb.Executor.ReadEditorCardByArticle(ctx, "wb", article)
				must(err)
				if card == nil {
					t.Fatal("WB card missing after successful Save")
				}
				var linked string
				must(pool.QueryRow(ctx, "select remote_id from catalog_editor_remote_links where variant_id=$1 and channel='wb' and execution_mode='mock'", v).Scan(&linked))
				price, err := seller.ReadSellerPrice(ctx, "wb", linked, article)
				must(err)
				if linked == previous || card.ExternalIDs.ProductID != linked || price.Minor != line.NextMinor || (adopted != "" && linked != adopted) {
					t.Fatalf("WB card=%+v linked=%s seller=%+v approved=%+v", card.ExternalIDs, linked, price, line)
				}
				return linked
			}
			first := read()
			t.Logf("approved %d → %d kopecks, resulting nmID %s", line.PreviousMinor, line.NextMinor, first)
			m.WB.StaleLinkID, m.WB.ReplaceLink, m.WB.Mode, m.WB.ExistingID = "", false, "create", ""
			m.Name = "Нефролепис Коттон Кэнди D6"
			m.WB.Name = &m.Name
			plan.Variants[0].Marketplace = m
			if priceMode == "auto" {
				plan.Variants[0].WBPrice = strconv.FormatInt(calculated/100, 10)
			}
			ordinary := changes[0]
			ordinary.WBRecovery, ordinary.ExcludedChannels = nil, nil
			repeated, err := repo.PreviewEditorPrices(ctx, actor, product.ID, []RetailPriceChange{ordinary})
			must(err)
			if len(repeated.Prices) != 0 || len(repeated.Warnings) != 0 || repeated.Fingerprint == "" {
				t.Fatalf("unchanged WB requested another confirmation: %+v", repeated)
			}
			cmd = command()
			cmd.PriceApproval = repeated.Fingerprint
			_, err = repo.CommitEditor(ctx, actor, product.ID, cmd)
			must(err)
			drive()
			if read() != first || (!manualCard && createCalls != 1) || (manualCard && createCalls != 0) {
				t.Fatalf("unexpected create count %d (manual %v)", createCalls, manualCard)
			}
			card, err := wb.Executor.ReadEditorCardByArticle(ctx, "wb", article)
			must(err)
			if card.Card.Name != m.Name {
				t.Fatalf("second Save lost update: %s", card.Card.Name)
			}
		})
	}
}
