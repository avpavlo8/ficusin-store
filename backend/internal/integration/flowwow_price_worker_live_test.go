package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Verify the durable scheduling boundary, including the first read where stage
// is still empty. Only the local, isolated publisher fixture may run this test.
func TestFlowwowPriceWorkerPersistsLockedReadAndBackoff(t *testing.T) {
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
	var database string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, "SELECT current_database()").Scan(&database))
	if database != "ficusin_local_publisher_test" {
		t.Skip("isolated publisher DB required")
	}
	var product, variant, id int64
	tag := fmt.Sprint(time.Now().UnixNano())
	must(pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES('Price lock test',$1,'active','plants') RETURNING id`, "flowwow-price-lock-"+tag).Scan(&product))
	defer pool.Exec(ctx, "DELETE FROM products WHERE id=$1", product)
	must(pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D12',10000,1) RETURNING id`, product, tag).Scan(&variant))
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id) VALUES($1,'flowwow','mock','35',$2)`, variant, tag)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_remote_links WHERE variant_id=$1", variant)
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,payload,progress)
	VALUES($1,'flowwow','mock','content','needs_attention','{}',jsonb_build_object('stage','verify','ids',jsonb_build_object('productId','35','offerId',$2::text)))`, variant, tag)
	must(err)
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_publications WHERE variant_id=$1", variant)
	for _, stage := range []string{"create", "verify"} {
		_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET progress=jsonb_set(progress,'{stage}',to_jsonb($2::text)) WHERE variant_id=$1`, variant, stage)
		must(err)
		busy, err := ce.PriceContentBusy(ctx, pool, variant, "flowwow", "mock")
		must(err)
		if busy != (stage == "create") {
			t.Fatalf("content stage %s: busy=%v", stage, busy)
		}
	}
	r := ce.Request{Action: "price", ExistingID: tag, ProductID: product, VariantID: variant, PriceMinor: 10000, Price: &ce.PriceRequest{PriceMinor: 15000, TargetID: "35"}}
	raw, err := json.Marshal(r)
	must(err)
	must(pool.QueryRow(ctx, `INSERT INTO catalog_editor_price_publications(product_id,variant_id,channel,execution_mode,target_id,fingerprint,expected_site_price_minor,price_minor,price_origin,payload,status,approved_at,next_attempt_at)
	VALUES($1,$2,'flowwow','mock','35',encode(sha256(convert_to($3::jsonb::text,'UTF8')),'hex'),10000,15000,'explicit',$3,'queued',NOW(),'2000-01-01') RETURNING id`, product, variant, raw).Scan(&id))
	defer pool.Exec(ctx, "DELETE FROM catalog_editor_price_publications WHERE id=$1", id)
	client := NewFlowwowClient("private", "42")
	reads := 0
	client.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Path != "/apiseller/products" {
			t.Fatalf("unexpected marketplace mutation: %v", req.URL)
		}
		reads++
		return &http.Response{StatusCode: 423, Body: io.NopCloser(strings.NewReader(`{"message":"Каталог занят"}`)), Header: http.Header{"Retry-After": []string{"180"}}}, nil
	})
	publisher := &EditorPricePublisher{Flowwow: client}
	must(ce.PricePublicationStep(ctx, pool, publisher, "mock"))
	var delayed bool
	must(pool.QueryRow(ctx, `SELECT status='queued' AND progress->>'lockedReads'='1' AND COALESCE(progress->>'stage','')='' AND next_attempt_at>NOW()+INTERVAL '179 seconds' AND attempts=1 FROM catalog_editor_price_publications WHERE id=$1`, id).Scan(&delayed))
	if !delayed || reads != 1 {
		t.Fatalf("locked read was not durably delayed: delayed=%v reads=%d", delayed, reads)
	}
	must(ce.PricePublicationStep(ctx, pool, publisher, "mock"))
	if reads != 1 {
		t.Fatal("retried before Retry-After elapsed")
	}
}
