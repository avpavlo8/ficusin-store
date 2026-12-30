package social

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ Pool *pgxpool.Pool }
type Input struct {
	ID        int64     `json:"id"`
	Revision  int       `json:"revision"`
	Action    string    `json:"action"`
	Title     string    `json:"title"`
	Brief     string    `json:"brief"`
	Draft     string    `json:"draft"`
	Platform  string    `json:"platform"`
	PublishAt time.Time `json:"publishAt"`
	SKU       string    `json:"sku"`
}

var ErrConflict = errors.New("Обновите план и проверьте статус бота, версию задания, время и товар")
var ErrInput = errors.New("Проверьте название, задание, площадку и дату")

func (s Store) Read(ctx context.Context) (map[string]json.RawMessage, error) {
	var plan, products, service, tasks json.RawMessage
	var hasBot bool
	err := s.Pool.QueryRow(ctx, `
 SELECT (SELECT coalesce(jsonb_agg(to_jsonb(b)-'actor' ORDER BY publish_at,id),'[]') FROM social_briefs b WHERE status<>'cancelled'),
 (SELECT coalesce(jsonb_agg(to_jsonb(c) ORDER BY arrival NULLS LAST,name,label),'[]') FROM social_catalog c),
 (SELECT jsonb_build_object('online', seen_at>now()-interval '2 minutes','channels',channels,'seen',seen_at) FROM social_service),
 to_regclass('public.content_bot_state') IS NOT NULL`).Scan(&plan, &products, &service, &hasBot)
	if err != nil {
		return nil, err
	}
	tasks = json.RawMessage("[]")
	if hasBot {
		err = s.Pool.QueryRow(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object('id',t.key,'title',t.value->>'title','platform',t.value->>'platform','status',t.value->>'status','date',t.value->>'publishAt') ORDER BY t.value->>'createdAt' DESC),'[]')
 FROM content_bot_state b CROSS JOIN LATERAL jsonb_each(b.value->'tasks') t WHERE b.key='main'`).Scan(&tasks)
		if err != nil {
			return nil, err
		}
	}
	return map[string]json.RawMessage{"plan": plan, "products": products, "service": service, "tasks": tasks}, nil
}

func (s Store) Write(ctx context.Context, actor int64, in Input) error {
	if in.Action == "queue" || in.Action == "cancel" {
		query := `UPDATE social_briefs SET status='cancelled',actor=$3,changed_at=now(),revision=revision+1 WHERE id=$1 AND revision=$2 AND status IN ('draft','queued')`
		if in.Action == "queue" {
			query = `UPDATE social_briefs b SET status='queued',actor=$3,changed_at=now(),revision=revision+1
 WHERE id=$1 AND revision=$2 AND status='draft' AND publish_at>now()
 AND EXISTS(SELECT 1 FROM social_service WHERE seen_at>now()-interval '2 minutes' AND channels->>lower(b.platform)='true')
 AND (sku='' OR EXISTS(SELECT 1 FROM social_catalog c WHERE c.sku=b.sku AND (c.stock>0 OR c.arrival IS NOT NULL) AND to_jsonb(c)=b.product))`
		}
		tag, err := s.Pool.Exec(ctx, query, in.ID, in.Revision, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Brief = strings.TrimSpace(in.Brief)
	if in.Action != "save" || in.Title == "" || in.Brief == "" || len([]rune(in.Title)) > 150 || len([]rune(in.Brief)) > 2000 || len([]rune(in.Draft)) > 4000 || in.PublishAt.IsZero() {
		return ErrInput
	}
	switch in.Platform {
	case "Telegram", "VK", "Instagram", "MAX":
	default:
		return ErrInput
	}
	var product json.RawMessage
	if in.SKU != "" {
		err := s.Pool.QueryRow(ctx, "SELECT to_jsonb(c) FROM social_catalog c WHERE sku=$1", in.SKU).Scan(&product)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
	}
	args := []any{actor, in.Title, in.Brief, in.Draft, in.Platform, in.PublishAt, in.SKU, product}
	q := `INSERT INTO social_briefs(actor,title,brief,draft,platform,publish_at,sku,product) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`
	if in.ID != 0 {
		q = `UPDATE social_briefs SET actor=$1,title=$2,brief=$3,draft=$4,platform=$5,publish_at=$6,sku=$7,product=$8,revision=revision+1,changed_at=now() WHERE id=$9 AND revision=$10 AND status='draft'`
		args = append(args, in.ID, in.Revision)
	}
	tag, err := s.Pool.Exec(ctx, q, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
