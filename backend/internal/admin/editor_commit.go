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
	"strconv"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var ErrEditorSaveIDReused = errors.New("повторный запрос с изменёнными данными")

type EditorPhotoRef struct {
	ExternalURL string `json:"externalUrl,omitempty"`
	MediaID     int64  `json:"mediaId,omitempty"`
	Primary     bool   `json:"primary,omitempty"`
	Source      string `json:"source,omitempty"`
	Upload      string `json:"upload,omitempty"`
}
type EditorGallery struct {
	VariantID int64            `json:"variantId"`
	Before    []int64          `json:"before"`
	Photos    []EditorPhotoRef `json:"photos"`
}
type EditorCommit struct {
	Bundles          map[int64]*VariantBundle `json:"bundles,omitempty"`
	PreserveManualWB []int64                  `json:"preserveManualWB,omitempty"`
	PriceApproval    string                   `json:"priceApproval,omitempty"`
	SaveID           string                   `json:"saveId"`
	Base             *int64                   `json:"baseRevision"`
	Product          ProductUpdate            `json:"product"`
	Galleries        []EditorGallery          `json:"galleries"`
	Remove           []int64                  `json:"remove"`
	Collections      map[int64]bool           `json:"collections"`
	Config           *EditorPlan              `json:"config"`
}
type EditorCommitResult struct {
	Product    Product         `json:"product"`
	SaveID     string          `json:"saveId"`
	VariantIDs map[int64]int64 `json:"variantIds"`
	Warnings   []string        `json:"warnings,omitempty"`
	Archived   []int64         `json:"archived"`
}

func (r *PostgresRepository) BeginEditorUpload(ctx context.Context, actor Actor, productID int64, token, card, large string) (bool, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return false, ErrForbidden
	}
	var ready bool
	err := r.pool.QueryRow(ctx, `INSERT INTO catalog_editor_uploads(product_id,actor_id,token,card_url,large_url)
 SELECT id,$2,$3,$4,$5 FROM products WHERE id=$1 AND status<>'archived'
 ON CONFLICT(product_id,actor_id,token) DO UPDATE SET created_at=NOW() RETURNING ready`, productID, actor.CustomerID, token, card, large).Scan(&ready)
	return ready, err
}

// Keep marketplace-only uploads for future publication retries without inserting
// them into the storefront gallery. The caller also saves the plan in this transaction.
func retainMarketplaceGalleryUploads(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, urls []string) error {
	if len(urls) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE catalog_editor_uploads SET published=true
 WHERE product_id=$1 AND actor_id=$2 AND ready AND NOT published AND large_url=ANY($3::text[])`, productID, actor.CustomerID, urls)
	return err
}

func (r *PostgresRepository) CompleteEditorUpload(ctx context.Context, actor Actor, id int64, token string) error {
	var found int64
	return r.pool.QueryRow(ctx, `UPDATE catalog_editor_uploads SET ready=true WHERE product_id=$1 AND actor_id=$2 AND token=$3 RETURNING product_id`, id, actor.CustomerID, token).Scan(&found)
}

func (r *PostgresRepository) ReadEditorReceipt(ctx context.Context, actor Actor, id int64, saveID string) (EditorCommitResult, error) {
	var result EditorCommitResult
	var key pgtype.UUID
	if key.Scan(saveID) != nil || !key.Valid {
		return result, ErrInvalidInput
	}
	if !Can(actor.Role, PermissionProductsEdit) {
		return result, ErrForbidden
	}
	err := r.pool.QueryRow(ctx, "SELECT commit_result FROM catalog_editor_commits WHERE product_id=$1 AND actor_id=$2 AND save_id=$3", id, actor.CustomerID, key).Scan(&result)
	return result, err
}

func (r *PostgresRepository) CommitEditor(ctx context.Context, actor Actor, id int64, in EditorCommit) (EditorCommitResult, error) {
	return r.commitEditorWithCodes(ctx, actor, id, in, nil)
}

func (r *PostgresRepository) commitEditorWithCodes(ctx context.Context, actor Actor, id int64, in EditorCommit, hits []editorSabyHit) (EditorCommitResult, error) {
	var result EditorCommitResult
	if in.Config != nil && !Can(actor.Role, PermissionProductsManage) {
		return result, ErrForbidden
	}
	var save pgtype.UUID
	switch {
	case in.Base == nil:
		return result, editorInvalid("base_revision_missing", "Не указана версия карточки. Скопируйте правки и откройте товар заново.")
	case save.Scan(in.SaveID) != nil || !save.Valid || save.Bytes == [16]byte{}:
		return result, editorInvalid("save_id_invalid", "Некорректный код сохранения. Скопируйте правки и откройте товар заново.")
	case len(in.Galleries) > 101:
		return result, editorInvalid("gallery_limit", "Можно сохранить не более 101 галереи.")
	case len(in.Remove) > 100:
		return result, editorInvalid("removal_limit", "За один раз можно удалить не более 100 вариантов.")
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
	var revision int64
	if err = tx.QueryRow(ctx, `SELECT status,editor_revision FROM products WHERE id=$1 FOR UPDATE`, id).Scan(&status, &revision); err != nil {
		return result, err
	}
	var old []byte
	var owned bool
	err = tx.QueryRow(ctx, `SELECT product_id=$1 AND actor_id=$2,command_digest,commit_result FROM catalog_editor_commits WHERE save_id=$3`, id, actor.CustomerID, save).Scan(&owned, &old, &raw)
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
	if revision != *in.Base {
		return result, ErrEditorConflict
	}
	original := in
	in, err = workingEditorCommit(ctx, tx, id, in)
	if err != nil {
		return result, err
	}
	if err = ValidateProductUpdate(actor, in.Product); err != nil {
		return result, editorStage("product_validation", err)
	}
	in.Config, err = preserveRetiredSabyLinks(ctx, tx, id, in.Config)
	if err != nil {
		return result, err
	}
	if hits == nil {
		fresh, e := r.refreshEditorCodes(ctx, tx, in.Config)
		if e != nil {
			return EditorCommitResult{}, e
		}
		if len(fresh) > 0 {
			return r.commitEditorWithCodes(ctx, actor, id, original, fresh)
		}
	} else if err = applyEditorCodes(ctx, tx, hits); err != nil {
		return EditorCommitResult{}, err
	}
	confirmedPrices, err := r.confirmedEditorPrices(ctx, tx, actor, id, revision, in)
	if err != nil {
		return result, editorStage("price_confirmation", err)
	}
	result = EditorCommitResult{SaveID: in.SaveID, VariantIDs: map[int64]int64{}}
	if err = updateProductTx(ctx, tx, actor, id, in.Product, result.VariantIDs); err != nil {
		return result, editorStage("product_update", err)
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
		if g.VariantID != 0 && variant <= 0 {
			return result, galleryInvalid(g.VariantID, 0, "gallery_unresolved", "не найден вариант для фотографий")
		}
		if seen[variant] {
			return result, galleryInvalid(variant, 0, "gallery_duplicate", "галерея передана дважды")
		}
		seen[variant] = true
		var variantOrder *[]EditorOrderedPhoto
		var selectedCovers map[string]string
		if in.Config != nil {
			for _, row := range in.Config.Variants {
				if resolve(row.VariantID) == variant {
					variantOrder, selectedCovers = row.PhotoOrder, row.PhotoCovers
					break
				}
			}
		}
		for i, photo := range g.Photos {
			if photo.ExternalURL == "" {
				continue
			}
			sharedCover := variant == 0 && photo.Primary && Can(actor.Role, PermissionProductsManage)
			variantPhoto := variant != 0 && variantOrder != nil && slices.Contains(*variantOrder, EditorOrderedPhoto{URL: photo.ExternalURL})
			if photo.MediaID != 0 || photo.Upload != "" || photo.Source != "" || (!sharedCover && !variantPhoto) {
				return result, galleryInvalid(variant, i+1, "photo_import", "подтвердите импорт фотографии на сайт для выбранного размера")
			}
		}
		remove, err := applyEditorGallery(ctx, tx, actor, id, variant, g)
		if err != nil {
			return result, editorStage("gallery", err)
		}
		deletes = append(deletes, remove...)
		// An explicitly emptied size must not pick up its common gallery again
		// while excluding the selected marketplace covers later in this commit.
		if variant != 0 && len(g.Photos) == 0 && (selectedCovers != nil || len(g.Before) > 0) {
			_, err := tx.Exec(ctx, `UPDATE product_variants SET site_gallery_explicit=true WHERE id=$2 AND product_id=$1 AND NOT site_gallery_explicit`, id, variant)
			if err != nil {
				return result, err
			}
		}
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
	for _, n := range slices.Sorted(maps.Keys(in.Bundles)) {
		if !Can(actor.Role, PermissionProductsManage) {
			return result, ErrForbidden
		}
		if err = saveVariantBundle(ctx, tx, id, resolve(n), in.Bundles[n]); err != nil {
			return result, editorStage("bundle", err)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(in.Collections)) {
		if err = setMembershipTx(ctx, tx, actor, id, n, in.Collections[n]); err != nil {
			return result, editorStage("collection", err)
		}
	}

	if in.Config != nil {
		plan := *in.Config
		plan.Variants = slices.Clone(plan.Variants)
		in.Config = &plan
		for i := range in.Config.Variants {
			item := &in.Config.Variants[i]
			item.VariantID = resolve(item.VariantID)
			for _, price := range confirmedPrices {
				if price.VariantID == item.VariantID && price.WBRecovery != nil && price.Target == "" {
					item.WBPrice = strconv.FormatFloat(float64(price.Amount)/100, 'f', 2, 64)
					base, discount := procurement.WildberriesPriceFields(price.Amount, price.Compare)
					item.wbInitialPrice = &catalogeditor.WBInitialPrice{BaseRubles: base, Discount: discount}
				}
			}
			var sku string
			if err = tx.QueryRow(ctx, `SELECT sku FROM product_variants WHERE id=$1 AND product_id=$2 AND archived_at IS NULL`, item.VariantID, id).Scan(&sku); err != nil {
				if !errors.Is(err, pgx.ErrNoRows) {
					return result, err
				}
				return result, editorInvalid(fmt.Sprintf("marketplace_variant_missing variant_id=%d", item.VariantID), fmt.Sprintf("Вариант №%d из настроек площадок недоступен для этого товара.", item.VariantID))
			}
			for _, ch := range []*EditorChannel{&item.Marketplace.WB, &item.Marketplace.Ozon} {
				if ch.Enabled && ch.Mode == "create" && (ch.Article == nil || *ch.Article == "") {
					ch.Article = &sku
				}
			}
		}
	}
	if result.Warnings, err = r.enqueueEditorSaveSync(ctx, tx, actor, id, in.Config); err != nil {
		return result, editorStage("marketplace_sync", err)
	}
	// Preview precedes the variant and channel edits. Respect the final policy
	// without rolling back site content or the independent Saby publication.
	for _, f := range confirmedPrices {
		if f.Automatic && !f.DeferredRead && !f.UnavailableWB {
			var enabled bool
			if err = tx.QueryRow(ctx, "SELECT marketplace_price_auto_enabled($1,$2)", f.VariantID, f.Channel).Scan(&enabled); err != nil {
				return result, err
			}
			if !enabled {
				result.Warnings = append(result.Warnings, sellerPriceChannelName(f.Channel)+": автообновление цены отключено для варианта. Цена не отправлена.")
				continue
			}
		}
		if err = r.queueEditorPrices(ctx, tx, actor, id, []frozenSellerPrice{f}); err != nil {
			return result, editorStage("price_queue", err)
		}
	}
	// Recalculate after changes to packaging, marketplace links or automatic mode too.
	if _, err = tx.Exec(ctx, `UPDATE marketplace_price_checks SET due_at='-infinity' WHERE variant_id IN (SELECT id FROM product_variants WHERE product_id=$1 AND archived_at IS NULL)`, id); err != nil {
		return result, err
	}
	if err = r.queueSavedSabyPrices(ctx, tx, actor, id); err != nil {
		return result, err
	}
	if err = r.retryEditorPrices(ctx, tx, id); err != nil {
		return result, err
	}
	items, err := listEditorProductsFrom(ctx, tx, id, r.editorPublicationMode)
	if err != nil {
		return result, err
	}
	if len(items) != 1 {
		return result, pgx.ErrNoRows
	}
	result.Product = items[0]
	if _, err = tx.Exec(ctx, "INSERT INTO catalog_editor_commits(save_id, product_id, actor_id, command_digest,commit_result) VALUES ($1,$2,$3,$4,$5)", save, id, actor.CustomerID, digest[:], result); err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func applyEditorGallery(ctx context.Context, tx pgx.Tx, actor Actor, product, variant int64, g EditorGallery) ([]int64, error) {
	if len(g.Photos) > 500 {
		return nil, galleryInvalid(variant, 0, "photo_limit", "допускается до 500 фотографий")
	}
	if variant != 0 {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_variants WHERE product_id=$1 AND id=$2)`, product, variant).Scan(&owned); err != nil {
			return nil, err
		}
		if !owned {
			return nil, galleryInvalid(variant, 0, "gallery_variant_missing", "вариант не принадлежит этому товару")
		}
	}
	rows, err := tx.Query(ctx, `SELECT id,is_primary<>0 FROM product_media WHERE product_id=$1 AND variant_id IS NOT DISTINCT FROM NULLIF($2::bigint,0) ORDER BY sort_order,id FOR UPDATE`, product, variant)
	if err != nil {
		return nil, err
	}
	type galleryRow struct {
		ID      int64
		Primary bool
	}
	existing, err := pgx.CollectRows(rows, pgx.RowToStructByPos[galleryRow])
	var before []int64
	var previousCover, cover int64
	for _, row := range existing {
		before = append(before, row.ID)
		if row.Primary {
			previousCover = row.ID
		}
	}
	if err != nil {
		return nil, err
	}
	// A stale local media ID can survive an import which reuses the same
	// image. Reconcile only the disappeared ID and the exact durable URL.
	if len(before) != len(g.Before) {
		return nil, ErrEditorConflict
	}
	remapped := map[int64]int64{}
	for i, old := range g.Before {
		if old == before[i] {
			continue
		}
		var source string
		for _, ref := range g.Photos {
			if ref.MediaID == old {
				source = ref.Source
				break
			}
		}
		if source == "" {
			return nil, ErrEditorConflict
		}
		var found bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_media pm
   LEFT JOIN media_mirror m ON m.source_url=pm.object_key WHERE pm.id=$2 AND pm.product_id=$1
   AND $3 IN(pm.object_key,m.large_url,m.card_url)) AND NOT EXISTS(SELECT 1 FROM product_media WHERE product_id=$1 AND id=$4)`, product, before[i], source, old).Scan(&found)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, ErrEditorConflict
		}
		remapped[old] = before[i]
	}
	keep := map[int64]bool{}
	copied := map[int64]int64{}
	order := make([]int64, 0, len(g.Photos))
	for i, photo := range g.Photos {
		n := photo.MediaID
		if actual, ok := remapped[n]; ok {
			n = actual
		}
		if photo.ExternalURL == "" && ((n > 0) == (photo.Upload != "") || n < 0) {
			return nil, galleryInvalid(variant, i+1, "photo_reference", "неверная ссылка на загрузку, добавьте фото заново")
		}
		switch {
		case photo.ExternalURL != "":
			if err = validateEditorPhotoURLs([]string{photo.ExternalURL}); err != nil {
				return nil, err
			}
			err = tx.QueryRow(ctx, `SELECT pm.id FROM product_media pm LEFT JOIN media_mirror m ON m.source_url=pm.object_key
				WHERE pm.product_id=$1 AND pm.variant_id IS NOT DISTINCT FROM NULLIF($2::bigint,0) AND $3 IN (pm.object_key,m.large_url) ORDER BY pm.id LIMIT 1`, product, variant, photo.ExternalURL).Scan(&n)
			if errors.Is(err, pgx.ErrNoRows) {
				err = tx.QueryRow(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text) SELECT id,NULLIF($2::bigint,0),$3,name FROM products WHERE id=$1 RETURNING id`, product, variant, photo.ExternalURL).Scan(&n)
			}
		case photo.Upload != "":
			var card, large string
			if err = tx.QueryRow(ctx, `UPDATE catalog_editor_uploads SET published=true WHERE product_id=$1 AND actor_id=$2 AND token=$3 AND ready RETURNING card_url,large_url`, product, actor.CustomerID, photo.Upload).Scan(&card, &large); err != nil {
				if !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
				return nil, galleryInvalid(variant, i+1, "upload_unavailable", "загрузка недоступна, загрузите фото повторно")
			}
			source := "upload://" + photo.Upload
			_, err = tx.Exec(ctx, `INSERT INTO media_mirror(source_url,card_url,large_url,attempts,failure,mirrored_at,checked_at) VALUES($1,$2,$3,0,'',NOW(),NOW()) ON CONFLICT(source_url) DO NOTHING`, source, card, large)
			if err != nil {
				return nil, err
			}
			err = tx.QueryRow(ctx, `SELECT id FROM product_media WHERE product_id=$1 AND variant_id IS NOT DISTINCT FROM NULLIF($2::bigint,0) AND object_key=$3 ORDER BY sort_order,id LIMIT 1`, product, variant, source).Scan(&n)
			if errors.Is(err, pgx.ErrNoRows) {
				err = tx.QueryRow(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text) SELECT id,NULLIF($2::bigint,0),$3,name FROM products WHERE id=$1 RETURNING id`, product, variant, source).Scan(&n)
			}
		case !slices.Contains(before, n):
			var sourceID int64
			err = tx.QueryRow(ctx, `SELECT id FROM product_media WHERE product_id=$1 AND id=$2`, product, n).Scan(&sourceID)
			if errors.Is(err, pgx.ErrNoRows) && photo.Source != "" {
				// Only consider identities that are actually present on this product. A single
				// object may legitimately be shared by multiple variants.
				err = tx.QueryRow(ctx, `SELECT (array_agg(pm.id ORDER BY (pm.variant_id IS NOT DISTINCT FROM NULLIF($3::bigint,0)) DESC,pm.id))[1]
     FROM product_media pm LEFT JOIN media_mirror m ON m.source_url=pm.object_key
     WHERE pm.product_id=$1 AND $2 IN(pm.object_key,m.large_url,m.card_url)
     HAVING count(DISTINCT pm.object_key)=1`, product, photo.Source, variant).Scan(&sourceID)
			}
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrEditorConflict
			}
			if err != nil {
				return nil, err
			}
			n = sourceID
			// A repeated reference from another gallery must reuse the local copy.
			if localID, ok := copied[sourceID]; ok {
				n = localID
			} else if !slices.Contains(before, n) {
				err = tx.QueryRow(ctx, `INSERT INTO product_media(product_id,variant_id,object_key,alt_text) SELECT product_id,NULLIF($2::bigint,0),object_key,alt_text FROM product_media WHERE product_id=$1 AND id=$3 RETURNING id`, product, variant, n).Scan(&n)
				if err == nil {
					copied[sourceID] = n
				}
			}
		}
		if err != nil {
			return nil, err
		}
		// Resolve every reference before deduplicating. A later occurrence
		// may carry the cover flag even when the first one did not.
		if photo.Primary {
			if cover != 0 && cover != n {
				return nil, galleryInvalid(variant, i+1, "cover_duplicate", "уже выбрана другая обложка, оставьте одну")
			}
			cover = n
		}
		if !keep[n] {
			keep[n] = true
			order = append(order, n)
		}
	}
	if cover == 0 && keep[previousCover] {
		cover = previousCover
	}
	if cover == 0 && len(order) > 0 {
		cover = order[0]
	}
	_, err = tx.Exec(ctx, `UPDATE product_media m SET sort_order=i.pos-1,is_primary=(m.id=$2)::int FROM unnest($1::bigint[]) WITH ORDINALITY i(id,pos) WHERE m.id=i.id`, order, cover)
	if err != nil {
		return nil, err
	}
	deleted := slices.DeleteFunc(before, func(id int64) bool { return keep[id] })
	return deleted, insertAudit(ctx, tx, actor, "editor.gallery", "product", fmt.Sprint(product), g.Before, order)
}
