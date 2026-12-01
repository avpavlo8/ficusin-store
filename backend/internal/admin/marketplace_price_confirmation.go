package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

type MarketplacePriceChoice struct {
	Channel           string `json:"channel"`
	PriceMinor        int64  `json:"priceMinor"`
	Formula           bool   `json:"formula"`
	InitialWBTargetID string `json:"initialWbTargetId,omitempty"`
}

type MarketplacePriceVariant struct {
	VariantID      int64                    `json:"variantId"`
	SitePriceMinor int64                    `json:"sitePriceMinor"`
	Prices         []MarketplacePriceChoice `json:"prices"`
}

type ProcurementFlowwowPrice struct {
	VariantID      int64  `json:"variantId"`
	ProductID      int64  `json:"productId"`
	Name           string `json:"name"`
	PriceMinor     int64  `json:"priceMinor"`
	SitePriceMinor int64  `json:"sitePriceMinor"`
}

const procurementFlowwowPriceRows = `
	SELECT DISTINCT v.id, v.product_id, CONCAT_WS(' · ',p.name,NULLIF(v.label,''),NULLIF(v.sku,'')), v.base_price_minor,
		COALESCE(recent.price_minor,configured.price_minor,0)
	FROM procurement_order_lines line
	JOIN product_variants v ON v.id=line.canonical_variant_id AND v.archived_at IS NULL
	JOIN products p ON p.id=v.product_id
	JOIN catalog_editor_remote_links link ON link.variant_id=v.id AND link.channel='flowwow' AND link.execution_mode=$2
	LEFT JOIN catalog_editor_plans plan ON plan.product_id=p.id
	LEFT JOIN LATERAL (
		SELECT (entry->'flowwow'->>'priceMinor')::bigint price_minor
		FROM jsonb_array_elements(COALESCE(plan.config->'variants','[]'::jsonb)) entry
		WHERE entry->>'variantId'=v.id::text AND entry->'flowwow'->>'priceMinor' ~ '^[1-9][0-9]{0,12}$'
		LIMIT 1
	) configured ON true
	LEFT JOIN LATERAL (
		SELECT price_minor
		FROM catalog_editor_price_publications job
		WHERE job.variant_id=v.id AND job.channel='flowwow' AND job.execution_mode=$2
			AND job.target_id=link.remote_id AND job.status IN ('synced','queued','processing')
			AND job.approved_at>=COALESCE(plan.updated_at,'-infinity'::timestamptz)
		ORDER BY job.approved_at DESC,job.id DESC LIMIT 1
	) recent ON true
	WHERE line.procurement_order_id=$1 AND line.match_status='confirmed' AND NOT line.invoice_excluded
		AND line.reconciliation_status<>'superseded' AND COALESCE(line.invoiced_qty,line.ordered_qty)>0
	ORDER BY v.product_id,v.id
`

func (r *PostgresRepository) ProcurementFlowwowPrices(ctx context.Context, actor Actor, orderID int64) ([]ProcurementFlowwowPrice, error) {
	if !Can(actor.Role, PermissionProcurementRead) {
		return nil, ErrForbidden
	}
	return loadProcurementFlowwowPrices(ctx, r.pool, orderID, r.editorPublicationMode)
}

func loadProcurementFlowwowPrices(ctx context.Context, query ce.PriceQuery, orderID int64, mode string) ([]ProcurementFlowwowPrice, error) {
	rows, err := query.Query(ctx, procurementFlowwowPriceRows, orderID, mode)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ProcurementFlowwowPrice, error) {
		var v ProcurementFlowwowPrice
		err := row.Scan(&v.VariantID, &v.ProductID, &v.Name, &v.SitePriceMinor, &v.PriceMinor)
		return v, err
	})
}

func (r *PostgresRepository) ConfirmMarketplacePrices(ctx context.Context, actor Actor, productID, orderID int64, variants []MarketplacePriceVariant) ([]int64, error) {
	permission := PermissionProductsManage
	if orderID != 0 {
		permission = PermissionProcurementEdit
	}
	if !Can(actor.Role, permission) {
		return nil, ErrForbidden
	}
	mode := r.editorPublicationMode
	if mode != "live" && mode != "mock" {
		return nil, ErrPriceChannelUnavailable
	}
	if len(variants) == 0 || len(variants) > 500 {
		return nil, ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	products := map[int64]int64{}
	if orderID != 0 {
		var status string
		if err = tx.QueryRow(ctx, "SELECT status FROM procurement_orders WHERE id=$1 FOR UPDATE", orderID).Scan(&status); err != nil {
			return nil, err
		}
		if status != "ready_to_receive" && status != "received" {
			return nil, ErrInvalidInput
		}
		rows, err := loadProcurementFlowwowPrices(ctx, tx, orderID, mode)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			products[row.VariantID] = row.ProductID
		}
	}
	variants = slices.Clone(variants)
	slices.SortFunc(variants, func(a, b MarketplacePriceVariant) int {
		return cmp.Or(cmp.Compare(products[a.VariantID], products[b.VariantID]), cmp.Compare(a.VariantID, b.VariantID))
	})
	jobs := []int64{}
	var lastProduct, lastVariant int64
	for _, v := range variants {
		pid := productID
		if orderID != 0 {
			pid = products[v.VariantID]
		}
		if pid <= 0 || v.VariantID <= 0 || v.VariantID == lastVariant || len(v.Prices) == 0 || len(v.Prices) > 3 {
			return nil, ErrInvalidInput
		}
		if lastProduct != pid {
			if _, err = tx.Exec(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", pid); err != nil {
				return nil, err
			}
		}
		lastProduct, lastVariant = pid, v.VariantID
		var current int64
		if err = tx.QueryRow(ctx, "SELECT base_price_minor FROM product_variants WHERE id=$1 AND product_id=$2 AND archived_at IS NULL FOR UPDATE", v.VariantID, pid).Scan(&current); err != nil {
			return nil, err
		}
		if current != v.SitePriceMinor {
			return nil, fmt.Errorf("%w: цена сайта изменилась. Обновите список цен", ErrInvalidInput)
		}
		links, err := editorLinkedChannels(ctx, tx, v.VariantID, mode)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, choice := range v.Prices {
			channel := choice.Channel
			if seen[channel] || choice.PriceMinor <= 0 || choice.PriceMinor > 100_000_000_000 || (orderID != 0 && channel != "flowwow") {
				return nil, ErrInvalidInput
			}
			seen[channel] = true
			if mode == "live" && r.priceChannelsConfigured != nil && !r.priceChannelsConfigured[channel] {
				return nil, ErrPriceChannelUnavailable
			}
			req := ce.Request{Action: "price", ProductID: pid, VariantID: v.VariantID, PriceMinor: current,
				Price: &ce.PriceRequest{TargetID: links[channel], PriceMinor: choice.PriceMinor, AfterContent: true}}
			if choice.InitialWBTargetID != "" {
				if channel != "wb" || choice.InitialWBTargetID != links[channel] {
					return nil, fmt.Errorf("%w: связь Wildberries изменилась. Проверьте карточку и цену", ErrInvalidInput)
				}
				req.Price.OnlyIfUnpriced = true
			}
			origin := "explicit"
			switch channel {
			case "flowwow":
				if choice.Formula || links[channel] == "" {
					return nil, ErrInvalidInput
				}
				req.ExistingID = links[channel]
				err = tx.QueryRow(ctx, `SELECT remote_id FROM catalog_editor_remote_links
					WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2`, v.VariantID, mode).Scan(&req.Price.TargetID)
				if err != nil {
					return nil, err
				}
			case "wb", "ozon":
				if links[channel] == "" || links[channel] == "!ambiguous" {
					return nil, ErrPriceChannelUnavailable
				}
				if choice.Formula {
					amount, compare, available, e := ce.PriceFormula(ctx, tx, v.VariantID, channel, current)
					if e != nil {
						return nil, e
					}
					if !available || amount != choice.PriceMinor {
						return nil, fmt.Errorf("%w: расчёт цены %s изменился. Обновите цену", ErrInvalidInput, channel)
					}
					req.Price.CompareAtMinor = &compare
					origin = "formula"
				} else {
					var strike float64
					if e := tx.QueryRow(ctx, "SELECT marketplace_strike_markup::float8 FROM procurement_pricing_settings WHERE id=1").Scan(&strike); e != nil {
						return nil, e
					}
					compare := procurement.CompareAtPrice((choice.PriceMinor+99)/100, strike) * 100
					req.Price.CompareAtMinor = &compare
				}
			default:
				return nil, ErrInvalidInput
			}
			reason, err := ce.PriceSnapshotCurrent(ctx, tx, req, channel, mode, origin)
			if err != nil {
				return nil, err
			}
			if reason != "" {
				return nil, fmt.Errorf("%w: %s", ErrInvalidInput, reason)
			}
			id, err := queueConfirmedMarketplacePrice(ctx, tx, actor, req, channel, mode, origin, orderID)
			if err != nil {
				return nil, err
			}
			jobs = append(jobs, id)
		}
	}
	return jobs, tx.Commit(ctx)
}

func queueConfirmedMarketplacePrice(ctx context.Context, tx pgx.Tx, actor Actor, req ce.Request, channel, mode, origin string, orderID int64) (int64, error) {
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
	// The initial-price path checks Wildberries again before writing. A
	// historical receipt cannot prove that the price still exists there.
	if !req.Price.OnlyIfUnpriced {
		var lastAmount int64
		err = tx.QueryRow(ctx, `SELECT id,price_minor FROM catalog_editor_price_publications
			WHERE execution_mode=$1 AND channel=$2 AND target_id=$3 AND variant_id=$4 AND status='synced'
			ORDER BY approved_at DESC NULLS LAST,id DESC LIMIT 1`, mode, channel, target, req.VariantID).Scan(&id, &lastAmount)
		if err == nil && lastAmount == req.Price.PriceMinor {
			return id, nil
		}
		if err != nil && err != pgx.ErrNoRows {
			return 0, err
		}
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
	if orderID != 0 {
		audit["procurementOrderId"] = orderID
	}
	return id, insertAudit(ctx, tx, actor, "editor.price.approve", "editor_price", fmt.Sprint(id), nil, audit)
}
