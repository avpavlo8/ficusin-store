package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type EditorPhotoRef struct {
	MediaID int64  `json:"mediaId,omitempty"`
	Upload  string `json:"upload,omitempty"`
}
type EditorGallery struct {
	VariantID int64            `json:"variantId"`
	Before    []int64          `json:"before"`
	Photos    []EditorPhotoRef `json:"photos"`
}
type EditorCommit struct {
	SaveID      string          `json:"saveId"`
	Base        *string         `json:"baseSaveId"`
	Product     ProductUpdate   `json:"product"`
	Galleries   []EditorGallery `json:"galleries"`
	Remove      []int64         `json:"remove"`
	Collections map[int64]bool  `json:"collections"`
	Config      *EditorPlan     `json:"config"`
}
type EditorCommitResult struct {
	Product    Product         `json:"product"`
	SaveID     string          `json:"saveId"`
	VariantIDs map[int64]int64 `json:"variantIds"`
	Archived   []int64         `json:"archived"`
}

func (r *PostgresRepository) StageEditorUpload(ctx context.Context, actor Actor, productID int64, token, card, large string) error {
	if !Can(actor.Role, PermissionProductsEdit) {
		return ErrForbidden
	}
	var found int64
	err := r.pool.QueryRow(ctx, `INSERT INTO catalog_editor_uploads(product_id,actor_id,token,card_url,large_url) SELECT id,$2,$3,$4,$5 FROM products WHERE id=$1 AND status<>'archived' RETURNING product_id`, productID, actor.CustomerID, token, card, large).Scan(&found)
	return err
}

func (r *PostgresRepository) CommitEditor(ctx context.Context, actor Actor, id int64, in EditorCommit) (EditorCommitResult, error) {
	var result EditorCommitResult
	if err := ValidateProductUpdate(actor, in.Product); err != nil {
		return result, err
	}
	if in.Config != nil && !Can(actor.Role, PermissionProductsManage) {
		return result, ErrForbidden
	}
	var save pgtype.UUID
	if in.Base == nil || save.Scan(in.SaveID) != nil || !save.Valid || save.Bytes == [16]byte{} || len(in.Galleries) > 101 || len(in.Remove) > 100 {
		return result, ErrInvalidInput
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return result, err
	}
	digest := sha256.Sum256(raw)
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	var status string
	if err = tx.QueryRow(ctx, `SELECT status FROM products WHERE id=$1 FOR UPDATE`, id).Scan(&status); err != nil {
		return result, err
	}
	var old []byte
	var owned bool
	err = tx.QueryRow(ctx, `SELECT product_id=$1 AND actor_id=$2,command_digest,commit_result FROM catalog_editor_sync_jobs WHERE save_id=$3`, id, actor.CustomerID, save).Scan(&owned, &old, &raw)
	if err == nil {
		if !owned || !bytes.Equal(old, digest[:]) {
			return result, ErrEditorSaveIDReused
		}
		err = json.Unmarshal(raw, &result)
		return result, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	if status == "archived" {
		return result, pgx.ErrNoRows
	}
	var current string
	var busy bool
	err = tx.QueryRow(ctx, "SELECT COALESCE((SELECT save_id::text FROM ("+latestEditorSiteSave+") rev),''), EXISTS(SELECT 1 FROM catalog_editor_sync_jobs WHERE product_id=$1 AND site_save_started_at>NOW()-INTERVAL '10 minutes') OR EXISTS(SELECT 1 FROM editor_field_repairs repair JOIN product_variants v ON v.id=repair.variant_id WHERE v.product_id=$1 AND repair.outcome='sending' AND repair.created_at>now()-interval '2 minutes')", id).Scan(&current, &busy)
	if err != nil {
		return result, err
	}
	if current != *in.Base {
		return result, ErrEditorSiteSaveChanged
	}
	if busy {
		return result, ErrEditorSiteSaveBusy
	}
	galleryChanged := len(in.Galleries) > 0 || len(in.Remove) > 0
	if galleryChanged {
		err = captureSyncGallery(ctx, tx, actor, id, save)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role) VALUES($1,$2,$3,$4)`, id, save, actor.CustomerID, actor.Role)
	}
	if err != nil {
		return result, err
	}
	result = EditorCommitResult{SaveID: in.SaveID, VariantIDs: map[int64]int64{}}
	if err = updateProductTx(ctx, tx, actor, id, in.Product, result.VariantIDs); err != nil {
		return result, err
	}
	resolve := func(n int64) int64 {
		if n < 0 {
			return result.VariantIDs[n]
		}
		return n
	}
	seen := map[int64]bool{}
	var deletes []int64
	for _, g := range in.Galleries {
		variant := resolve(g.VariantID)
		if (g.VariantID != 0 && variant <= 0) || seen[variant] {
			return result, ErrInvalidInput
		}
		seen[variant] = true
		remove, err := applyEditorGallery(ctx, tx, actor, id, variant, g)
		if err != nil {
			return result, err
		}
		deletes = append(deletes, remove...)
	}
	if len(deletes) > 0 {
		if !Can(actor.Role, PermissionProductsManage) {
			return result, ErrForbidden
		}
		if _, err = tx.Exec(ctx, `DELETE FROM product_media WHERE product_id=$1 AND id=ANY($2)`, id, deletes); err != nil {
			return result, err
		}
	}
	if len(in.Remove) > 0 {
		edits := make([]VariantEdit, 0, len(in.Remove))
		for _, n := range in.Remove {
			edits = append(edits, VariantEdit{ID: n, Remove: true})
		}
		patch := ProductUpdate{Variants: edits}
		if err = ValidateProductUpdate(actor, patch); err != nil {
			return result, err
		}
		if err = updateProductTx(ctx, tx, actor, id, patch, nil); err != nil {
			return result, err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM product_variants WHERE product_id=$1 AND id=ANY($2) AND archived_at IS NOT NULL ORDER BY id`, id, in.Remove)
		if err != nil {
			return result, err
		}
		result.Archived, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return result, err
		}
	}
	for _, n := range slices.Sorted(maps.Keys(in.Collections)) {
		if err = setMembershipTx(ctx, tx, actor, id, n, in.Collections[n]); err != nil {
			return result, err
		}
	}
	var config []byte
	if in.Config != nil {
		plan := *in.Config
		plan.Variants = slices.Clone(plan.Variants)
		in.Config = &plan
		for i := range in.Config.Variants {
			item := &in.Config.Variants[i]
			item.VariantID = resolve(item.VariantID)
			var sku string
			if err = tx.QueryRow(ctx, `SELECT sku FROM product_variants WHERE id=$1 AND product_id=$2 AND archived_at IS NULL`, item.VariantID, id).Scan(&sku); err != nil {
				return result, ErrInvalidInput
			}
			for _, ch := range []*EditorChannel{&item.Marketplace.WB, &item.Marketplace.Ozon} {
				if ch.Enabled && ch.Mode == "create" && (ch.Article == nil || *ch.Article == "") {
					ch.Article = &sku
				}
			}
		}
		if ValidateEditorPlan(*in.Config, false) != nil {
			return result, ErrInvalidInput
		}
		config, err = json.Marshal(in.Config)
		if err != nil {
			return result, err
		}
	}
	changes := map[int64][]string{}
	for _, v := range in.Product.Variants {
		for _, key := range []string{"height_cm", "pot_diameter_cm"} {
			if _, ok := v.Attributes[key]; ok && v.ID > 0 {
				changes[v.ID] = append(changes[v.ID], key)
			}
		}
	}
	// The worker coalesces pending revisions for each product. Preserve settings
	// and changed measurements when a subsequent save only edits site content.
	_, err = tx.Exec(ctx, `WITH pending AS (
   SELECT config,measurement_changes,queued_at,id FROM catalog_editor_sync_jobs
   WHERE product_id=$6 AND NOT prepared AND NOT packaging_only AND queued_at IS NOT NULL
 ), codes AS (
   SELECT item.key, jsonb_agg(DISTINCT value.code) values
   FROM (SELECT measurement_changes FROM pending UNION ALL SELECT $4::jsonb) changes
   CROSS JOIN LATERAL jsonb_each(changes.measurement_changes) item
   CROSS JOIN LATERAL jsonb_array_elements_text(item.value) value(code) GROUP BY item.key
 )
 UPDATE catalog_editor_sync_jobs SET
   config=COALESCE($2::jsonb,(SELECT config FROM pending WHERE config IS NOT NULL
     AND NOT COALESCE((config->>'flowwowOnly')::boolean,false) ORDER BY queued_at DESC,id DESC LIMIT 1)),
   gallery_changed=$3,measurement_changes=COALESCE((SELECT jsonb_object_agg(key,values) FROM codes),'{}'::jsonb),
   queued_at=clock_timestamp(),site_saved_at=clock_timestamp(),command_digest=$5 WHERE save_id=$1`,
		save, config, galleryChanged, changes, digest[:], id)
	if err != nil {
		return result, err
	}
	items, err := listProductsFrom(ctx, tx, &id, r.editorPublicationMode)
	if err != nil {
		return result, err
	}
	if len(items) != 1 {
		return result, pgx.ErrNoRows
	}
	result.Product = items[0]
	if _, err = tx.Exec(ctx, "UPDATE catalog_editor_sync_jobs SET commit_result=$2 WHERE save_id=$1", save, result); err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func applyEditorGallery(ctx context.Context, tx pgx.Tx, actor Actor, product, variant int64, g EditorGallery) ([]int64, error) {
	if len(g.Photos) > 500 {
		return nil, ErrInvalidInput
	}
	if variant != 0 {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_variants WHERE product_id=$1 AND id=$2)`, product, variant).Scan(&owned); err != nil {
			return nil, err
		}
		if !owned {
			return nil, ErrInvalidInput
		}
	}
	rows, err := tx.Query(ctx, `SELECT id FROM product_media WHERE product_id=$1 AND variant_id IS NOT DISTINCT FROM NULLIF($2::bigint,0) ORDER BY is_primary DESC,sort_order,id FOR UPDATE`, product, variant)
	if err != nil {
		return nil, err
	}
	before, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if !slices.Equal(before, g.Before) {
		return nil, ErrMediaOrderChanged
	}
	keep := map[int64]bool{}
	order := make([]int64, 0, len(g.Photos))
	for _, photo := range g.Photos {
		n := photo.MediaID
		if (n > 0) == (photo.Upload != "") || n < 0 {
			return nil, ErrInvalidInput
		}
		switch {
		case photo.Upload != "":
			var card, large string
			if err = tx.QueryRow(ctx, `UPDATE catalog_editor_uploads SET published=true WHERE product_id=$1 AND actor_id=$2 AND token=$3 RETURNING card_url,large_url`, product, actor.CustomerID, photo.Upload).Scan(&card, &large); err != nil {
				return nil, fmt.Errorf("%w: загрузите фото повторно", ErrInvalidInput)
			}
			source := "upload://" + photo.Upload
			_, err = tx.Exec(ctx, `INSERT INTO media_mirror(source_url,card_url,large_url,attempts,failure,mirrored_at,checked_at) VALUES($1,$2,$3,0,'',NOW(),NOW()) ON CONFLICT(source_url) DO NOTHING`, source, card, large)
			if err != nil {
				return nil, err
			}
			err = tx.QueryRow(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text) SELECT id,NULLIF($2::bigint,0),$3,name FROM products WHERE id=$1 RETURNING id`, product, variant, source).Scan(&n)
		case !slices.Contains(before, n):
			err = tx.QueryRow(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text) SELECT product_id,NULLIF($2::bigint,0),object_key,alt_text FROM product_media WHERE product_id=$1 AND id=$3 RETURNING id`, product, variant, n).Scan(&n)
		}
		if err != nil {
			return nil, err
		}
		if keep[n] {
			return nil, ErrInvalidInput
		}
		keep[n] = true
		order = append(order, n)
	}
	_, err = tx.Exec(ctx, `UPDATE product_media m SET sort_order=i.pos-1,is_primary=(i.pos=1)::int FROM unnest($1::bigint[]) WITH ORDINALITY i(id,pos) WHERE m.id=i.id`, order)
	if err != nil {
		return nil, err
	}
	deleted := slices.DeleteFunc(before, func(id int64) bool { return keep[id] })
	return deleted, insertAudit(ctx, tx, actor, "editor.gallery", "product", fmt.Sprint(product), g.Before, order)
}
