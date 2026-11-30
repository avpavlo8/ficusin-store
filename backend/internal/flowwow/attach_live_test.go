package flowwow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

type attachSellerStub struct {
	cards     map[int64]integration.FlowwowProduct
	assigns   int
	assignErr error
	lastOffer string
}

func (s *attachSellerStub) ReadAttachCard(_ context.Context, id int64) (*integration.FlowwowProduct, error) {
	card, ok := s.cards[id]
	if !ok {
		return nil, nil
	}
	return &card, nil
}

func (s *attachSellerStub) AssignAttachOffer(_ context.Context, id int64, offer string) error {
	s.assigns++
	s.lastOffer = offer
	if s.assignErr != nil {
		return s.assignErr
	}
	card := s.cards[id]
	card.OfferID = offer
	s.cards[id] = card
	return nil
}

func TestFlowwowAttachmentLocalDatabase(t *testing.T) {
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
	var db string
	if err = pool.QueryRow(ctx, `SELECT current_database()`).Scan(&db); err != nil || db != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", db, err)
	}
	if err = migrate.Apply(ctx, pool, "../../../timeweb/migrations"); err != nil {
		t.Fatal(err)
	}
	tag := fmt.Sprint(time.Now().UnixNano())
	var actorID int64
	if err = pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at) VALUES($1,$2,'Flowwow attach test',NOW()) RETURNING id`, tag+"@example.test", "+7"+tag[len(tag)-10:]).Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, actorID)
	actor := admin.Actor{CustomerID: actorID, Role: admin.RoleOwner}
	repo := admin.NewPostgresRepository(pool).WithEditorPublicationMode("mock")
	type fixture struct{ productID, variantID int64 }
	createVariant := func(label string) fixture {
		t.Helper()
		product, err := repo.CreateProduct(ctx, actor, admin.ProductCreate{Name: label + tag, Description: "Site only", PriceMinor: 10000, CatalogSection: "plants", VariantAttributes: map[string]any{"pot_diameter_cm": 13}})
		if err != nil {
			t.Fatal(err)
		}
		variants, err := repo.ListProductVariants(ctx, product.ID)
		if err != nil || len(variants) != 1 {
			t.Fatalf("reading fixture variants: %+v, %v", variants, err)
		}
		return fixture{product.ID, variants[0].ID}
	}
	first, second, third := createVariant("Attach one "), createVariant("Attach two "), createVariant("Attach three ")
	defer func() {
		for _, row := range []fixture{first, second, third} {
			pool.Exec(ctx, `DELETE FROM catalog_editor_remote_links WHERE variant_id=$1`, row.variantID)
			pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, row.variantID)
			pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, row.productID)
		}
		pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_customer_id=$1`, actorID)
	}()
	if _, err = pool.Exec(ctx, `INSERT INTO product_media(product_id,object_key,is_primary) VALUES($1,'https://images.example.test/already-on-site.jpg',1)`, first.productID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint,'wbPrice','1900','ozonPrice','2100'))))`, first.productID, first.variantID); err != nil {
		t.Fatal(err)
	}
	s := &Service{Pool: pool, Client: integration.NewMockFlowwowClient(), Mode: "mock"}
	cardID, unassigned := time.Now().UnixNano()/1000, time.Now().UnixNano()/1000+50000
	seller := &attachSellerStub{cards: map[int64]integration.FlowwowProduct{
		cardID:     {ProductID: cardID, OfferID: "existing-" + tag, Type: 1, SubCategoryID: 101, Name: "Seller title", Price: "123.45", Discount: "5", Stock: 7},
		unassigned: {ProductID: unassigned, Type: 1, SubCategoryID: 101},
	}}
	wantSKU := "wrong-sku"
	firstPair := AttachInput{VariantID: first.variantID, RemoteID: cardID, ExpectedSKU: &wantSKU}
	if _, err = s.attach(ctx, actorID, actor.Role, firstPair, seller); !errors.Is(err, ErrAttachInvalid) || seller.assigns != 0 {
		t.Fatalf("wrong variant SKU was accepted: %v", err)
	}
	if err = pool.QueryRow(ctx, `SELECT sku FROM product_variants WHERE id=$1`, first.variantID).Scan(&wantSKU); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := s.attach(ctx, actorID, actor.Role, firstPair, seller)
		if err != nil || result.OfferID != seller.cards[cardID].OfferID || seller.assigns != 0 {
			t.Fatalf("existing offer must only be read: %+v, %v", result, err)
		}
	}
	var status, offer, wbPrice string
	var preservePrice bool
	var progress ce.Progress
	if err = pool.QueryRow(ctx, `SELECT l.preserve_price,l.offer_id,p.status,p.progress,c.config#>>'{variants,0,wbPrice}'
 FROM catalog_editor_remote_links l JOIN catalog_editor_publications p USING(variant_id,channel,execution_mode)
 JOIN product_variants v ON v.id=l.variant_id JOIN catalog_editor_plans c ON c.product_id=v.product_id
 WHERE l.variant_id=$1 AND l.channel='flowwow'`, first.variantID).Scan(&preservePrice, &offer, &status, &progress, &wbPrice); err != nil || !preservePrice || offer != seller.cards[cardID].OfferID || status != "linked" || wbPrice != "1900" {
		t.Fatalf("completed receipt: price=%v offer=%q status=%q wb=%q error=%v", preservePrice, offer, status, wbPrice, err)
	}
	if progress.SitePhotos == nil || len(progress.SitePhotos.Unmanaged) != 1 || progress.SitePhotos.Unmanaged[0] != "https://images.example.test/already-on-site.jpg" {
		t.Fatalf("unmanaged gallery baseline was not persisted: %+v", progress.SitePhotos)
	}
	var auditCount int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='flowwow.link' AND actor_customer_id=$1`, actorID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("idempotent audit, writes=%d error=%v", auditCount, err)
	}
	secondPair := AttachInput{VariantID: second.variantID, RemoteID: unassigned}
	seller.assignErr = errors.New("lost response")
	if _, err = s.attach(ctx, actorID, actor.Role, secondPair, seller); !errors.Is(err, ErrAttachUnavailable) {
		t.Fatalf("unconfirmed assignment: %v", err)
	}
	if _, err = s.attach(ctx, actorID, actor.Role, AttachInput{VariantID: third.variantID, RemoteID: unassigned}, seller); !errors.Is(err, ErrAttachConflict) {
		t.Fatalf("another variant claimed the same remote card: %v", err)
	}
	card := seller.cards[unassigned]
	card.OfferID = seller.lastOffer
	seller.cards[unassigned] = card
	if _, err = s.attach(ctx, actorID, actor.Role, secondPair, seller); err != nil || seller.assigns != 1 {
		t.Fatalf("accepted assignment was repeated instead of read back, writes=%d error=%v", seller.assigns, err)
	}
	archived := unassigned + 1
	seller.cards[archived] = integration.FlowwowProduct{ProductID: archived, Type: 1, SubCategoryID: 101, IsArchived: true}
	if _, err = s.attach(ctx, actorID, actor.Role, AttachInput{VariantID: third.variantID, RemoteID: archived}, seller); !errors.Is(err, ErrAttachInvalid) {
		t.Fatalf("archived card was accepted: %v", err)
	}
}
