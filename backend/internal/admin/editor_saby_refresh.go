package admin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

type editorCodeLookup interface {
	LookupEditorSabyCode(context.Context, string) (ce.SabyMetadata, string, error)
}

type editorSabyHit struct {
	ce.SabyMetadata
	name string
}

// A retired size can retain its original Saby ID and code after disappearing
// from the mirror. Preserve the binding without publishing to that identity.
// New codes, active matches and ambiguous bindings still take the normal path.
func preserveRetiredSabyLinks(ctx context.Context, tx pgx.Tx, productID int64, plan *EditorPlan) (*EditorPlan, error) {
	if plan == nil || !slices.ContainsFunc(plan.Variants, func(v EditorVariantPlan) bool {
		return !v.Flowwow.PublicationPaused && (v.Flowwow.Enabled || v.Flowwow.Mode == "link" || v.Flowwow.Article != nil && *v.Flowwow.Article != "")
	}) {
		return plan, nil
	}
	var ids []int64
	var codes []string
	for _, v := range plan.Variants {
		code := strings.TrimSpace(v.Saby.ExistingCode)
		if v.VariantID > 0 && v.Saby.Mode == "link" && code != "" && len([]rune(code)) <= 100 {
			ids = append(ids, v.VariantID)
			codes = append(codes, code)
		}
	}
	if len(ids) == 0 {
		return plan, nil
	}
	rows, err := tx.Query(ctx, `SELECT v.id,c.code FROM unnest($2::bigint[],$3::text[]) c(id,code)
 JOIN product_variants v ON v.id=c.id AND v.product_id=$1
 WHERE v.archived_at IS NULL AND coalesce(v.saby_id,'')<>''
 AND (SELECT count(*)=1 AND bool_and(lower(e.external_id)=lower(c.code))
      FROM product_external_ids e WHERE e.product_id=$1 AND e.variant_id=v.id
      AND e.provider='saby' AND e.status='active' AND e.id_type='code')
 AND NOT EXISTS(SELECT 1 FROM saby_nomenclature n WHERE n.missing_since IS NULL
      AND (n.saby_id=v.saby_id OR lower(n.code)=lower(c.code) OR v.saby_id=ANY(n.external_ids)))`, productID, ids, codes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := *plan
	next.Variants = slices.Clone(plan.Variants)
	for rows.Next() {
		var id int64
		var code string
		if err := rows.Scan(&id, &code); err != nil {
			return nil, err
		}
		for i, v := range next.Variants {
			if v.VariantID == id && v.Saby.Mode == "link" && strings.TrimSpace(v.Saby.ExistingCode) == code {
				next.Variants[i].retiredSabyLink = true
			}
		}
	}
	return &next, rows.Err()
}

// Run only after replay, authorization and revision checks. Release the product
// lock before using the network, then re-enter those checks with the same save ID.
func (r *PostgresRepository) refreshEditorCodes(ctx context.Context, tx pgx.Tx, plan *EditorPlan) ([]editorSabyHit, error) {
	lookup, ok := r.editorSabyMetadata.(editorCodeLookup)
	if plan == nil || !ok || r.editorPublicationMode != "live" || !r.editorSabyMetadata.Configured() {
		return nil, nil
	}
	var codes []string
	for _, v := range plan.Variants {
		code := strings.TrimSpace(v.Saby.ExistingCode)
		if !v.retiredSabyLink && v.Saby.Mode == "link" && code != "" && len([]rune(code)) <= 100 {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT upper(c) FROM unnest($1::text[]) c
 WHERE NOT EXISTS(SELECT 1 FROM saby_nomenclature WHERE lower(code)=lower(c) AND missing_since IS NULL) ORDER BY 1`, codes)
	if err != nil {
		return nil, err
	}
	missing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(missing) == 0 {
		return nil, err
	}
	if err = tx.Rollback(ctx); err != nil {
		return nil, err
	}
	read, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var hits []editorSabyHit
	for _, code := range missing {
		m, name, e := lookup.LookupEditorSabyCode(read, code)
		if errors.Is(e, ce.ErrAmbiguousSabyCode) {
			return nil, editorInvalid("saby_code_ambiguous", "В СБИС найдено несколько товаров с этим кодом. Проверьте связь.")
		}
		if e != nil {
			return nil, editorInvalid("saby_refresh_failed", "Не удалось обновить справочник СБИС. Повторите сохранение через минуту.")
		}
		if m.ID == "" {
			return nil, editorInvalid("saby_code_missing", "В СБИС нет товара с кодом "+code+". Проверьте код в настройках варианта.")
		}
		if m.UUID == "" || !strings.EqualFold(m.Code, code) {
			return nil, editorInvalid("saby_identity_changed", "СБИС не подтвердил код товара. Проверьте связь.")
		}
		hits = append(hits, editorSabyHit{m, name})
	}
	return hits, nil
}

// Only identity fields are refreshed. A point search is not an inventory
// snapshot and must never mark other rows missing or renew stock freshness.
func applyEditorCodes(ctx context.Context, tx pgx.Tx, hits []editorSabyHit) error {
	for _, h := range hits {
		tag, err := tx.Exec(ctx, `INSERT INTO saby_nomenclature AS n(saby_id,code,name,external_ids)
 VALUES($1,$2,$3,ARRAY[$4::text]) ON CONFLICT(saby_id) DO UPDATE SET
 code=excluded.code,name=excluded.name,missing_since=NULL,
 external_ids=CASE WHEN $4=ANY(n.external_ids) THEN n.external_ids ELSE array_append(n.external_ids,$4) END
 WHERE NOT EXISTS(SELECT 1 FROM unnest(n.external_ids) a WHERE a~*'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' AND lower(a)<>lower($4))`, h.ID, h.Code, h.name, h.UUID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return editorInvalid("saby_identity_changed", "Идентификаторы товара в СБИС изменились. Проверьте связь.")
		}
	}
	return nil
}
