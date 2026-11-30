package flowwow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
)

var (
	ErrAttachInvalid     = errors.New("не удалось проверить пару для привязки")
	ErrAttachConflict    = errors.New("вариант, карточка или артикул уже участвует в другом обмене Flowwow")
	ErrAttachUnavailable = errors.New("привязка Flowwow пока недоступна")
)

type AttachInput struct {
	VariantID   int64   `json:"variantId"`
	RemoteID    int64   `json:"remoteId"`
	ExpectedSKU *string `json:"expectedSku,omitempty"`
}

type AttachResult struct {
	VariantID     int64  `json:"variantId"`
	RemoteID      int64  `json:"remoteId"`
	OfferID       string `json:"offerId"`
	ExecutionMode string `json:"executionMode"`
}

type attachSeller interface {
	ReadAttachCard(context.Context, int64) (*integration.FlowwowProduct, error)
	AssignAttachOffer(context.Context, int64, string) error
}

// Attach records a confirmed association with an existing seller card. The
// only remote write is assigning the site SKU when the card has no offer ID.
func (s *Service) Attach(ctx context.Context, actorID int64, actorRole string, in AttachInput) (AttachResult, error) {
	return s.attach(ctx, actorID, actorRole, in, s.Client)
}

func (s *Service) attach(ctx context.Context, actorID int64, actorRole string, in AttachInput, seller attachSeller) (AttachResult, error) {
	out := AttachResult{VariantID: in.VariantID, RemoteID: in.RemoteID, ExecutionMode: s.Mode}
	if in.VariantID <= 0 || in.RemoteID <= 0 || in.ExpectedSKU != nil && *in.ExpectedSKU == "" {
		return out, ErrAttachInvalid
	}
	if (s.Mode != "live" && s.Mode != "mock") || !s.Configured() {
		return out, ErrAttachUnavailable
	}
	if err := s.checkShop(ctx); err != nil {
		return out, fmt.Errorf("%w: %v", ErrAttachUnavailable, err)
	}
	remote, err := readAttachCard(ctx, seller, in.RemoteID)
	if err != nil {
		return out, err
	}
	// Keep the remote pair reserved across a timeout or an interrupted request.
	// A retry reads the remote state before deciding whether to assign it again.
	if err = s.claimAttach(ctx, &out, in.ExpectedSKU, remote.OfferID); err != nil {
		return out, err
	}
	if err = s.finishAttach(ctx, actorID, actorRole, out, in.ExpectedSKU, seller); err != nil {
		return out, err
	}
	return out, nil
}

func readAttachCard(ctx context.Context, seller attachSeller, id int64) (*integration.FlowwowProduct, error) {
	remote, err := seller.ReadAttachCard(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAttachUnavailable, err)
	}
	if remote == nil || remote.ProductID != id || remote.IsArchived || remote.Type != 1 || remote.SubCategoryID <= 0 {
		return nil, fmt.Errorf("%w: выберите обычную карточку из текущего каталога Flowwow", ErrAttachInvalid)
	}
	return remote, nil
}

// Lock in the same product → variant → publication order as editor saves.
func lockAttachVariant(ctx context.Context, tx pgx.Tx, variantID int64, expectedSKU *string) (ce.Request, error) {
	req := ce.Request{VariantID: variantID, Action: "link"}
	err := tx.QueryRow(ctx, `SELECT product_id FROM product_variants WHERE id=$1`, variantID).Scan(&req.ProductID)
	if err == nil {
		err = tx.QueryRow(ctx, `SELECT name,description FROM products WHERE id=$1 AND status<>'archived' FOR UPDATE`, req.ProductID).Scan(&req.Name, &req.Description)
	}
	if err == nil {
		err = tx.QueryRow(ctx, `SELECT sku,base_price_minor FROM product_variants WHERE id=$1 AND product_id=$2 AND archived_at IS NULL FOR UPDATE`, variantID, req.ProductID).Scan(&req.SKU, &req.PriceMinor)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = fmt.Errorf("%w: вариант не найден или находится в архиве", ErrAttachInvalid)
	}
	if err == nil && expectedSKU != nil && req.SKU != *expectedSKU {
		err = fmt.Errorf("%w: артикул варианта сайта изменился или указан другой вариант", ErrAttachInvalid)
	}
	return req, err
}

func checkAttachLink(ctx context.Context, tx pgx.Tx, out AttachResult) (bool, error) {
	var remote, offer string
	err := tx.QueryRow(ctx, `SELECT remote_id,offer_id FROM catalog_editor_remote_links
 WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2`, out.VariantID, out.ExecutionMode).Scan(&remote, &offer)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err == nil && (remote != strconv.FormatInt(out.RemoteID, 10) || offer != out.OfferID) {
		err = ErrAttachConflict
	}
	return err == nil, err
}

func checkAttachPublications(ctx context.Context, tx pgx.Tx, out AttachResult) error {
	var mode, status string
	var progress ce.Progress
	var pending bool
	err := tx.QueryRow(ctx, `SELECT execution_mode,status,progress,pending_payload IS NOT NULL FROM catalog_editor_publications
 WHERE variant_id=$1 AND channel='flowwow' FOR UPDATE`, out.VariantID).Scan(&mode, &status, &progress, &pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil && (pending || progress.Ambiguous || progress.CreateAttempted || progress.IDs.ProductID != "" ||
		mode != "disabled" && (status == "prepared" || status == "queued" || status == "processing" || status == "needs_attention")) {
		return ErrAttachConflict
	}
	var occupied bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM catalog_editor_remote_links WHERE channel='flowwow' AND execution_mode=$1
 AND variant_id<>$2 AND (remote_id=$3 OR offer_id=$4)
 ) OR EXISTS (
 SELECT 1 FROM catalog_editor_publications p WHERE p.channel='flowwow' AND p.execution_mode=$1
 AND p.variant_id<>$2 AND (p.status IN ('prepared','queued','processing','needs_attention') OR p.progress->>'ambiguous'='true')
 AND EXISTS(SELECT 1 FROM (VALUES (p.payload), (p.pending_payload)) AS jobs(payload)
 WHERE jobs.payload->'channel'->>'existingId'=$3 OR jobs.payload->>'existingId' IN ($3,$4)
 OR COALESCE(jobs.payload->'channel'->>'article',jobs.payload->>'sku')=$4)
 )`, out.ExecutionMode, out.VariantID, strconv.FormatInt(out.RemoteID, 10), out.OfferID).Scan(&occupied)
	if err == nil && occupied {
		err = ErrAttachConflict
	}
	return err
}

func (s *Service) claimAttach(ctx context.Context, out *AttachResult, expectedSKU *string, remoteOffer string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize new claims with Flowwow jobs submitted by the editor.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('flowwow-attach:'||$1,0))`, out.ExecutionMode); err != nil {
		return err
	}
	req, err := lockAttachVariant(ctx, tx, out.VariantID, expectedSKU)
	if err != nil {
		return err
	}
	out.OfferID = remoteOffer
	if remoteOffer == "" {
		out.OfferID = strings.TrimSpace(req.SKU)
	}
	if out.OfferID == "" || len(out.OfferID) > 50 || out.OfferID != strings.TrimSpace(out.OfferID) {
		return fmt.Errorf("%w: проверьте артикул товара", ErrAttachInvalid)
	}
	if linked, err := checkAttachLink(ctx, tx, *out); linked || err != nil {
		return err
	}
	if err = checkAttachPublications(ctx, tx, *out); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO flowwow_attach_claims(variant_id,execution_mode,remote_id,offer_id)
 VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, out.VariantID, out.ExecutionMode, out.RemoteID, out.OfferID)
	if err != nil {
		return err
	}
	if err = verifyAttachClaim(ctx, tx, *out); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func verifyAttachClaim(ctx context.Context, tx pgx.Tx, out AttachResult) error {
	var claimed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flowwow_attach_claims
 WHERE variant_id=$1 AND execution_mode=$2 AND remote_id=$3 AND offer_id=$4)`, out.VariantID, out.ExecutionMode, out.RemoteID, out.OfferID).Scan(&claimed)
	if err == nil && !claimed {
		err = ErrAttachConflict
	}
	return err
}

func (s *Service) finishAttach(ctx context.Context, actorID int64, actorRole string, out AttachResult, expectedSKU *string, seller attachSeller) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	req, err := lockAttachVariant(ctx, tx, out.VariantID, expectedSKU)
	if err != nil {
		return err
	}
	if linked, err := checkAttachLink(ctx, tx, out); linked || err != nil {
		return err
	}
	if err = verifyAttachClaim(ctx, tx, out); err != nil {
		return err
	}
	if err = checkAttachPublications(ctx, tx, out); err != nil {
		return err
	}
	remote, err := readAttachCard(ctx, seller, out.RemoteID)
	if err != nil {
		return err
	}
	if remote.OfferID == "" {
		assignErr := seller.AssignAttachOffer(ctx, out.RemoteID, out.OfferID)
		remote, err = readAttachCard(ctx, seller, out.RemoteID)
		if err != nil {
			return err
		}
		if assignErr != nil && remote.OfferID == "" {
			var rejected *integration.FlowwowValidationError
			if errors.As(assignErr, &rejected) {
				// The provider rejected the assignment and still has no offer.
				// Release the claim so a corrected pairing can be submitted.
				if _, err = tx.Exec(ctx, `DELETE FROM flowwow_attach_claims WHERE variant_id=$1 AND execution_mode=$2`, out.VariantID, out.ExecutionMode); err != nil {
					return err
				}
				if err = tx.Commit(ctx); err != nil {
					return err
				}
				return fmt.Errorf("%w: %s", ErrAttachConflict, rejected.Message)
			}
			return fmt.Errorf("%w: артикул не подтверждён, повторите привязку той же пары", ErrAttachUnavailable)
		}
	}
	if remote.OfferID == "" {
		return fmt.Errorf("%w: артикул не подтверждён, повторите привязку той же пары", ErrAttachUnavailable)
	}
	if remote.OfferID != out.OfferID {
		return ErrAttachConflict
	}
	if err = saveAttachment(ctx, tx, actorID, actorRole, req, out, remote.SubCategoryID, s.Client.ShopID()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func saveAttachment(ctx context.Context, tx pgx.Tx, actorID int64, actorRole string, req ce.Request, out AttachResult, categoryID int64, shopID string) error {
	remoteID := strconv.FormatInt(out.RemoteID, 10)
	req.Channel = ce.Channel{Mode: "link", ExistingID: remoteID, Article: &out.OfferID, Category: ce.Category{ID: strconv.FormatInt(categoryID, 10)}}
	var err error
	if req.Images, err = attachmentGallery(ctx, tx, req.ProductID, req.VariantID); err != nil {
		return err
	}
	payload, _ := json.Marshal(req)
	checksum := sha256.Sum256(payload)
	progress, _ := json.Marshal(ce.Progress{Stage: "done", IDs: ce.RemoteIDs{ProductID: remoteID, OfferID: out.OfferID},
		SitePhotos: &ce.SitePhotoBaseline{Before: req.Images, Unmanaged: req.Images}})
	channel, _ := json.Marshal(req.Channel)
	link, err := tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,preserve_price)
 VALUES($1,'flowwow',$2,$3,$4,TRUE) ON CONFLICT DO NOTHING`, out.VariantID, out.ExecutionMode, remoteID, out.OfferID)
	if err != nil {
		return err
	}
	if link.RowsAffected() != 1 {
		return ErrAttachConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,payload,progress,status,message)
 VALUES($1,'flowwow',$2,$3,$4,$5,'linked','Связана существующая карточка Flowwow')
 ON CONFLICT(variant_id,channel) DO UPDATE SET execution_mode=EXCLUDED.execution_mode,fingerprint=EXCLUDED.fingerprint,
 payload=EXCLUDED.payload,progress=EXCLUDED.progress,status=EXCLUDED.status,message=EXCLUDED.message,
 pending_payload=NULL,pending_fingerprint=NULL,attempts=0,lease_until=NULL,updated_at=NOW()`,
		out.VariantID, out.ExecutionMode, hex.EncodeToString(checksum[:]), payload, progress)
	if err != nil {
		return err
	}
	// Keep the other channels' editable settings, including variants with no
	// saved plan yet. Only the Flowwow settings for this variant are written.
	_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config)
 VALUES($1,jsonb_build_object('variants',jsonb_build_array(jsonb_build_object('variantId',$2::bigint,'flowwow',$3::jsonb))))
 ON CONFLICT(product_id) DO UPDATE SET updated_at=NOW(),config=jsonb_set(catalog_editor_plans.config,'{variants}',
 COALESCE((SELECT jsonb_agg(CASE WHEN entry->>'variantId'=$2::TEXT THEN jsonb_set(entry,'{flowwow}',$3) ELSE entry END ORDER BY ordinal)
 FROM jsonb_array_elements(catalog_editor_plans.config->'variants') WITH ORDINALITY AS variants(entry,ordinal)),'[]'::jsonb) ||
 CASE WHEN EXISTS(SELECT 1 FROM jsonb_array_elements(catalog_editor_plans.config->'variants') entry WHERE entry->>'variantId'=$2::TEXT)
 THEN '[]'::jsonb ELSE EXCLUDED.config->'variants' END)`, req.ProductID, out.VariantID, channel)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO admin_audit_log(actor_customer_id,actor_role,action,entity_type,entity_id,after_data)
 VALUES($1,$2,'flowwow.link','variant',$3,jsonb_build_object('remoteId',$4::bigint,'offerId',$5::text,'shopId',$6::text,'executionMode',$7::text))`,
		actorID, actorRole, strconv.FormatInt(out.VariantID, 10), out.RemoteID, out.OfferID, shopID, out.ExecutionMode)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM flowwow_attach_claims WHERE variant_id=$1 AND execution_mode=$2`, out.VariantID, out.ExecutionMode)
	return err
}

func attachmentGallery(ctx context.Context, tx pgx.Tx, productID, variantID int64) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT COALESCE(m.large_url,p.object_key) FROM product_media p
 LEFT JOIN media_mirror m ON m.source_url=p.object_key WHERE p.product_id=$1 AND (p.variant_id IS NULL OR p.variant_id=$2)
 ORDER BY (p.variant_id IS NULL AND p.is_primary<>0) DESC,p.is_primary DESC,p.sort_order,p.id`, productID, variantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var image string
		if err := rows.Scan(&image); err != nil {
			return nil, err
		}
		parsed, err := url.Parse(image)
		if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || seen[image] {
			continue
		}
		path := strings.ToLower(parsed.Path)
		if strings.HasSuffix(path, ".mp4") || strings.HasSuffix(path, ".mov") || strings.HasSuffix(path, ".webm") || strings.HasSuffix(path, ".m3u8") {
			continue
		}
		seen[image] = true
		images = append(images, image)
	}
	return images, rows.Err()
}
