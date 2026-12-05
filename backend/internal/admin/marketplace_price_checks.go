package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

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
			checkErr := r.checkMarketplacePrice(call, id, channel)
			cancel()
			message := ""
			if checkErr != nil {
				message = checkErr.Error()
				logger.Warn("marketplace price check", "channel", channel, "variant", id, "error", checkErr)
			}
			// An intervening site save sets due_at to -infinity. Preserve that wakeup.
			_, err = r.pool.Exec(ctx, `UPDATE marketplace_price_checks SET last_checked_at=now(),message=$4,due_at=now()+CASE WHEN $4='' THEN interval '1 hour' ELSE interval '10 minutes' END WHERE variant_id=$1 AND channel=$2 AND due_at=$3`, id, channel, lease, message)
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

func (r *PostgresRepository) checkMarketplacePrice(ctx context.Context, id int64, channel string) error {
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
	if f.NextMinor != remote.Minor {
		err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			return r.queueEditorPrices(ctx, tx, Actor{Role: "system"}, product, []frozenSellerPrice{f})
		})
		if err != nil {
			return err
		}
	}
	if remote.PromotionMinor > 0 && remote.PromotionMinor < f.NextMinor {
		return fmt.Errorf("Цена продавца по акции %.2f ₽, расчётная цена %.2f ₽. Проверьте участие товара в акции", float64(remote.PromotionMinor)/100, float64(f.NextMinor)/100)
	}
	return nil
}
