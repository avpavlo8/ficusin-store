package integration

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"os"
	"testing"
)

func TestMarketLegacyQueue(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires PostgreSQL")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["search_path"] = "pg_temp"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE products AS SELECT 1 id,'published'::text status;
 CREATE TEMP TABLE product_variants AS SELECT 1 id,1 product_id,'45'::text saby_id,1 is_active,NULL::timestamp archived_at;
 CREATE TEMP TABLE saby_nomenclature AS SELECT '45'::text saby_id,NULL::timestamp missing_since;
 CREATE TEMP TABLE variant_bundle_parts(bundle_id int);
 CREATE TEMP TABLE catalog_editor_remote_links AS SELECT 1 variant_id,'ozon'::text channel,'live'::text execution_mode,
 '909'::text remote_id,'pot'::text offer_id,'721'::text sku,'legacy'::text saby_match_state,0 saby_match_attempts,now() saby_match_after,NULL::timestamp saby_match_imported,NULL::text saby_match_target;
 CREATE TEMP TABLE catalog_editor_publications AS SELECT 1 variant_id,'ozon'::text channel,'live'::text execution_mode,'synced'::text status,
 ''::text message,NULL::jsonb pending_payload,'{"ids":{"productId":"909","offerId":"pot"}}'::jsonb progress;`)
	if err != nil {
		t.Fatal(err)
	}
	// Only a content revision of this very same offer can coexist with stock repair.
	for _, tc := range []struct {
		extra string
		want  bool
	}{
		{`{}`, true}, {`{"existingId":"other"}`, false}, {`{"channel":{"replaceLink":true}}`, false},
		{`{"variantId":2}`, false}, {`{"channel":{"publicationPaused":true}}`, false}, {`{"price":{}}`, false},
	} {
		_, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',message='Ozon не подтвердил изменения (характеристика №8475). Повторной отправки не было.',
  progress='{"stage":"ozon-current-plan-read","ids":{"productId":"909","offerId":"pot","sku":"721"}}',
  pending_payload='{"action":"update","productId":1,"variantId":1,"existingId":"pot"}'::jsonb||$1::jsonb`, tc.extra)
		if err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 `+marketReady+`)`).Scan(&ok); err != nil || ok != tc.want {
			t.Fatalf("payload=%s ready=%v err=%v", tc.extra, ok, err)
		}
	}
	if _, err = pool.Exec(ctx, `UPDATE catalog_editor_publications SET status='synced',pending_payload=NULL`); err != nil {
		t.Fatal(err)
	}
	c, writes := marketFixture(t, "ozon", false, 45, false)
	if err = c.runMarketLink(ctx, pool, slog.Default(), nil); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, `SELECT saby_match_state FROM catalog_editor_remote_links`).Scan(&state); err != nil || state != "submitted" || len(*writes) != 2 {
		t.Fatalf("state=%s writes=%v error=%v", state, *writes, err)
	}
}
