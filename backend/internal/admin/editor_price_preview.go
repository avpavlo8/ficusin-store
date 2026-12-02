package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

type sellerPriceReader interface {
	ReadSellerPrice(context.Context, string, string, string) (ce.SellerPrice, error)
}

func (r *PostgresRepository) WithEditorPriceReader(reader sellerPriceReader) {
	r.editorPriceReader = reader
}

type RetailPriceChange struct {
	ExcludedChannels []string       `json:"excludedChannels,omitempty"`
	Attributes       map[string]any `json:"attributes,omitempty"`
	VariantID        int64          `json:"variantId"`
	SitePriceMinor   int64          `json:"sitePriceMinor"`
}
type EditorPriceLine struct {
	VariantID     int64  `json:"variantId"`
	Channel       string `json:"channel"`
	PreviousMinor int64  `json:"previousMinor"`
	NextMinor     int64  `json:"nextMinor"`
}
type EditorPricePreview struct {
	Fingerprint string            `json:"fingerprint"`
	Prices      []EditorPriceLine `json:"prices"`
	Warnings    []string          `json:"warnings,omitempty"`
}
type frozenSellerPrice struct {
	EditorPriceLine
	Retail          int64
	Target, Offer   string
	Amount, Compare int64
	Shop            string
	Category        int64
}

func retailTargets(ctx context.Context, tx pgx.Tx, pid int64, changes []RetailPriceChange, mode string) ([]frozenSellerPrice, error) {
	rows := []frozenSellerPrice{}
	if len(changes) == 0 {
		return rows, nil
	}
	var saved EditorPlan
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT config FROM catalog_editor_plans WHERE product_id=$1),'{}'::jsonb)`, pid).Scan(&saved); err != nil {
		return nil, err
	}
	plans := map[int64]EditorVariantPlan{}
	for _, variant := range saved.Variants {
		plans[variant.VariantID] = variant
	}
	seen := map[int64]bool{}
	for _, v := range changes {
		if v.VariantID <= 0 {
			return nil, ErrInvalidInput
		}
		var archived bool
		var site int64
		var scope string
		err := tx.QueryRow(ctx, "SELECT base_price_minor,marketplace_scope,archived_at IS NOT NULL FROM product_variants WHERE product_id=$1 AND id=$2", pid, v.VariantID).Scan(&site, &scope, &archived)
		if err != nil {
			return nil, err
		}
		if archived {
			continue
		}
		if v.SitePriceMinor < 0 || v.SitePriceMinor > 100000000000 || seen[v.VariantID] {
			return nil, ErrInvalidInput
		}
		for key, val := range v.Attributes {
			switch key {
			case "package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm":
				if val != nil && val != "" {
					if err := validatePackageMeasurement(key, val); err != nil {
						return nil, err
					}
				}
			default:
				return nil, ErrInvalidInput
			}
		}
		seen[v.VariantID] = true
		if site == v.SitePriceMinor {
			continue
		}
		links, err := editorLinkedChannels(ctx, tx, v.VariantID, mode)
		if err != nil {
			return nil, err
		}
		for _, channel := range []string{"wb", "ozon", "flowwow"} {
			target := links[channel]
			skip := plans[v.VariantID].PublicationPaused(channel)
			if v.ExcludedChannels != nil {
				skip = slices.Contains(v.ExcludedChannels, channel)
			}
			if skip || target == "!ambiguous" || target == "" || scope == "site_only" && channel != "flowwow" {
				continue
			}
			if v.SitePriceMinor == 0 {
				return nil, fmt.Errorf("%w: для связанной площадки %s цена должна быть положительной", ErrInvalidInput, channel)
			}
			f := frozenSellerPrice{EditorPriceLine: EditorPriceLine{VariantID: v.VariantID, Channel: channel}, Retail: v.SitePriceMinor, Target: target}
			if channel == "flowwow" {
				f.Offer = target
				if err = tx.QueryRow(ctx, "SELECT remote_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2", v.VariantID, mode).Scan(&f.Target); err != nil {
					return nil, err
				}
			}
			rows = append(rows, f)
		}
	}
	return rows, nil
}
func fillSellerCalculation(ctx context.Context, q ce.PriceQuery, f *frozenSellerPrice, attributes map[string]any) error {
	if f.Channel == "flowwow" {
		a, e := ce.FlowwowRetailPrice(ctx, q, f.Shop, f.Category, f.Retail)
		f.Amount = a
		f.NextMinor = a
		return e
	}
	amount, compare, ok, e := procurement.EditorRetailPriceWithPackage(ctx, q, f.VariantID, f.Channel, f.Retail, attributes)
	if e != nil {
		return e
	}
	if !ok {
		return fmt.Errorf("%w: нет данных для расчёта цены %s", ErrInvalidInput, f.Channel)
	}
	f.Amount, f.Compare, f.NextMinor = amount, compare, amount
	if f.Channel == "wb" {
		base := amount / 100
		discount := int64(0)
		if compare > amount {
			base = compare / 100
			discount = int64((1 - float64(amount)/100/float64(base)) * 100)
		}
		f.NextMinor = base * (100 - discount)
	}
	return nil
}
func (r *PostgresRepository) PreviewEditorPrices(ctx context.Context, actor Actor, pid int64, changes []RetailPriceChange) (EditorPricePreview, error) {
	out := EditorPricePreview{Prices: []EditorPriceLine{}}
	if !Can(actor.Role, PermissionProductsManage) {
		return out, ErrForbidden
	}
	if len(changes) == 0 || len(changes) > 100 {
		return out, ErrInvalidInput
	}
	tx, e := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	var rev int64
	if e = tx.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1 AND status<>'archived'", pid).Scan(&rev); e != nil {
		return out, e
	}
	rows, e := retailTargets(ctx, tx, pid, changes, r.editorPublicationMode)
	if e != nil {
		return out, e
	}
	if e = tx.Commit(ctx); e != nil {
		return out, e
	}
	if r.editorPublicationMode != "mock" && r.editorPublicationMode != "live" {
		return out, nil
	}
	dimensions := map[int64]map[string]any{}
	for _, v := range changes {
		dimensions[v.VariantID] = v.Attributes
	}
	for i := range rows {
		f := &rows[i]
		if r.editorPriceReader == nil {
			return out, ErrPriceChannelUnavailable
		}
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		remote, err := r.editorPriceReader.ReadSellerPrice(readCtx, f.Channel, f.Target, f.Offer)
		cancel()
		if err != nil || remote.Minor <= 0 {
			return out, fmt.Errorf("%w: не удалось проверить текущую цену %s", ErrInvalidInput, f.Channel)
		}
		f.PreviousMinor, f.Shop, f.Category = remote.Minor, remote.Shop, remote.Category
		if e = fillSellerCalculation(ctx, r.pool, f, dimensions[f.VariantID]); e != nil {
			return out, e
		}
		if f.Amount == 0 {
			out.Warnings = append(out.Warnings, "Для категории Flowwow нет подтверждённого тарифа магазина. Цена на Flowwow останется прежней.")
			continue
		}
		if f.PreviousMinor != f.NextMinor {
			out.Prices = append(out.Prices, f.EditorPriceLine)
		}
	}
	if len(rows) == 0 {
		return out, nil
	}
	if _, e = r.pool.Exec(ctx, "DELETE FROM catalog_editor_price_previews WHERE created_at<now()-interval '30 minutes'"); e != nil {
		return out, e
	}
	e = r.pool.QueryRow(ctx, "INSERT INTO catalog_editor_price_previews(product_id,actor_id,mode,revision,variants,prices) VALUES($1,$2,$3,$4,$5,$6) RETURNING token::text", pid, actor.CustomerID, r.editorPublicationMode, rev, changes, rows).Scan(&out.Fingerprint)
	return out, e
}
func (r *PostgresRepository) confirmedEditorPrices(ctx context.Context, tx pgx.Tx, actor Actor, pid, rev int64, in EditorCommit) ([]frozenSellerPrice, error) {
	if r.editorPublicationMode != "live" && r.editorPublicationMode != "mock" {
		return nil, nil
	}
	changes := []RetailPriceChange{}
	for _, v := range in.Product.Variants {
		if v.ID > 0 && v.PriceMinor != nil && !v.Remove {
			change := RetailPriceChange{VariantID: v.ID, SitePriceMinor: *v.PriceMinor}
			if in.Config != nil {
				for _, row := range in.Config.Variants {
					if row.VariantID != v.ID {
						continue
					}
					change.ExcludedChannels = []string{}
					for ch, config := range map[string]EditorChannel{"wb": row.Marketplace.WB, "ozon": row.Marketplace.Ozon, "flowwow": row.Flowwow} {
						if config.PublicationPaused || config.ReplaceLink {
							change.ExcludedChannels = append(change.ExcludedChannels, ch)
						}
					}
				}
			}
			changes = append(changes, change)
		}
	}
	actual, e := retailTargets(ctx, tx, pid, changes, r.editorPublicationMode)
	if e != nil {
		return nil, e
	}
	if len(actual) == 0 && in.PriceApproval == "" {
		return nil, nil
	}
	var frozen []frozenSellerPrice
	e = tx.QueryRow(ctx, "SELECT prices FROM catalog_editor_price_previews WHERE token::text=$1 AND product_id=$2 AND actor_id=$3 AND revision=$4 AND mode=$5 AND created_at>=now()-interval '30 minutes'", in.PriceApproval, pid, actor.CustomerID, rev, r.editorPublicationMode).Scan(&frozen)
	if e != nil && e != pgx.ErrNoRows {
		return nil, e
	}
	if e == pgx.ErrNoRows || len(frozen) != len(actual) {
		return nil, fmt.Errorf("%w: повторите расчёт и подтвердите цены площадок", ErrInvalidInput)
	}
	if e != nil {
		return nil, e
	}
	for _, a := range actual {
		if !slices.ContainsFunc(frozen, func(f frozenSellerPrice) bool {
			return f.VariantID == a.VariantID && f.Channel == a.Channel && f.Target == a.Target && f.Offer == a.Offer && f.Retail == a.Retail
		}) {
			return nil, fmt.Errorf("%w: вариант или связь с площадкой изменились", ErrInvalidInput)
		}
	}
	return frozen, nil
}
func (r *PostgresRepository) queueEditorPrices(ctx context.Context, tx pgx.Tx, actor Actor, pid int64, rows []frozenSellerPrice) error {
	for _, f := range rows {
		now := f
		if err := fillSellerCalculation(ctx, tx, &now, nil); err != nil {
			return err
		}
		if now.Amount != f.Amount || now.Compare != f.Compare {
			return fmt.Errorf("%w: расчёт изменился, повторите проверку цен", ErrInvalidInput)
		}
		if f.Channel == "flowwow" {
			if _, e := tx.Exec(ctx, "UPDATE catalog_editor_remote_links SET editor_managed_price=true WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2 AND remote_id=$3 AND offer_id=$4", f.VariantID, r.editorPublicationMode, f.Target, f.Offer); e != nil {
				return e
			}
		}
		if f.Amount == 0 || f.NextMinor == f.PreviousMinor {
			continue
		}
		req := ce.Request{Action: "price", ProductID: pid, VariantID: f.VariantID, PriceMinor: f.Retail, ExistingID: f.Offer, Price: &ce.PriceRequest{AfterContent: true, TargetID: f.Target, PriceMinor: f.Amount, PreviousMinor: &f.PreviousMinor, FlowwowShop: f.Shop, FlowwowCategory: f.Category}}
		if f.Channel != "flowwow" {
			req.Price.CompareAtMinor = &f.Compare
		}
		reason, err := ce.PriceSnapshotCurrent(ctx, tx, req, f.Channel, r.editorPublicationMode, "formula")
		if err != nil {
			return err
		}
		if reason != "" {
			return fmt.Errorf("%w: %s", ErrInvalidInput, reason)
		}
		if _, err = queueConfirmedMarketplacePrice(ctx, tx, actor, req, f.Channel, r.editorPublicationMode, "formula"); err != nil {
			return err
		}
	}
	return nil
}
func queueConfirmedMarketplacePrice(ctx context.Context, tx pgx.Tx, actor Actor, req ce.Request, channel, mode, origin string) (int64, error) {
	var id int64
	target := req.Price.TargetID
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", mode+":"+channel+":"+target); err != nil {
		return 0, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return 0, err
	}
	var identical bool
	err = tx.QueryRow(ctx, `SELECT id, payload=$4::jsonb AND price_origin=$5
		FROM catalog_editor_price_publications WHERE execution_mode=$1 AND channel=$2 AND target_id=$3
			AND status IN ('queued','processing','needs_attention')`, mode, channel, target, raw, origin).Scan(&id, &identical)
	if err == nil {
		if identical {
			return id, nil
		}
		return 0, fmt.Errorf("%w: предыдущая цена %s ещё проверяется", ErrInvalidInput, channel)
	}
	if err != pgx.ErrNoRows {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',message='Заменено подтверждённой ценой',updated_at=NOW()
		WHERE variant_id=$1 AND channel=$2 AND target_id=$3 AND status='draft'`, req.VariantID, channel, target); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO catalog_editor_price_publications
		(product_id,variant_id,channel,target_id,expected_site_price_minor,price_minor,compare_at_minor,payload,fingerprint,price_origin,
		 created_by,status,execution_mode,approved_by,approved_at,next_attempt_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,encode(sha256(convert_to($8::jsonb::text,'UTF8')),'hex'),$9,$10,'queued',$11,$10,NOW(),NOW())
		RETURNING id`, req.ProductID, req.VariantID, channel, target, req.PriceMinor, req.Price.PriceMinor, req.Price.CompareAtMinor, raw, origin, actor.CustomerID, mode).Scan(&id)
	if err != nil {
		return 0, err
	}
	audit := map[string]any{"channel": channel, "targetId": target, "priceMinor": req.Price.PriceMinor}
	return id, insertAudit(ctx, tx, actor, "editor.price.approve", "editor_price", fmt.Sprint(id), nil, audit)
}

// A new deliberate Save resumes the latest previously approved price for this
// channel. A job that may have reached the provider resumes verification only.
func (r *PostgresRepository) retryEditorPrices(ctx context.Context, tx pgx.Tx, pid int64) error {
	_, err := tx.Exec(ctx, `WITH latest AS (
 SELECT DISTINCT ON(j.variant_id,j.channel) j.id,j.variant_id,j.channel,j.status,j.progress,j.expected_site_price_minor
 FROM catalog_editor_price_publications j JOIN product_variants v ON v.id=j.variant_id AND v.product_id=$1 AND v.archived_at IS NULL
 WHERE j.execution_mode=$2 AND j.approved_at IS NOT NULL AND j.payload#>>'{price,afterContent}'='true'
 ORDER BY j.variant_id,j.channel,j.approved_at DESC,j.id DESC
 )
 UPDATE catalog_editor_price_publications j SET status='queued',next_attempt_at=now(),attempts=0,claim_token='',lease_until=NULL,
 progress=CASE WHEN (latest.progress->>'ambiguous')='true' OR latest.progress->>'stage'='price-verify'
 THEN latest.progress||'{"stage":"price-verify","checks":0,"ambiguous":true}'::jsonb ELSE '{}'::jsonb END
 FROM latest JOIN product_variants v ON v.id=latest.variant_id WHERE j.id=latest.id AND latest.status IN ('failed','needs_attention') AND v.base_price_minor=latest.expected_site_price_minor
 AND (latest.progress->>'stage' IN ('price-rejected','price-verify') OR latest.progress->>'ambiguous'='true')
 AND (latest.progress->>'stage'='price-verify' OR latest.progress->>'ambiguous'='true' OR (
   NOT EXISTS(SELECT 1 FROM catalog_editor_plans ep CROSS JOIN LATERAL jsonb_array_elements(ep.config->'variants') cfg
     WHERE ep.product_id=v.product_id AND cfg->>'variantId'=v.id::text AND
      (CASE WHEN j.channel='flowwow' THEN cfg->'flowwow' ELSE cfg->'marketplace'->j.channel END)->>'publicationPaused'='true')
   AND NOT EXISTS(SELECT 1 FROM catalog_editor_publications pub WHERE pub.variant_id=v.id AND pub.channel=j.channel
    AND pub.execution_mode=j.execution_mode AND pub.payload->>'action' IN ('link','resolve') AND pub.status IN ('prepared','queued','processing','needs_attention','failed'))
   AND (EXISTS(SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=j.channel
       AND l.execution_mode=j.execution_mode AND CASE WHEN j.channel='ozon' THEN l.offer_id ELSE l.remote_id END=j.target_id)
    OR (NOT EXISTS(SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=j.channel AND l.execution_mode=j.execution_mode)
       AND EXISTS(SELECT 1 FROM canonical_product_directory cd WHERE cd.variant_id=v.id AND
          (CASE WHEN j.channel='ozon' THEN cd.ozon_articles WHEN j.channel='wb' THEN
             CASE WHEN cardinality(cd.wb_nm_ids)>0 THEN cd.wb_nm_ids ELSE cd.wb_articles END ELSE ARRAY[]::text[] END)=ARRAY[j.target_id])))))
 AND NOT EXISTS(SELECT 1 FROM catalog_editor_price_publications other WHERE other.id<>j.id AND other.target_id=j.target_id AND other.execution_mode=j.execution_mode AND other.channel=j.channel AND other.status IN ('queued','processing','needs_attention'))`, pid, r.editorPublicationMode)
	return err
}
