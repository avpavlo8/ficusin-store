package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEditorWorkersCannotCreateSameSellerArticleForTwoVariants(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local publisher database")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var db string
	if err = pool.QueryRow(ctx, "select current_database()").Scan(&db); err != nil {
		t.Fatal(err)
	}
	if db != "ficusin_local_publisher_test" && db != "ficusin_season_local" {
		t.Skip("requires isolated local publisher database")
	}
	for _, ch := range []string{"ozon", "wb"} {
		t.Run(ch, func(t *testing.T) {
			article := fmt.Sprintf("article-race-%d", time.Now().UnixNano())
			var product int64
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(pool.QueryRow(ctx, "insert into products(name,slug) values($1,$1) returning id", article).Scan(&product))
			defer func() {
				for _, q := range []string{"delete from catalog_editor_publications where variant_id in(select id from product_variants where product_id=$1)", "delete from catalog_editor_remote_links where variant_id in(select id from product_variants where product_id=$1)", "delete from products where id=$1"} {
					if _, e := pool.Exec(context.Background(), q, product); e != nil {
						t.Error(e)
					}
				}
			}()
			for i := 0; i < 2; i++ {
				var id int64
				must(pool.QueryRow(ctx, "insert into product_variants(product_id,label) values($1,$2) returning id", product, fmt.Sprint(i)).Scan(&id))
				body, e := json.Marshal(ce.Request{Action: "create", ProductID: product, VariantID: id, Channel: ce.Channel{Article: &article, Mode: "create"}})
				must(e)
				_, e = pool.Exec(ctx, `insert into catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,payload,progress,next_attempt_at)
       values($1,$2,'mock',$3,'queued',$4,'{"stage":"create"}',now()-interval '2 days')`, id, ch, article, body)
				must(e)
			}
			sent := make(chan int64, 2)
			release := make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			var writes atomic.Int32
			remote := editorPublisherFunc(func(c context.Context, _ string, r ce.Request, p ce.Progress) (ce.Result, error) {
				writes.Add(1)
				sent <- r.VariantID
				select {
				case <-release:
				case <-c.Done():
					return ce.Result{}, c.Err()
				}
				return ce.Result{Status: "created", Progress: ce.Progress{IDs: ce.RemoteIDs{OfferID: article, ProductID: "race-" + article}}}, nil
			})
			done := make(chan error, 2)
			go func() { done <- ce.PublicationStep(ctx, pool, remote, "mock") }()
			var first int64
			select {
			case first = <-sent:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() { done <- ce.PublicationStep(ctx, pool, remote, "mock") }()
			select {
			case id := <-sent:
				t.Fatalf("two workers sent the same article for variants %d and %d", first, id)
			case err := <-done:
				must(err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var status, msg string
			must(pool.QueryRow(ctx, `select status,message from catalog_editor_publications p join product_variants v on v.id=p.variant_id
       where v.product_id=$1 and v.id<>$2`, product, first).Scan(&status, &msg))
			if status != "failed" || !strings.Contains(msg, "другим вариантом") || writes.Load() != 1 {
				t.Fatalf("writes=%d second=%s %s", writes.Load(), status, msg)
			}
			// The vendor might already expose the new card before the create
			// response arrives. A read-only link on a second variant cannot take it.
			const other = " WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=$1 AND id<>$2)"
			_, e := pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='queued',progress='{}',
				payload=jsonb_set(payload,'{channel,mode}','"link"')`+other, product, first)
			must(e)
			read := editorPublisherFunc(func(_ context.Context, _ string, _ ce.Request, _ ce.Progress) (ce.Result, error) {
				return ce.Result{Status: "linked", Progress: ce.Progress{IDs: ce.RemoteIDs{OfferID: article, ProductID: "race-" + article}}}, nil
			})
			must(ce.PublicationStep(ctx, pool, read, "mock"))
			must(pool.QueryRow(ctx, "SELECT status FROM catalog_editor_publications"+other, product, first).Scan(&status))
			if status != "failed" {
				t.Fatalf("another variant stole an in-flight create: %s", status)
			}
			close(release)
			must(<-done)
			// Retry after the first worker confirmed its link must still be read-only.
			_, err := pool.Exec(ctx, `update catalog_editor_publications set status='queued',progress='{"stage":"create"}',payload=jsonb_set(payload,'{channel,mode}','"create"'),next_attempt_at=now() where variant_id in(select id from product_variants where product_id=$1 and id<>$2)`, product, first)
			must(err)
			must(ce.PublicationStep(ctx, pool, remote, "mock"))
			if writes.Load() != 1 {
				t.Fatal("retry sent a duplicate after ownership was confirmed")
			}
		})
	}
}

func TestEditorConfirmedArticleUsesSelectedRemoteIDInReceipt(t *testing.T) {
	for _, ch := range []string{"wb", "ozon"} {
		article := "same-offer"
		r := ce.Request{Action: "link", Channel: ce.Channel{Mode: "link", Article: &article}}
		fingerprint := func(id string) string {
			if ch == "ozon" {
				id = "id:" + id
			}
			r.Channel.ExistingID = id
			body, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			return editorPublicationFingerprint(ch, body)
		}
		first := fingerprint("53")
		if first != fingerprint("53") || first == fingerprint("67") {
			t.Errorf("%s reused a receipt for a different card", ch)
		}
	}
}
