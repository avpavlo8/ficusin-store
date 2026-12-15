package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

type MarketplacePriceObservation struct {
	SellerMinor *int64 `json:"sellerMinor,omitempty"`
	TargetMinor int64  `json:"targetMinor,omitempty"`
	Status      string `json:"status,omitempty"`
}

// Each marketplace has its own reader so a throttled seller API cannot stall the others.
func (r *PostgresRepository) RunMarketplacePriceChecks(ctx context.Context, channel string, logger *slog.Logger) {
	if r.editorPriceReader == nil || (r.editorPublicationMode != "mock" && (r.editorPublicationMode != "live" || !r.priceChannelsConfigured[channel])) {
		return
	}
	// On restart, recheck blocked price jobs once using the regular rate-limited reader.
	if channel == "wb" || channel == "ozon" {
		if _, err := r.pool.Exec(ctx, `UPDATE marketplace_price_checks c SET due_at=now()
 WHERE c.channel=$1 AND c.due_at>now() AND c.last_checked_at < now()-interval '2 minutes'
 AND EXISTS(SELECT 1 FROM catalog_editor_price_publications j
 WHERE j.variant_id=c.variant_id AND j.channel=c.channel AND j.execution_mode=$2
 AND j.status IN ('failed','needs_attention') AND j.approved_at IS NOT NULL
 AND j.progress->>'stage' IN ('price-verify','price-rejected')
 AND (j.status='needs_attention' OR j.id=(SELECT max(id) FROM catalog_editor_price_publications WHERE variant_id=c.variant_id AND channel=c.channel AND execution_mode=$2 AND approved_at IS NOT NULL)))`, channel, r.editorPublicationMode); err != nil {
			logger.Warn("recheck blocked seller prices", "channel", channel, "error", err)
		}
	}
	for ctx.Err() == nil {
		var id int64
		var lease time.Time
		err := r.pool.QueryRow(ctx, `WITH next AS (SELECT variant_id FROM marketplace_price_checks WHERE channel=$1 AND due_at<=now() ORDER BY due_at,variant_id LIMIT 1 FOR UPDATE SKIP LOCKED)
       UPDATE marketplace_price_checks c SET due_at=clock_timestamp()+interval '2 minutes' FROM next
       WHERE c.variant_id=next.variant_id AND c.channel=$1 RETURNING c.variant_id,c.due_at`, channel).Scan(&id, &lease)
		if err == nil {
			call, cancel := context.WithTimeout(ctx, 45*time.Second)
			var observed MarketplacePriceObservation
			checkErr := r.checkMarketplacePrice(call, id, channel, &observed)
			cancel()
			message := ""
			if checkErr != nil {
				message = checkErr.Error()
				observed.Status = "error"
				logger.Warn("marketplace price check", "channel", channel, "variant", id, "error", checkErr)
			}
			// An intervening site save sets due_at to -infinity. Preserve that wakeup.
			_, err = r.pool.Exec(ctx, `UPDATE marketplace_price_checks SET last_checked_at=now(),message=$4,observation=$5,due_at=now()+CASE WHEN $4<>'' THEN interval '10 minutes' WHEN $5::jsonb->>'status'='queued' THEN interval '1 minute' ELSE interval '1 hour' END WHERE variant_id=$1 AND channel=$2 AND due_at=$3`, id, channel, lease, message, observed)
			if err == nil {
				continue
			}
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			logger.Error("schedule marketplace price check", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (r *PostgresRepository) checkMarketplacePrice(ctx context.Context, id int64, channel string, observed *MarketplacePriceObservation) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	f := frozenSellerPrice{EditorPriceLine: EditorPriceLine{VariantID: id, Channel: channel}, Automatic: true}
	var product int64
	err = tx.QueryRow(ctx, `SELECT product_id,base_price_minor FROM product_variants WHERE id=$1 AND marketplace_price_auto_enabled(id,$2)`, id, channel).Scan(&product, &f.Retail)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	readLinks := editorLinkedChannels
	if r.editorPublicationMode == "mock" {
		readLinks = editorRemoteLinks
	}
	links, err := readLinks(ctx, tx, id, r.editorPublicationMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	f.Target = links[channel]
	if f.Target == "!ambiguous" {
		return errors.New("У размера несколько связей с площадкой. Проверьте артикул.")
	}
	if f.Target == "" {
		return nil
	}
	if channel == "flowwow" {
		f.Offer = f.Target
		err = tx.QueryRow(ctx, `SELECT remote_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2`, id, r.editorPublicationMode).Scan(&f.Target)
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	readStarted := time.Now()
	remote, err := r.editorPriceReader.ReadSellerPrice(ctx, channel, f.Target, f.Offer)
	if err != nil {
		return err
	}
	if remote.Minor <= 0 && !(channel == "wb" && remote.Unset && remote.Minor == 0) {
		return fmt.Errorf("площадка не подтвердила цену продавца")
	}
	f.PreviousMinor, f.Shop, f.Category = remote.Minor, remote.Shop, remote.Category
	if err = fillSellerCalculation(ctx, r.pool, &f, nil); err != nil {
		return err
	}
	if f.Amount <= 0 {
		return fmt.Errorf("нет тарифа для расчёта цены")
	}
	observed.TargetMinor = f.NextMinor
	seller := remote.Minor
	if channel == "ozon" && remote.PromotionMinor > 0 && remote.PromotionMinor < seller {
		seller = remote.PromotionMinor
	}
	if channel == "wb" && remote.WBClubDiscount != nil && *remote.WBClubDiscount > 0 {
		if remote.WBClubMinor > 0 {
			seller = remote.WBClubMinor
		} else {
			seller = -1
		}
	}
	if seller >= 0 {
		observed.SellerMinor = &seller
	}
	observed.Status = "matches"
	f.compareProtection(remote)
	complete := (channel == "wb" && remote.WBDiscount != nil && remote.WBBaseMinor > 0 && remote.WBClubDiscount != nil) || (channel == "ozon" && remote.OzonOldMinor != nil)
	if f.NextMinor != f.PreviousMinor || f.SellerProtection || f.SellerFieldsChanged {
		err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			if complete && !f.SellerProtection {
				// This is an independent scheduled read. Never retry the old request.
				// The fresh command and closing the mismatch commit atomically.
				if err := retirePriceMismatch(ctx, tx, r.editorPublicationMode, channel, f.Target, id, product); err != nil {
					return err
				}
			}
			return r.queueEditorPrices(ctx, tx, Actor{Role: "system"}, product, []frozenSellerPrice{f})
		})
		if err != nil {
			return err
		}
		observed.Status = "queued"
	} else if complete {
		// The current calculation can match even though an older command did not.
		// Validate the binding and formula again before retiring that comparison.
		return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			var old bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3 AND status IN ('needs_attention','failed'))`, id, channel, r.editorPublicationMode).Scan(&old); err != nil || !old {
				return err
			}
			req := ce.Request{Action: "price", ProductID: product, VariantID: id, PriceMinor: f.Retail, Price: &ce.PriceRequest{Automatic: true, TargetID: f.Target, PriceMinor: f.Amount, CompareAtMinor: &f.Compare}}
			reason, err := ce.PriceSnapshotCurrent(ctx, tx, req, channel, r.editorPublicationMode, "formula")
			if err != nil {
				return err
			}
			if reason != "" {
				return errors.New(reason)
			}
			// A seller can approve an initially rejected price in the WB cabinet.
			// Retain the receipt and rejection message for audit. Only a fresh
			// match of every seller field can retire the rejected command.
			if channel == "wb" {
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now()
 WHERE execution_mode=$1 AND channel='wb' AND target_id=$2 AND variant_id=$3 AND product_id=$4
 AND price_origin='formula' AND status='failed' AND approved_at IS NOT NULL
 AND payload#>>'{price,automatic}'='true' AND progress->>'stage'='price-rejected'
 AND COALESCE(progress->>'ambiguous','false')='false'
 AND COALESCE(payload#>>'{price,sellerProtection}','false')='false'
 AND updated_at < $5`, r.editorPublicationMode, f.Target, id, product, readStarted); err != nil {
					return err
				}
			}
			// A full match is read-only. An earlier explicit WB price no longer
			// applies once the variant uses the current automatic formula.
			// Preserve the original receipt, including its message and origin.
			_, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now()
 WHERE execution_mode=$1 AND channel=$2 AND target_id=$3 AND variant_id=$4 AND product_id=$5
 AND status='needs_attention' AND approved_at IS NOT NULL AND updated_at < $6
 AND progress->>'stage'='price-verify'
 AND COALESCE(payload#>>'{price,sellerProtection}','false')='false'
 AND message LIKE 'Площадка продолжает возвращать другую цену или скидку после отправки.%'`, r.editorPublicationMode, channel, f.Target, id, product, readStarted)
			return err
		})
	}
	return nil
}

// A read-only retry also marks the receipt ambiguous. A final positive read of
// a different tuple after 90 checks, followed by a fresh full seller read at
// least an hour later, resolves that uncertainty for absolute formula prices.
// The message distinguishes legacy mismatches from failed reads at check 90.
func retirePriceMismatch(ctx context.Context, tx pgx.Tx, mode, channel, target string, variant, product int64) error {
	_, err := tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now()
 WHERE execution_mode=$1 AND channel=$2 AND target_id=$3 AND variant_id=$4 AND product_id=$5
 AND price_origin='formula' AND status='needs_attention' AND approved_at IS NOT NULL
 AND updated_at < now()-interval '1 hour' AND progress->>'stage'='price-verify'
 AND (progress->>'checks')::int >= 90
 AND COALESCE(payload#>>'{price,sellerProtection}','false')='false'
 AND message LIKE 'Площадка продолжает возвращать другую цену или скидку после отправки.%'`, mode, channel, target, variant, product)
	return err
}
