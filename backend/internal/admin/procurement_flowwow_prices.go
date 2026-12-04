package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"
)

type ProcurementFlowwowPriceItem struct {
	VariantID    int64  `json:"variantId"`
	Name         string `json:"name"`
	CurrentMinor *int64 `json:"currentMinor,omitempty"`
	NextMinor    *int64 `json:"nextMinor,omitempty"`
	Status       string `json:"status"`
	Message      string `json:"message,omitempty"`
}
type ProcurementFlowwowPreview struct {
	Items       []ProcurementFlowwowPriceItem `json:"items"`
	Fingerprint string                        `json:"fingerprint"`
}

type procurementFlowwowRow struct {
	Item                            ProcurementFlowwowPriceItem
	Price                           frozenSellerPrice
	ProductID                       int64
	Archived, Paused                bool
	JobStatus, JobMessage, JobOffer string
	JobVariant, JobSite, JobAmount  int64
}

func (r *PostgresRepository) procurementFlowwowRows(ctx context.Context, tx pgx.Tx, orderID int64, lock bool) ([]procurementFlowwowRow, error) {
	var status string
	q := "SELECT status FROM procurement_orders WHERE id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	if err := tx.QueryRow(ctx, q, orderID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: закупка не найдена", ErrInvalidInput)
		}
		return nil, err
	}
	if status != "ready_to_receive" && status != "received" {
		return nil, fmt.Errorf("%w: цены Flowwow доступны после расчёта закупки", ErrInvalidInput)
	}
	ids, err := procurement.PricePublicationVariants(ctx, tx, orderID)
	if err != nil {
		return nil, err
	}
	if lock {
		if _, err = tx.Exec(ctx, `SELECT p.id FROM products p WHERE p.id IN (SELECT product_id FROM product_variants WHERE id=ANY($1)) ORDER BY p.id FOR UPDATE`, ids); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `SELECT id FROM product_variants WHERE id=ANY($1) ORDER BY id FOR UPDATE`, ids); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT v.id,p.id,concat_ws(' · ',p.name,nullif(v.label,'')),v.base_price_minor,
 p.status='archived' OR v.archived_at IS NOT NULL,COALESCE(link.remote_id,''),COALESCE(link.offer_id,''),COALESCE(plan.config,'{}'::jsonb),
 COALESCE(j.status,''),COALESCE(j.message,''),COALESCE(j.variant_id,0),COALESCE(j.expected_site_price_minor,0),COALESCE(j.price_minor,0),COALESCE(j.payload->>'existingId','')
 FROM product_variants v JOIN products p ON p.id=v.product_id LEFT JOIN catalog_editor_plans plan ON plan.product_id=p.id
 LEFT JOIN catalog_editor_remote_links link ON link.variant_id=v.id AND link.channel='flowwow' AND link.execution_mode=$2
 LEFT JOIN LATERAL (SELECT status,message,variant_id,expected_site_price_minor,price_minor,payload
 FROM catalog_editor_price_publications WHERE channel='flowwow' AND execution_mode=$2 AND target_id=link.remote_id AND approved_at IS NOT NULL
 ORDER BY (status IN ('queued','processing','needs_attention')) DESC,id DESC LIMIT 1) j ON true
 WHERE v.id=ANY($1) ORDER BY v.id`, ids, r.editorPublicationMode)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (procurementFlowwowRow, error) {
		var e procurementFlowwowRow
		var plan EditorPlan
		err := row.Scan(&e.Item.VariantID, &e.ProductID, &e.Item.Name, &e.Price.Retail, &e.Archived, &e.Price.Target, &e.Price.Offer, &plan, &e.JobStatus, &e.JobMessage, &e.JobVariant, &e.JobSite, &e.JobAmount, &e.JobOffer)
		e.Price.Channel = "flowwow"
		e.Price.VariantID = e.Item.VariantID
		for _, v := range plan.Variants {
			if v.VariantID == e.Item.VariantID {
				e.Paused = v.PublicationPaused("flowwow")
				break
			}
		}
		return e, err
	})
}

func (r *PostgresRepository) flowwowReadNeeded(e *procurementFlowwowRow) bool {
	i, f := &e.Item, &e.Price
	switch {
	case f.Target == "" || f.Offer == "":
		i.Status = "unlinked"
		return false
	case e.Paused || e.Archived:
		i.Status = "blocked"
		i.Message = "Публикация этого размера приостановлена"
		return false
	case f.Retail <= 0:
		i.Status = "blocked"
		i.Message = "Укажите цену сайта"
		return false
	case r.editorPriceReader == nil || (r.editorPublicationMode != "mock" && r.editorPublicationMode != "live") || (r.editorPublicationMode == "live" && r.priceChannelsConfigured != nil && !r.priceChannelsConfigured["flowwow"]):
		i.Status = "blocked"
		i.Message = "Обмен ценами Flowwow недоступен"
		return false
	}
	return true
}

func (r *PostgresRepository) quoteProcurementFlowwowRow(ctx context.Context, e *procurementFlowwowRow, remote ce.SellerPrice) error {
	i, f := &e.Item, &e.Price
	if remote.Minor <= 0 {
		i.Status = "blocked"
		i.Message = "Не удалось проверить цену связанного товара в Flowwow"
		return nil
	}
	f.PreviousMinor, f.Shop, f.Category = remote.Minor, remote.Shop, remote.Category
	i.CurrentMinor = &f.PreviousMinor
	if err := fillSellerCalculation(ctx, r.pool, f, nil); err != nil {
		return err
	}
	if f.Amount <= 0 {
		i.Status = "blocked"
		i.Message = "Для категории нет подтверждённого тарифа магазина Flowwow"
		return nil
	}
	i.NextMinor = &f.NextMinor
	same := e.JobVariant == i.VariantID && e.JobSite == f.Retail && e.JobAmount == f.Amount && e.JobOffer == f.Offer
	switch {
	case e.JobStatus == "queued" || e.JobStatus == "processing" || e.JobStatus == "needs_attention":
		if same {
			i.Status = e.JobStatus
			i.Message = e.JobMessage
		} else {
			i.Status = "blocked"
			i.Message = "Предыдущая цена этого товара ещё проверяется"
		}
	case f.Amount == remote.Minor:
		i.Status = "synced"
	case same && e.JobStatus == "failed":
		i.Status = "failed"
		i.Message = e.JobMessage
	default:
		i.Status = "ready"
	}
	return nil
}

func (r *PostgresRepository) procurementFlowwowPreview(ctx context.Context, orderID int64) ([]procurementFlowwowRow, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := r.procurementFlowwowRows(ctx, tx, orderID, false)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	targets := map[string]string{}
	for j := range rows {
		if r.flowwowReadNeeded(&rows[j]) {
			targets[rows[j].Price.Target] = rows[j].Price.Offer
		}
	}
	if len(targets) == 0 {
		return rows, nil
	}
	var batch map[string]ce.SellerPrice
	if reader, ok := r.editorPriceReader.(interface {
		ReadFlowwowSellerPrices(context.Context, map[string]string) (map[string]ce.SellerPrice, error)
	}); ok {
		// Missing entries remain blocked, including when the remote read failed.
		batch, _ = reader.ReadFlowwowSellerPrices(readCtx, targets)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if batch == nil {
			batch = map[string]ce.SellerPrice{}
		}
	}
	var group errgroup.Group
	group.SetLimit(5)
	for j := range rows {
		if rows[j].Item.Status != "" {
			continue
		}
		group.Go(func() error {
			e := &rows[j]
			remote := batch[e.Price.Target]
			if batch == nil {
				value, err := r.editorPriceReader.ReadSellerPrice(readCtx, "flowwow", e.Price.Target, e.Price.Offer)
				if err == nil {
					remote = value
				}
			}
			return r.quoteProcurementFlowwowRow(ctx, e, remote)
		})
	}
	return rows, group.Wait()
}

func visibleFlowwowPrices(rows []procurementFlowwowRow) ProcurementFlowwowPreview {
	out := ProcurementFlowwowPreview{Items: make([]ProcurementFlowwowPriceItem, 0, len(rows))}
	for _, e := range rows {
		out.Items = append(out.Items, e.Item)
	}
	return out
}

func (r *PostgresRepository) ProcurementFlowwowPrices(ctx context.Context, actor Actor, orderID int64, fingerprint string) (ProcurementFlowwowPreview, error) {
	var out ProcurementFlowwowPreview
	permission := PermissionProcurementRead
	if fingerprint != "" {
		permission = PermissionProcurementEdit
	}
	if !Can(actor.Role, permission) {
		return out, ErrForbidden
	}
	if fingerprint != "" {
		return r.approveProcurementFlowwowPrices(ctx, actor, orderID, fingerprint)
	}
	rows, err := r.procurementFlowwowPreview(ctx, orderID)
	if err != nil {
		return out, err
	}
	out = visibleFlowwowPrices(rows)
	if !Can(actor.Role, PermissionProcurementEdit) {
		return out, nil
	}
	for _, e := range rows {
		if e.Item.Status == "ready" {
			if _, err = r.pool.Exec(ctx, `DELETE FROM procurement_flowwow_price_previews WHERE created_at<now()-interval '30 days' OR (result IS NULL AND created_at<now()-interval '30 minutes')`); err != nil {
				return out, err
			}
			err = r.pool.QueryRow(ctx, `INSERT INTO procurement_flowwow_price_previews(order_id,actor_id,execution_mode,snapshot,snapshot_hash) VALUES($1,$2,$3,$4,sha256(convert_to($4::jsonb::text,'UTF8'))) ON CONFLICT (order_id,actor_id,execution_mode,snapshot_hash) WHERE result IS NULL DO UPDATE SET snapshot_hash=EXCLUDED.snapshot_hash RETURNING token::text`, orderID, actor.CustomerID, r.editorPublicationMode, rows).Scan(&out.Fingerprint)
			break
		}
	}
	return out, err
}

func (r *PostgresRepository) approveProcurementFlowwowPrices(ctx context.Context, actor Actor, orderID int64, token string) (ProcurementFlowwowPreview, error) {
	var out ProcurementFlowwowPreview
	var snapshot []procurementFlowwowRow
	var result *ProcurementFlowwowPreview
	var id pgtype.UUID
	if err := id.Scan(token); err != nil || !id.Valid {
		return out, ErrEditorConflict
	}
	const q = `SELECT snapshot,result FROM procurement_flowwow_price_previews WHERE token=$1 AND order_id=$2 AND actor_id=$3 AND execution_mode=$4 AND (result IS NOT NULL OR created_at>=now()-interval '30 minutes')`
	args := []any{id, orderID, actor.CustomerID, r.editorPublicationMode}
	load := func(row pgx.Row) error {
		err := row.Scan(&snapshot, &result)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrEditorConflict
		}
		return err
	}
	if err := load(r.pool.QueryRow(ctx, q, args...)); err != nil {
		return out, err
	}
	if result != nil {
		return *result, nil
	}
	fresh, err := r.procurementFlowwowPreview(ctx, orderID)
	if err != nil {
		return out, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if err = load(tx.QueryRow(ctx, q+" FOR UPDATE", args...)); err != nil {
		return out, err
	}
	if result != nil {
		return *result, nil
	}
	locked, err := r.procurementFlowwowRows(ctx, tx, orderID, true)
	if err != nil {
		return out, err
	}
	if len(snapshot) != len(fresh) || len(fresh) != len(locked) {
		return out, ErrEditorConflict
	}
	for j, before := range snapshot {
		now := fresh[j]
		input := locked[j]
		if before.Item.VariantID != now.Item.VariantID || now.Item.VariantID != input.Item.VariantID || (before.Item.Status == "ready") != (now.Item.Status == "ready") {
			return out, ErrEditorConflict
		}
		if before.Item.Status != "ready" {
			continue
		}
		if before.Price != now.Price || before.ProductID != input.ProductID || input.Archived || input.Paused || input.Price.Target != before.Price.Target || input.Price.Offer != before.Price.Offer || input.Price.Retail != before.Price.Retail {
			return out, ErrEditorConflict
		}
		if err = r.queueEditorPrices(ctx, tx, actor, before.ProductID, []frozenSellerPrice{before.Price}); err != nil {
			if errors.Is(err, ErrInvalidInput) {
				return out, ErrEditorConflict
			}
			return out, err
		}
		fresh[j].Item.Status = "queued"
		fresh[j].Item.Message = ""
	}
	out = visibleFlowwowPrices(fresh)
	_, err = tx.Exec(ctx, `UPDATE procurement_flowwow_price_previews SET result=$2 WHERE token=$1`, id, out)
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
