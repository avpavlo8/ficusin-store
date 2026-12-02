package migrate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestLegacyEditorFenceLocalDatabase(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var name string
	if err := db.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "ficusin_local_publisher_test" {
		t.Fatal("isolated database required", err)
	}
	schema := fmt.Sprintf("editor_fence_%d", time.Now().UnixNano())
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err error, code string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("want SQLSTATE %s, got %v", code, err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	exec("SET search_path TO " + schema)
	exec(`CREATE TABLE products(id bigint PRIMARY KEY, editor_revision bigint NOT NULL, status text NOT NULL);
		INSERT INTO products VALUES(1,10,'published');
		CREATE TABLE schema_migrations(name text PRIMARY KEY);
		CREATE TABLE catalog_editor_commits(save_id uuid PRIMARY KEY, product_id bigint, actor_id bigint, command_digest bytea, commit_result jsonb);
		CREATE TABLE catalog_editor_sync_jobs(save_id uuid UNIQUE DEFAULT gen_random_uuid(), product_id bigint DEFAULT 1, actor_id bigint DEFAULT 1, actor_role text,
		  prepared boolean NOT NULL DEFAULT false, packaging_only boolean NOT NULL DEFAULT false, site_save_started_at timestamptz, site_saved_at timestamptz,
		  queued_at timestamptz, command_digest bytea, commit_result jsonb)`)
	const migration = "20261204_z_editor_legacy_write_fence.sql"
	read := func(directory string) string {
		t.Helper()
		sql, err := os.ReadFile("../../../timeweb/" + directory + "/" + migration)
		if err != nil {
			t.Fatal(err)
		}
		return string(sql)
	}
	forward := read("migrations")
	writer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close(ctx)
	if _, err := writer.Exec(ctx, "SET search_path TO "+schema+"; BEGIN; INSERT INTO catalog_editor_sync_jobs(queued_at,command_digest,commit_result) VALUES(now(),'x','{}')"); err != nil {
		t.Fatal(err)
	}
	exec("SET lock_timeout='200ms'")
	_, err = db.Exec(ctx, forward)
	expect(err, "55P03")
	if _, err := writer.Exec(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, forward)
	expect(err, "55000")
	exec("UPDATE catalog_editor_sync_jobs SET prepared=true; INSERT INTO catalog_editor_sync_jobs(site_save_started_at) VALUES(now())")
	_, err = db.Exec(ctx, forward)
	expect(err, "55000")
	exec("UPDATE catalog_editor_sync_jobs SET site_save_started_at=NULL; INSERT INTO catalog_editor_sync_jobs(packaging_only,queued_at) VALUES(true,now())")
	exec(forward)
	exec("INSERT INTO schema_migrations VALUES('" + migration + "')")
	// Both an atomic legacy save and enqueue of an earlier gallery reservation
	// are rejected; an idempotent no-op replay is still permitted.
	if _, err := writer.Exec(ctx, `BEGIN; UPDATE products SET status='draft'; INSERT INTO catalog_editor_sync_jobs(queued_at) VALUES(now()); COMMIT`); err == nil {
		t.Fatal("old save committed")
	} else {
		expect(err, "55000")
	}
	if _, err := writer.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, "UPDATE catalog_editor_sync_jobs SET queued_at=now() WHERE queued_at IS NULL")
	expect(err, "55000")
	_, err = db.Exec(ctx, "INSERT INTO catalog_editor_sync_jobs(site_save_started_at) VALUES(now())")
	expect(err, "55000")
	exec(`INSERT INTO catalog_editor_sync_jobs(save_id,queued_at) SELECT save_id,now() FROM catalog_editor_sync_jobs WHERE prepared ON CONFLICT(save_id) DO NOTHING;
		INSERT INTO catalog_editor_sync_jobs(packaging_only,queued_at) VALUES(true,now());
		UPDATE catalog_editor_sync_jobs SET prepared=true WHERE packaging_only`)
	var ok bool
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*)=1 FROM catalog_editor_commits) AND (SELECT status='published' FROM products)`).Scan(&ok); err != nil || !ok {
		t.Fatal("receipt missing or partial write", err)
	}
	exec(read("rollback"))
	exec("INSERT INTO catalog_editor_sync_jobs(queued_at) VALUES(now())")
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_sync_jobs WHERE prepared AND actor_role='system' AND site_saved_at IS NOT NULL AND queued_at IS NULL) AND NOT EXISTS(SELECT 1 FROM schema_migrations)`).Scan(&ok); err != nil || !ok {
		t.Fatal("rollback failed to refresh draft revision or rearm migration", err)
	}
	_, err = db.Exec(ctx, forward)
	expect(err, "55000")
	exec("UPDATE catalog_editor_sync_jobs SET prepared=true WHERE queued_at IS NOT NULL")
	exec(forward)
}
