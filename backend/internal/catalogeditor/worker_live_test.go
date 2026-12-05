package catalogeditor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFlowwowVerificationDoesNotBlockWBOnLiveDatabase(t *testing.T) {
	for _, stage := range []string{"update", FlowwowSendPhotoOrder} {
		t.Run(stage, func(t *testing.T) { checkExpiredFlowwowWrite(t, stage) })
	}
}

func checkExpiredFlowwowWrite(t *testing.T, expiredStage string) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CRM_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var product, variant int64
	key := fmt.Sprint(time.Now().UnixNano())
	err = pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,catalog_section) VALUES('Lane test plant',$1,'active','plants') RETURNING id`, "publication-lanes-"+key).Scan(&product)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := pool.Exec(ctx, `DELETE FROM catalog_editor_publications WHERE variant_id=$1`, variant); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, product); err != nil {
			t.Error(err)
		}
	}()
	err = pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,sku,label,base_price_minor,is_active) VALUES($1,$2,'D12',100000,1) RETURNING id`, product, key).Scan(&variant)
	if err != nil {
		t.Fatal(err)
	}
	// An expired Flowwow write lease must resume through readback in the same
	// independent lane as an ordinary queued verification.
	_, err = pool.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,payload,progress,next_attempt_at,lease_until)
		VALUES($1,'flowwow','live','lane-test','processing',jsonb_build_object('variantId',$1::bigint,'action','update'),jsonb_build_object('stage',$2::text),'2001-01-01',NOW()-INTERVAL '1 minute'),
		      ($1,'wb','live','lane-test','queued',jsonb_build_object('variantId',$1::bigint,'action','update'),'{"stage":"wb-content-readback"}',NOW()+INTERVAL '1 hour',NULL)`, variant, expiredStage)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &slowFlowwowReadback{started: make(chan string, 1)}
	workerCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunPublisher(workerCtx, pool, publisher, "live", slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	defer func() {
		stop()
		<-done
	}()
	select {
	case stage := <-publisher.started:
		if stage != "verify" {
			t.Fatalf("Flowwow recovered in stage %q, want verify", stage)
		}
	case <-workerCtx.Done():
		t.Fatal("Flowwow readback never started")
	}
	_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at='2001-01-01' WHERE variant_id=$1 AND channel='wb'`, variant)
	if err != nil {
		t.Fatal(err)
	}
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-workerCtx.Done():
			t.Fatal("WB publication did not complete during the independent Flowwow readback")
		case <-poll.C:
			var wb, flowwow string
			err = pool.QueryRow(ctx, `SELECT wb.status,flowwow.status FROM catalog_editor_publications wb
				JOIN catalog_editor_publications flowwow USING (variant_id)
				WHERE wb.variant_id=$1 AND wb.channel='wb' AND flowwow.channel='flowwow'`, variant).Scan(&wb, &flowwow)
			if err != nil {
				t.Fatal(err)
			}
			if wb == "synced" {
				if flowwow != "processing" {
					t.Fatalf("Flowwow readback should still hold its lease: %q", flowwow)
				}
				return
			}
		}
	}
}

type slowFlowwowReadback struct {
	started chan string
}

func (p *slowFlowwowReadback) Advance(ctx context.Context, channel string, _ Request, progress Progress) (Result, error) {
	if channel == "flowwow" {
		p.started <- progress.Stage
		<-ctx.Done()
		return Result{Progress: progress}, ctx.Err()
	}
	return Result{Progress: progress, Status: "synced"}, nil
}

func TestSabyPreviewModeIsolationOnLiveDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	schema := fmt.Sprintf("saby_preview_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, e = admin.Exec(ctx, "CREATE SCHEMA "+quoted); e != nil {
		t.Fatal(e)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE")
	config, e := pgxpool.ParseConfig(dsn)
	if e != nil {
		t.Fatal(e)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e := pgxpool.NewWithConfig(ctx, config)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	_, e = pool.Exec(ctx, `CREATE TABLE product_variants(id BIGINT PRIMARY KEY,product_id BIGINT,saby_id TEXT);
CREATE TABLE catalog_editor_publications(variant_id BIGINT,channel TEXT,payload JSONB,status TEXT,execution_mode TEXT,message TEXT DEFAULT '',updated_at TIMESTAMPTZ DEFAULT NOW());
CREATE TABLE saby_nomenclature(saby_id TEXT PRIMARY KEY,code TEXT,article TEXT,barcode TEXT,name TEXT,description TEXT,price_minor BIGINT,balance INT,images TEXT[],folder_saby_id TEXT);
CREATE TABLE product_external_ids(product_id BIGINT,variant_id BIGINT,provider TEXT,id_type TEXT,external_id TEXT,source TEXT,UNIQUE(provider,id_type,external_id));
INSERT INTO product_variants VALUES(1,10,NULL),(2,20,NULL);
INSERT INTO catalog_editor_publications(variant_id,channel,payload,status,execution_mode,updated_at) VALUES
(1,'saby','{"name":"Disabled card","barcode":"2000000000001","priceMinor":10000}','prepared','disabled',NOW()-INTERVAL '1 hour'),
(2,'saby','{"name":"Mock card","barcode":"2000000000002","priceMinor":20000}','prepared','mock',NOW());`)
	if e != nil {
		t.Fatal(e)
	}
	if e = step(ctx, pool); e != nil {
		t.Fatal(e)
	}
	if e = step(ctx, pool); e != nil {
		t.Fatal(e)
	}
	var disabled, mock string
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=1`).Scan(&disabled); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT status FROM catalog_editor_publications WHERE variant_id=2`).Scan(&mock); e != nil {
		t.Fatal(e)
	}
	if disabled != "prepared" || mock != "simulated" {
		t.Fatalf("mode boundary failed: disabled=%s mock=%s", disabled, mock)
	}
	var disabledID *string
	var mockID string
	if e = pool.QueryRow(ctx, `SELECT saby_id FROM product_variants WHERE id=1`).Scan(&disabledID); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT saby_id FROM product_variants WHERE id=2`).Scan(&mockID); e != nil {
		t.Fatal(e)
	}
	var imports, links int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM saby_nomenclature`).Scan(&imports); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM product_external_ids WHERE variant_id=2 AND source='local-preview'`).Scan(&links); e != nil {
		t.Fatal(e)
	}
	if disabledID != nil || mockID != "STG-EDITOR-2000000000002" || imports != 1 || links != 1 {
		t.Fatalf("disabled card mutated canonical data or mock failed: %v/%s/%d/%d", disabledID, mockID, imports, links)
	}
}
