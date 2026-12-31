package admin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

type PlantChoice struct {
	Target string
	Rubles int64 // zero restores the current formula
}
type PlantOfferRequest struct {
	Individual bool
	Selected   map[int64]PlantChoice
	Channel    string
	Percent    int64
	Limits     map[string]int64 // target identifier -> maximum seller price in whole rubles
	Stock      map[string]int64
	Confirm    string
}
type PlantOfferLine struct {
	Variant, Retail, Original, Current, Next int64
	Name, Target, State                      string
	Stock, Saved                             int64
	Active                                   bool
	Cost                                     float64
}
type PlantOfferPlan struct {
	Lines   []PlantOfferLine
	Token   string
	Changed int
}

func offerRubles(base, percent, limit int64) int64 {
	if base <= 0 || base > 1e12 || percent < 0 || percent > 15 {
		return 0
	}
	if percent == 0 {
		return base
	}
	price := (base*(100-percent) + 99) / 100
	if limit > 0 && limit < price && limit*100 >= base*85 {
		price = limit
	}
	return price
}

func (r *PostgresRepository) PlantOffers(ctx context.Context, a Actor, in PlantOfferRequest) (PlantOfferPlan, error) {
	var out PlantOfferPlan
	if a.Role != RoleOwner {
		return out, ErrForbidden
	}
	if r.editorPublicationMode != "live" || (in.Channel != "wb" && in.Channel != "ozon") || in.Percent < 0 || in.Percent > 15 || len(in.Limits) > 2000 {
		return out, ErrInvalidInput
	}
	if in.Individual {
		limit := 5
		// The WB reader shares a ten-second seller-wide interval. Bound work
		// to one WB read within the HTTP server's 30-second write timeout.
		if in.Channel == "wb" {
			limit = 1
		}
		if in.Percent != 0 || in.Stock != nil || in.Limits != nil || len(in.Selected) > limit || (len(in.Selected) == 0 && in.Confirm != "") {
			return out, ErrInvalidInput
		}
	} else if in.Selected != nil {
		return out, ErrInvalidInput
	}
	for k, v := range in.Limits {
		if k == "" || v <= 0 || v > 1e12 {
			return out, ErrInvalidInput
		}
	}
	if in.Stock != nil && (len(in.Stock) == 0 || len(in.Stock) > 500 || len(in.Limits) > 0 || in.Percent != 0) {
		return out, ErrInvalidInput
	}
	for k, n := range in.Stock {
		if k == "" || n < 21 || n > 1000000 {
			return out, ErrInvalidInput
		}
	}
	tx, e := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	rows, e := tx.Query(ctx, `SELECT v.id,p.name||' '||COALESCE(v.label,''),v.base_price_minor,
 COALESCE(o.original_minor,(c.observation->>'targetMinor')::bigint,0),
 COALESCE((c.observation->>'sellerMinor')::bigint,0),
 COALESCE(o.target,plant_price_binding(v.id,c.channel),''),
 COALESCE(o.offer_minor,0),o.variant_id IS NOT NULL,COALESCE(v.current_unit_cost_rub,0)::float8,
 CASE WHEN o.variant_id IS NOT NULL AND (o.retail_minor<>v.base_price_minor OR o.target IS DISTINCT FROM plant_price_binding(v.id,c.channel)) THEN 'Связь или розница изменены'
 WHEN c.observation->>'status'='matches' AND c.last_checked_at>now()-interval '2 hours' AND c.message=''
 AND (c.observation->>'targetMinor')::bigint=(c.observation->>'sellerMinor')::bigint
 AND (o.variant_id IS NULL OR o.offer_minor=(c.observation->>'targetMinor')::bigint)
 THEN 'Подтверждена'
 WHEN $2::boolean AND o.created_at>now()-interval '2 hours' AND c.message=''
 AND c.observation->>'status' IN ('matches','queued')
 AND (c.observation->>'sellerMinor')::bigint IN (o.original_minor,o.offer_minor)
 AND (c.observation->>'targetMinor')::bigint IN (o.original_minor,o.offer_minor)
 THEN 'Ожидает публикации' ELSE COALESCE(NULLIF(c.message,''),NULLIF(c.observation->>'status',''),'Нет сверки') END
 FROM marketplace_price_checks c JOIN product_variants v ON v.id=c.variant_id JOIN products p ON p.id=v.product_id
 LEFT JOIN plant_price_offers o ON o.variant_id=v.id AND o.channel=c.channel
 WHERE c.channel=$1 AND p.catalog_section='plants' AND marketplace_price_auto_enabled(v.id,c.channel)
 AND (o.variant_id IS NOT NULL OR c.observation ? 'sellerMinor' OR c.message<>'')
 ORDER BY v.id`, in.Channel, in.Stock != nil)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var l PlantOfferLine
		if e = rows.Scan(&l.Variant, &l.Name, &l.Retail, &l.Original, &l.Current, &l.Target, &l.Saved, &l.Active, &l.Cost, &l.State); e != nil {
			rows.Close()
			return out, e
		}
		if l.Target == "" {
			continue
		}
		if in.Individual {
			if _, ok := in.Selected[l.Variant]; ok || len(in.Selected) == 0 {
				out.Lines = append(out.Lines, l)
			}
			continue
		}
		if in.Stock != nil {
			l.Stock = in.Stock[l.Target]
			if l.Stock > 20 {
				out.Lines = append(out.Lines, l)
			}
			continue
		}
		if l.State == "Подтверждена" && l.Original > 0 && l.Original%100 == 0 {
			limit := in.Limits[l.Target]
			l.Next = offerRubles(l.Original/100, in.Percent, limit) * 100
			// Keep previously approved deeper offers on a repeated bulk run.
			if in.Percent > 0 && l.Active && l.Next > l.Current {
				l.Next = l.Current
			}
			if l.Next != l.Current && l.Next > 0 {
				if in.Percent > 0 && !offerCovered(l, in.Channel) {
					l.State = "Недостаточная маржа"
					l.Next = 0
				} else {
					out.Changed++
				}
			}
		}
		out.Lines = append(out.Lines, l)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if in.Stock != nil {
		for i := range out.Lines {
			l := &out.Lines[i]
			if (l.State != "Подтверждена" && l.State != "Ожидает публикации") || l.Current <= 0 {
				continue
			}
			if l.Cost <= 0 {
				l.State = "Нет себестоимости"
				continue
			}
			amount, e := procurement.PlantStockPrice(ctx, tx, l.Variant, in.Channel, l.Cost, l.Stock)
			if e != nil {
				return out, e
			}
			if amount <= 0 {
				l.State = "Нет тарифа"
				continue
			}
			if l.Saved > 0 && amount >= l.Saved && l.Saved != l.Current {
				l.State = "Сохранённая цена уже ниже или равна расчёту"
				continue
			}
			l.Next = min(l.Current, amount)
			if l.Next < l.Current {
				out.Changed++
			}
		}
	}
	if in.Individual && len(in.Selected) > 0 {
		if len(out.Lines) != len(in.Selected) || r.editorPriceReader == nil {
			return out, ErrInvalidInput
		}
		seen := map[string]bool{}
		for i := range out.Lines {
			l := &out.Lines[i]
			choice := in.Selected[l.Variant]
			links, err := editorLinkedChannels(ctx, tx, l.Variant, r.editorPublicationMode)
			if err != nil {
				return out, err
			}
			if seen[l.Target] || l.Target == "!ambiguous" || links[in.Channel] != l.Target || choice.Target != l.Target {
				return out, ErrInvalidInput
			}
			seen[l.Target] = true
			base, err := procurement.PlantOfferBase(ctx, tx, l.Variant, in.Channel, l.Retail)
			if err != nil {
				return out, err
			}
			if base <= 0 {
				return out, ErrInvalidInput
			}
			// Always show and bind confirmation to today’s seasonal quote.
			l.Original = base
			remote, err := r.editorPriceReader.ReadSellerPrice(ctx, in.Channel, l.Target, "")
			if err != nil || remote.Minor <= 0 || remote.Unset {
				return out, ErrInvalidInput
			}
			l.Current = remote.Minor
			if in.Channel == "wb" {
				if remote.WBBaseMinor <= 0 || remote.WBDiscount == nil || remote.WBClubDiscount == nil || *remote.WBClubDiscount != 0 || remote.WBClubMinor != remote.Minor {
					return out, ErrInvalidInput
				}
			} else if remote.PromotionMinor > 0 && remote.PromotionMinor < l.Current {
				l.Current = remote.PromotionMinor
			}
			l.State = "Проверено перед изменением"
			if !setPlantChoice(l, choice, in.Channel) {
				return out, ErrInvalidInput
			}
			if plantChanged(*l, true) {
				out.Changed++
			}
		}
	}
	payload, _ := json.Marshal([]any{a.CustomerID, in.Channel, in.Percent, in.Individual, in.Selected, out.Lines})
	out.Token = fmt.Sprintf("%x", sha256.Sum256(payload))
	if in.Confirm == "" {
		return out, nil
	}
	if in.Confirm != out.Token || out.Changed == 0 {
		return out, ErrInvalidInput
	}
	batch := &pgx.Batch{}
	for _, l := range out.Lines {
		if !plantChanged(l, in.Individual) {
			continue
		}
		// An individual change replaces the entire previous snapshot, including
		// any obsolete stock threshold and previous retail price.
		restore := in.Percent == 0 && in.Stock == nil
		if in.Individual {
			restore = l.Next == l.Original
		}
		if restore || in.Individual {
			batch.Queue("DELETE FROM plant_price_offers WHERE variant_id=$1 AND channel=$2", l.Variant, in.Channel)
		}
		if !restore {
			batch.Queue(`INSERT INTO plant_price_offers(variant_id,channel,target,retail_minor,original_minor,offer_minor,actor_id,stock_units,cost_rub)
 VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8::bigint,0),CASE WHEN $8::bigint>0 THEN (SELECT current_unit_cost_rub FROM product_variants WHERE id=$1) END) ON CONFLICT(variant_id,channel) DO UPDATE SET stock_units=excluded.stock_units,cost_rub=excluded.cost_rub,offer_minor=excluded.offer_minor,actor_id=excluded.actor_id,created_at=now()`, l.Variant, in.Channel, l.Target, l.Retail, l.Original, l.Next, a.CustomerID, l.Stock)
		}
		batch.Queue("UPDATE marketplace_price_checks SET due_at='-infinity' WHERE variant_id=$1 AND channel=$2", l.Variant, in.Channel)
	}
	if e = tx.SendBatch(ctx, batch).Close(); e != nil {
		return out, e
	}
	return out, tx.Commit(ctx)
}

// Conservative contribution check against the store's current pricing policy.
// An unknown acquisition cost is marked in the preview, never used for a deeper offer.
func offerCovered(l PlantOfferLine, ch string) bool {
	if l.Cost <= 0 {
		return l.Next >= l.Original*9/10
	}
	keep := 0.375
	if ch == "wb" {
		keep = 0.495
	}
	return .89*float64(l.Retail)/100-6-l.Cost-keep*float64(l.Original-l.Next)/100 > 1
}

func plantChanged(l PlantOfferLine, individual bool) bool {
	if l.Next <= 0 {
		return false
	}
	if individual {
		return l.Next != l.Current || (l.Next == l.Original && l.Active) || (l.Next != l.Original && l.Next != l.Saved)
	}
	return l.Next != l.Current
}

func setPlantChoice(l *PlantOfferLine, c PlantChoice, ch string) bool {
	if c.Target == "" || l.Target != c.Target || l.Original <= 0 || l.Current <= 0 || c.Rubles < 0 || c.Rubles > l.Original/100 {
		return false
	}
	l.Next = l.Original
	if c.Rubles != 0 {
		l.Next = c.Rubles * 100
	}
	if l.Next == l.Original {
		return true
	}
	return l.Next*100 >= l.Original*85 && (l.Next >= l.Current || offerCovered(*l, ch))
}
