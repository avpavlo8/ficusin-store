package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"github.com/jackc/pgx/v5"
)

var mergeTextFields = map[string]string{"name": "name", "latinName": "latin_name", "shortDescription": "short_description", "description": "description", "careInstructions": "care_instructions", "plantKind": "plant_kind", "lightLevel": "light_level", "watering": "watering", "heightClass": "height_class", "careLevel": "care_level", "placement": "placement", "petSafety": "pet_safety", "growthHabit": "growth_habit"}

func validateMergedContent(content map[string]any) error {
	for k, v := range content {
		switch k {
		case "passport":
			raw, err := json.Marshal(v)
			if err != nil {
				return ErrInvalidInput
			}
			if _, ok := v.(map[string]any); !ok {
				return ErrInvalidInput
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			var passport catalog.PlantPassport
			if d.Decode(&passport) != nil {
				return ErrInvalidInput
			}
		case "attributes":
			if _, ok := v.(map[string]any); !ok {
				return ErrInvalidInput
			}
		case "importantWarnings":
			raw, e := json.Marshal(v)
			var warnings []string
			if e != nil || json.Unmarshal(raw, &warnings) != nil {
				return ErrInvalidInput
			}
		default:
			if _, ok := mergeTextFields[k]; !ok {
				return ErrInvalidInput
			}
			if _, ok := v.(string); !ok {
				return ErrInvalidInput
			}
		}
	}
	return nil
}

func mergeProductContent(ctx context.Context, tx pgx.Tx, id int64) (map[string]any, error) {
	var raw, attrs map[string]any
	e := tx.QueryRow(ctx, `SELECT to_jsonb(p),coalesce((SELECT jsonb_object_agg(d.code,a.value) FROM product_attribute_values a JOIN attribute_definitions d ON d.id=a.attribute_id WHERE a.product_id=p.id),'{}') FROM products p WHERE id=$1`, id).Scan(&raw, &attrs)
	if e != nil {
		return nil, e
	}
	content := map[string]any{"attributes": attrs, "passport": raw["plant_passport"], "importantWarnings": raw["important_warnings"]}
	for key, col := range mergeTextFields {
		val, _ := raw[col].(string)
		content[key] = val
	}
	return content, nil
}

// Rebase a moved size's effective values against its new parent's shared fields.
func movedContent(source, target, overrides map[string]any) map[string]any {
	result := map[string]any{}
	for k, v := range source {
		own, has := overrides[k]
		if k == "attributes" || k == "passport" {
			base, _ := target[k].(map[string]any)
			original, _ := v.(map[string]any)
			patch, _ := own.(map[string]any)
			next := map[string]any{}
			for key, val := range original {
				next[key] = val
			}
			for key, val := range patch {
				next[key] = val
			}
			diff := map[string]any{}
			for key, val := range next {
				if !reflect.DeepEqual(base[key], val) {
					diff[key] = val
				}
			}
			for key := range base {
				if _, present := next[key]; !present {
					diff[key] = nil
				}
			}
			if len(diff) > 0 {
				result[k] = diff
			}
			continue
		}
		if has {
			v = own
		}
		if !reflect.DeepEqual(v, target[k]) {
			result[k] = v
		}
	}
	return result
}

func (r *PostgresRepository) mergeCardPair(ctx context.Context, actor Actor, in PublishedMergeRequest, apply bool) (PublishedMergePreview, error) {
	out := PublishedMergePreview{Blockers: []string{}}
	if !Can(actor.Role, PermissionProductsManage) {
		return out, ErrForbidden
	}
	if len(in.SourceProductIDs) != 1 || in.TargetProductID <= 0 || in.SourceProductIDs[0] <= 0 || in.SourceProductIDs[0] == in.TargetProductID || in.SourceVariantID < 0 {
		return out, ErrInvalidInput
	}
	source, target := in.SourceProductIDs[0], in.TargetProductID
	opts := pgx.TxOptions{IsoLevel: pgx.Serializable}
	if !apply {
		opts.AccessMode = pgx.ReadOnly
	}
	tx, e := r.pool.BeginTx(ctx, opts)
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	pair, e := loadMergeProducts(ctx, tx, []int64{source, target}, apply)
	if e != nil {
		return out, e
	}
	a, b := pair[target], pair[source]
	block := func(text string) (PublishedMergePreview, error) {
		out.Blockers = append(out.Blockers, text)
		if apply {
			return out, fmt.Errorf("%w: %s", ErrInvalidInput, text)
		}
		return out, nil
	}
	if a.Status == "archived" || b.Status == "archived" {
		return block("Одна из карточек уже в архиве")
	}
	if a.Section != b.Section || !reflect.DeepEqual(a.CategoryID, b.CategoryID) {
		return block("Для объединения выберите карточки одной категории")
	}
	if !strings.EqualFold(a.Name, b.Name) || !strings.EqualFold(a.Latin, b.Latin) {
		out.IdentityWarning = fmt.Sprintf("%s (%s) ← %s (%s)", a.Name, a.Latin, b.Name, b.Latin)
	}
	out.TargetProductCode = a.Code
	out.SourceProductCodes = []string{b.Code}
	if e = tx.QueryRow(ctx, "SELECT (SELECT editor_revision::text FROM products WHERE id=$1),(SELECT editor_revision::text FROM products WHERE id=$2)", target, source).Scan(&out.TargetRevision, &out.SourceRevision); e != nil {
		return out, e
	}
	if apply && (out.TargetRevision != in.TargetRevision || out.SourceRevision != in.SourceRevision) {
		return block("Карточка изменилась. Повторите проверку")
	}
	if apply && out.IdentityWarning != "" && out.IdentityWarning != in.IdentityConfirmation {
		return block("Подтвердите различие видов")
	}
	active := map[int64][]int64{}
	rows, e := tx.Query(ctx, "SELECT product_id,id FROM product_variants WHERE product_id=ANY($1) AND archived_at IS NULL ORDER BY id", []int64{source, target})
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var parent, id int64
		if e = rows.Scan(&parent, &id); e != nil {
			rows.Close()
			return out, e
		}
		active[parent] = append(active[parent], id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	for _, p := range []*mergeProduct{a, b} {
		for i, id := range p.VariantIDs {
			if slices.Contains(active[p.ID], id) {
				out.SKUs = append(out.SKUs, p.VariantSKUs[i])
			}
		}
	}
	if len(in.ExpectedSKUs) > 0 && !sameUniqueStrings(out.SKUs, in.ExpectedSKUs) {
		return block("Состав размеров изменился. Обновите список карточек")
	}
	move := active[source]
	if len(move) == 0 {
		return block("У исходной карточки нет размеров для переноса")
	}
	if in.SourceVariantID != 0 {
		if !slices.Contains(move, in.SourceVariantID) {
			return block("Размер уже перенесён или находится в архиве")
		}
		move = []int64{in.SourceVariantID}
	}
	for _, id := range []int64{source, target} {
		if len(active[id]) == 1 {
			continue
		}
		var ambiguous bool
		if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM product_external_ids WHERE product_id=$1 AND variant_id IS NULL AND status='active')", id).Scan(&ambiguous); e != nil {
			return out, e
		}
		if ambiguous {
			return block("У карточки с несколькими размерами есть артикул без указания размера")
		}
	}
	var busy bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=ANY($1) AND status IN('prepared','queued','processing','needs_attention')) OR EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=ANY($1) AND status IN('queued','processing','needs_attention'))`, move).Scan(&busy); e != nil {
		return out, e
	}
	if busy {
		return block("Дождитесь завершения обмена выбранных размеров с площадками")
	}
	out.Ready = true
	if !apply {
		return out, nil
	}
	sourceContent, e := mergeProductContent(ctx, tx, source)
	if e != nil {
		return out, e
	}
	targetContent, e := mergeProductContent(ctx, tx, target)
	if e != nil {
		return out, e
	}
	for _, pid := range []int64{source, target} {
		if len(active[pid]) == 1 {
			// Some old single-size cards kept their only integration ID on the parent.
			if _, e = tx.Exec(ctx, `UPDATE product_variants v SET saby_id=p.saby_id FROM products p WHERE p.id=$1 AND v.id=$2 AND NULLIF(v.saby_id,'') IS NULL AND NULLIF(p.saby_id,'') IS NOT NULL AND NOT EXISTS(SELECT 1 FROM product_variants other WHERE other.id<>v.id AND other.saby_id=p.saby_id)`, pid, active[pid][0]); e != nil {
				return out, e
			}
			if _, e = tx.Exec(ctx, `UPDATE product_external_ids e SET variant_id=$2,is_primary=e.is_primary AND NOT EXISTS(SELECT 1 FROM product_external_ids scoped WHERE scoped.variant_id=$2 AND scoped.provider=e.provider AND scoped.id_type=e.id_type AND scoped.status='active' AND scoped.is_primary) WHERE e.product_id=$1 AND e.variant_id IS NULL AND e.status='active'`, pid, active[pid][0]); e != nil {
				return out, e
			}
		}
	}
	for _, v := range move {
		var own map[string]any
		if e = tx.QueryRow(ctx, "SELECT content_overrides FROM product_variants WHERE id=$1", v).Scan(&own); e != nil {
			return out, e
		}
		if _, e = tx.Exec(ctx, "UPDATE product_variants SET content_overrides=$2 WHERE id=$1", v, movedContent(sourceContent, targetContent, own)); e != nil {
			return out, e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text,sort_order,is_primary) SELECT product_id,$2,object_key,alt_text,sort_order,is_primary FROM product_media WHERE product_id=$1 AND variant_id IS NULL AND NOT EXISTS(SELECT 1 FROM product_media existing WHERE existing.variant_id=$2)`, source, v); e != nil {
			return out, e
		}
		if e = transferPublishedVariant(ctx, tx, target, source, v); e != nil {
			return out, e
		}
	}
	if len(move) == len(active[source]) {
		for _, query := range []string{
			"INSERT INTO collection_products(collection_id,product_id,sort_order) SELECT collection_id,$1,sort_order FROM collection_products WHERE product_id=$2 ON CONFLICT DO NOTHING",
			"INSERT INTO avito_listing_products(item_id,product_id) SELECT item_id,$1 FROM avito_listing_products WHERE product_id=$2 ON CONFLICT DO NOTHING",
		} {
			if _, e = tx.Exec(ctx, query, target, source); e != nil {
				return out, e
			}
		}

		if _, e = tx.Exec(ctx, `UPDATE products SET status='archived',saby_id=NULL,updated_at=now() WHERE id=$1`, source); e != nil {
			return out, e
		}
		if _, e = tx.Exec(ctx, "UPDATE product_url_aliases SET product_id=$1 WHERE product_id=$2", target, source); e != nil {
			return out, e
		}
		for _, url := range []string{b.Code, b.Slug} {
			if url != "" {
				tag, err := tx.Exec(ctx, `INSERT INTO product_url_aliases(alias,product_id) VALUES(lower($1),$2) ON CONFLICT(alias) DO UPDATE SET product_id=EXCLUDED.product_id WHERE product_url_aliases.product_id IN($2,$3)`, url, target, source)
				if err != nil {
					return out, err
				}
				if tag.RowsAffected() != 1 {
					return block("Прежний адрес уже принадлежит другой карточке")
				}
			}
		}
	} else if _, e = tx.Exec(ctx, `UPDATE products SET saby_id=NULL WHERE id=$1 AND saby_id IN(SELECT saby_id FROM product_variants WHERE id=ANY($2))`, source, move); e != nil {
		return out, e
	}
	if e = insertAudit(ctx, tx, actor, "product.published.merge", "product", fmt.Sprint(target), nil, map[string]any{"source": source, "variants": move, "identityConfirmation": in.IdentityConfirmation}); e != nil {
		return out, e
	}
	return out, tx.Commit(ctx)
}

// Both products survive. Move only records owned by this variant. The shared
// preflight rejects unscoped source media and identifiers before this point.
func transferPublishedVariant(ctx context.Context, tx pgx.Tx, target, source, variant int64) error {
	for _, stmt := range []string{
		`UPDATE products SET saby_fields=array_append(saby_fields,'stock') WHERE id=$1 AND NOT ('stock'=ANY(saby_fields)) AND EXISTS(SELECT 1 FROM products JOIN product_variants ON product_variants.product_id=products.id WHERE products.id=$2 AND product_variants.id=$3 AND 'stock'=ANY(saby_fields))`,
		`UPDATE product_variants SET product_id=$1,updated_at=NOW() WHERE product_id=$2 AND id=$3`,
		`UPDATE product_external_ids SET product_id=$1,updated_at=NOW() WHERE product_id=$2 AND variant_id=$3`,
		`UPDATE order_items SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`UPDATE product_reviews SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`INSERT INTO catalog_supplementary_media(product_id,object_key,reason,created_at)
    SELECT $1,s.object_key,s.reason,s.created_at FROM catalog_supplementary_media s
    WHERE s.product_id=$2 AND EXISTS(SELECT 1 FROM product_media m WHERE m.product_id=$2 AND m.variant_id=$3 AND m.object_key=s.object_key)
    ON CONFLICT DO NOTHING`,
		`UPDATE product_media SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`INSERT INTO catalog_editor_plans(product_id,config)
    SELECT $1,jsonb_build_object('variants',jsonb_agg(v)) FROM catalog_editor_plans,
      LATERAL jsonb_array_elements(config->'variants') v WHERE product_id=$2 AND v->>'variantId'=$3::bigint::text
    HAVING count(*)>0 ON CONFLICT(product_id) DO UPDATE SET config=jsonb_set(catalog_editor_plans.config,'{variants}',
      COALESCE(catalog_editor_plans.config->'variants','[]'::jsonb)||(EXCLUDED.config->'variants')),updated_at=NOW()`,
	} {
		if _, err := tx.Exec(ctx, stmt, target, source, variant); err != nil {
			return err
		}
	}
	return removeEditorPlanVariant(ctx, tx, source, variant)
}
func removeEditorPlanVariant(ctx context.Context, tx pgx.Tx, source, variant int64) error {
	_, err := tx.Exec(ctx, `UPDATE catalog_editor_plans SET config=jsonb_set(config,'{variants}',COALESCE(
   (SELECT jsonb_agg(v ORDER BY n) FROM jsonb_array_elements(config->'variants') WITH ORDINALITY AS rows(v,n)
    WHERE v->>'variantId' IS DISTINCT FROM $2::bigint::text),'[]'::jsonb)),updated_at=NOW() WHERE product_id=$1`, source, variant)
	return err
}
