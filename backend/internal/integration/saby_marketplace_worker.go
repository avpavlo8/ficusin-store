package integration

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Recheck the live identities before every mutation. Never export a kit
// before its component quantities have been confirmed by the Saby publisher.
const marketReady = `
 FROM catalog_editor_remote_links l
 JOIN product_variants v ON v.id=l.variant_id
 JOIN products p ON p.id=v.product_id
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 JOIN catalog_editor_publications pub ON pub.variant_id=v.id AND pub.channel=l.channel AND pub.execution_mode='live'
 LEFT JOIN catalog_editor_publications s ON s.variant_id=v.id AND s.channel='saby' AND s.execution_mode='live'
 WHERE l.channel IN ('ozon','wb') AND l.execution_mode='live'
 AND p.status='published' AND v.is_active=1 AND v.archived_at IS NULL
 AND v.saby_id ~ '^[1-9][0-9]*$' AND (l.saby_match_target IS NULL OR l.saby_match_target=v.saby_id)
 AND l.remote_id<>'' AND l.offer_id<>''
 AND (pub.status IN ('created','synced','linked') OR
      (l.channel='ozon' AND pub.status='needs_attention' AND pub.progress->>'stage'='ozon-current-plan-read'
       AND pub.message LIKE 'Ozon не подтвердил изменения (характеристика №%'
       AND pub.progress#>>'{ids,sku}'=l.sku))
 AND (pub.pending_payload IS NULL OR (
      l.channel='ozon' AND pub.status='needs_attention' AND pub.progress->>'stage'='ozon-current-plan-read'
      AND pub.pending_payload->>'action'='update'
      AND pub.pending_payload->>'productId'=p.id::text AND pub.pending_payload->>'variantId'=v.id::text
      AND pub.pending_payload->>'existingId'=l.offer_id
      AND COALESCE(pub.pending_payload#>>'{channel,article}',l.offer_id)=l.offer_id
      AND COALESCE(pub.pending_payload#>>'{channel,existingId}','') IN ('',l.offer_id,'id:'||l.remote_id)
      AND COALESCE(pub.pending_payload#>>'{channel,replaceLink}','false')='false'
      AND COALESCE(pub.pending_payload#>>'{channel,publicationPaused}','false')='false'
      AND COALESCE(pub.pending_payload#>>'{channel,staleLinkId}','')=''
      AND NOT (pub.pending_payload ? 'price')
      AND COALESCE(pub.pending_payload->>'packagingOnly','false')='false'
      AND COALESCE(pub.pending_payload->>'procurementMeasurements','false')='false'))
 AND (pub.progress->>'ambiguous') IS DISTINCT FROM 'true'
 AND pub.progress#>>'{ids,productId}'=l.remote_id AND pub.progress#>>'{ids,offerId}'=l.offer_id
 AND NOT EXISTS (SELECT 1 FROM product_variants sibling WHERE sibling.id<>v.id AND sibling.saby_id=v.saby_id AND sibling.archived_at IS NULL AND sibling.is_active=1)
 AND (s.status IN ('created','synced','linked') AND s.pending_payload IS NULL OR
      s.variant_id IS NULL AND NOT EXISTS(SELECT 1 FROM variant_bundle_parts WHERE bundle_id=v.id))
 AND l.saby_match_state IN ('pending','importing','verify','export','legacy','repair')`

func (c *SabyClient) RunMarketLinks(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, seller *MarketplaceExecutor) {
	if !c.Configured() {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			op, cancel := context.WithTimeout(ctx, 90*time.Second)
			err := c.runMarketLink(op, pool, log, seller)
			cancel()
			if err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				log.Warn("Saby marketplace queue failed", "error", err)
			}
		}
	}
}

func (c *SabyClient) runMarketLink(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, seller *MarketplaceExecutor) error {
	var j marketJob
	err := pool.QueryRow(ctx, `WITH pick AS (
 SELECT l.variant_id,l.channel,v.saby_id `+marketReady+`
 AND l.saby_match_after<=now() ORDER BY (l.saby_match_state='legacy'), l.saby_match_after,l.variant_id,l.channel LIMIT 1 FOR UPDATE OF l SKIP LOCKED)
 UPDATE catalog_editor_remote_links l SET saby_match_target=pick.saby_id,saby_match_after=now()+interval '2 minutes',
 saby_match_attempts=saby_match_attempts+1 FROM pick WHERE l.variant_id=pick.variant_id AND l.channel=pick.channel AND l.execution_mode='live'
 RETURNING l.variant_id,l.channel,l.remote_id,l.offer_id,l.sku,l.saby_match_target,l.saby_match_state,l.saby_match_attempts,
 NOT EXISTS(SELECT 1 FROM catalog_editor_remote_links other WHERE other.channel=l.channel AND other.execution_mode='live'
 AND other.saby_match_imported>now()-interval '5 minutes')`).Scan(&j.variant, &j.channel, &j.product, &j.offer, &j.sku, &j.target, &j.state, &j.attempts, &j.canImport)
	if err != nil {
		return err
	}
	if j.channel == "ozon" && (j.sku == "" || j.sku == "0") {
		// Ozon can assign the SKU after publication. Only accept the same card.
		ids, e := seller.LookupEditorCard(ctx, "ozon", "id:"+j.product)
		if e != nil || ids.ProductID != j.product || ids.OfferID != j.offer || ids.SKU == "" || ids.SKU == "0" {
			_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET saby_match_after=now()+interval '15 minutes',
        saby_match_state=CASE WHEN saby_match_attempts>=96 THEN 'attention' ELSE saby_match_state END
        WHERE channel='ozon' AND execution_mode='live' AND variant_id=$1 AND remote_id=$2 AND offer_id=$3 AND sku=$4 AND saby_match_attempts=$5`,
				j.variant, j.product, j.offer, j.sku, j.attempts)
			return err
		}
		tag, e := pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET sku=$6
        WHERE channel='ozon' AND execution_mode='live' AND variant_id=$1 AND remote_id=$2 AND offer_id=$3 AND sku=$4 AND saby_match_attempts=$5`,
			j.variant, j.product, j.offer, j.sku, j.attempts, ids.SKU)
		if e != nil || tag.RowsAffected() != 1 {
			return e
		}
		j.sku = ids.SKU
	}
	var dbErr error
	state, opErr := c.advanceMarket(ctx, j, func(method string) bool {
		// Persist the link intent before POST. Even after a crash only readback
		// can move a verify job forward, never a repeated blind link request.
		tag, e := pool.Exec(ctx, `UPDATE catalog_editor_remote_links job SET
 saby_match_state=CASE WHEN $8='NomenclatureMarketplace.LinkItem' THEN 'verify' ELSE job.saby_match_state END,
 saby_match_imported=CASE WHEN $8='ExternalCatalog.ImportNomenclatures' THEN now() ELSE job.saby_match_imported END
 WHERE job.variant_id=$1 AND job.channel=$2 AND job.execution_mode='live' AND job.saby_match_attempts=$3
 AND EXISTS(SELECT 1 `+marketReady+` AND l.variant_id=$1 AND l.channel=$2 AND l.remote_id=$4 AND l.offer_id=$5 AND l.sku=$6 AND v.saby_id=$7)`,
			j.variant, j.channel, j.attempts, j.product, j.offer, j.sku, j.target, method)
		dbErr = e
		return e == nil && tag.RowsAffected() == 1
	})
	if dbErr != nil {
		return dbErr
	}
	if errors.Is(opErr, errMarketConflict) || j.attempts >= 96 && state != "submitted" && state != "matched" {
		state = "attention"
	}
	if opErr != nil || state == "attention" {
		log.Warn("Saby marketplace reconciliation", "variant", j.variant, "channel", j.channel, "stage", state, "attempt", j.attempts)
	}
	delay := 15
	if j.attempts > 4 {
		delay = 60
	}
	if j.attempts > 10 {
		delay = 300
	}
	if j.attempts > 18 {
		delay = 1200
	}
	_, err = pool.Exec(ctx, `UPDATE catalog_editor_remote_links SET saby_match_state=$4,saby_match_after=now()+make_interval(secs=>$5)
 WHERE variant_id=$1 AND channel=$2 AND execution_mode='live' AND saby_match_attempts=$3 AND remote_id=$6 AND offer_id=$7 AND sku=$8 AND saby_match_target=$9`,
		j.variant, j.channel, j.attempts, state, delay, j.product, j.offer, j.sku, j.target)
	return err
}
