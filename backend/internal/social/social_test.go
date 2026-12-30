package social

import (
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
	"time"
)

func TestPlan(t *testing.T) {
	url := os.Getenv("SOCIAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires isolated database")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if name := pool.Config().ConnConfig.Database; name != "ficusin_test" && name != "ficusin_ci" {
		t.Fatal("isolated database required")
	}
	s := Store{pool}
	in := Input{Title: "Антуриум", Brief: "Снять листья", Action: "save", Platform: "VK", PublishAt: time.Now().Add(time.Hour)}
	if err = s.Write(ctx, 1, in); err != nil {
		t.Fatal(err)
	}
	data, err := s.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Input
	if err = json.Unmarshal(data["plan"], &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%s %v", data["plan"], err)
	}
	in.ID = rows[0].ID
	in.Revision = 1
	defer pool.Exec(ctx, "DELETE FROM social_briefs WHERE id=$1", in.ID)
	in.Action = "queue"
	if err = s.Write(ctx, 1, in); err != ErrConflict {
		t.Fatal("offline queue", err)
	}
	in.Action = "save"
	if err = s.Write(ctx, 1, in); err != nil {
		t.Fatal(err)
	}
	if err = s.Write(ctx, 1, in); err != ErrConflict {
		t.Fatal("stale edit", err)
	}
	in.Revision++
	in.Action = "cancel"
	if err = s.Write(ctx, 1, in); err != nil {
		t.Fatal(err)
	}
}
