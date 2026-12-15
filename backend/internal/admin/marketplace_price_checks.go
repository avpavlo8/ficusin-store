package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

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
	if f.NextMinor != f.PreviousMinor || f.SellerProtection || f.SellerFieldsChanged {
		err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			return r.queueEditorPrices(ctx, tx, Actor{Role: "system"}, product, []frozenSellerPrice{f})
		})
		if err != nil {
			return err
		}
		observed.Status = "queued"
	}
	return nil
}
