// Package flowwow connects the existing catalogue publisher and site inventory
// to a single configured Flowwow shop. Credentials are never persisted.
package flowwow

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	Pool   *pgxpool.Pool
	Client *integration.FlowwowClient
	Mode   string
}

func (s *Service) Configured() bool { return s.Client.Configured() }

// NULL indicates missing/stale Saby data. Explicit catalogue deactivation is a
// separate stop-sale instruction, even when the warehouse has not sent a row.
const desiredStockSQL = `CASE WHEN p.status NOT IN ('published','draft') OR v.is_active=0 OR v.archived_at IS NOT NULL
 OR EXISTS(SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id) THEN 0
 ELSE (SELECT SUM(GREATEST(i.available_qty-i.reserved_qty,0))::int FROM order_sale_inventory i
 JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 WHERE i.variant_id=v.id AND 'stock'=ANY(p.saby_fields) AND i.synced_at>=NOW()-INTERVAL '2 hours') END`

func (s *Service) Advance(ctx context.Context, ch string, r ce.Request, p ce.Progress) (ce.Result, error) {
	if s.Mode != "live" && s.Mode != "mock" {
		return ce.Result{}, errors.New("Flowwow: реальная публикация выключена")
	}
	if e := s.checkShop(ctx); e != nil {
		return ce.Result{}, e
	}
	conn, e := s.Pool.Acquire(ctx)
	if e != nil {
		return ce.Result{}, e
	}
	defer conn.Release()
	// Inventory and content writes for this SKU cannot overlap across processes.
	key := int64(620000000000000000) + r.VariantID
	if _, e = conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); e != nil {
		return ce.Result{}, e
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.Exec(clean, `SELECT pg_advisory_unlock($1)`, key); err != nil {
			conn.Conn().Close(clean)
		}
	}()
	if p.Stage == "" || p.Stage == "create" || p.Stage == "update" || p.WaitingStock || p.Stage == ce.FlowwowRetryObservedGallery {
		var stock *int
		if e = conn.QueryRow(ctx, `SELECT `+desiredStockSQL+` FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.id=$1`, r.VariantID).Scan(&stock); e != nil {
			return ce.Result{}, e
		}
		if p.WaitingStock && (stock == nil || *stock <= 0) {
			return ce.Result{Progress: p, Status: "queued", Message: "Ожидаем поступления или свежего остатка СБИС для обновления Flowwow", RetryAfter: 5 * time.Minute}, nil
		}
		attrs := map[string]any{}
		for k, v := range r.Channel.Attributes {
			attrs[k] = v
		}
		delete(attrs, "productionTime")
		delete(attrs, "stock")
		if stock != nil && *stock > 0 {
			attrs["stock"] = *stock
			r.FreshFlowwowStock = *stock
		} else if p.Stage == "create" || p.Stage == "" && r.Action != "link" && r.Action != "update" {
			message := "Ожидаем поступления. Карточка появится на Flowwow после получения положительного остатка из СБИС."
			if stock == nil {
				message = "Ожидаем актуальный остаток из СБИС для создания карточки Flowwow."
			}
			wait := ce.Result{AwaitingStock: true, Status: "prepared", Message: message, RetryAfter: time.Minute}
			if p.Stage == "" && r.Action == "resolve" {
				r.Channel.Attributes = attrs
				return s.Client.ResolveOrWaitForStock(ctx, r, p, wait)
			}
			return wait, nil
		}
		r.Channel.Attributes = attrs
	}
	return s.Client.Advance(ctx, ch, r, p)
}

// RetailQuote reads the same shop tariff as the seller-price confirmation.
func (s *Service) RetailQuote(ctx context.Context, category, retail int64, _ bool) (int64, error) {
	return ce.FlowwowRetailPrice(ctx, s.Pool, s.Client.ShopID(), category, retail)
}

func (s *Service) Reference(ctx context.Context, kind, category string) (json.RawMessage, error) {
	raw, err := s.Client.Reference(ctx, kind, category)
	if err != nil || kind != "attributes" || s.Pool == nil {
		return raw, err
	}
	if _, err := integration.ParseFlowwowFields(raw); err != nil {
		return nil, err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO catalog_editor_references(channel,kind,scope,payload) VALUES('flowwow','attributes',$1,$2) ON CONFLICT(channel,kind,scope) DO UPDATE SET payload=EXCLUDED.payload,fetched_at=NOW()`, ce.FlowwowReferenceScope(s.Mode, s.Client.ShopID(), category), raw)
	return raw, err
}
func (s *Service) Remote(ctx context.Context, page int) (any, error) {
	if page < 0 {
		return nil, errors.New("неверная страница")
	}
	items, total, e := s.Client.Products(ctx, map[string]any{"extended": true, "withArchive": false, "page": page, "limit": 50})
	return map[string]any{"items": items, "total": total}, e
}

type Item struct {
	VariantID  int64  `json:"variantId"`
	ProductID  int64  `json:"productId"`
	Name       string `json:"name"`
	SKU        string `json:"sku"`
	PriceMinor int64  `json:"priceMinor"`
	Stock      *int   `json:"stock"`
	RemoteID   string `json:"remoteId"`
	OfferID    string `json:"offerId"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	LastError  string `json:"lastError"`
}

func (s *Service) List(ctx context.Context) (any, error) {
	rows, e := s.Pool.Query(ctx, `SELECT v.id,p.id,p.name,v.sku,v.base_price_minor,`+desiredStockSQL+`,COALESCE(l.remote_id,''),COALESCE(l.offer_id,''),pub.status,pub.message,COALESCE(sync.last_error,'') FROM catalog_editor_publications pub JOIN product_variants v ON v.id=pub.variant_id JOIN products p ON p.id=v.product_id LEFT JOIN catalog_editor_remote_links l ON l.variant_id=v.id AND l.channel='flowwow' AND l.execution_mode=pub.execution_mode LEFT JOIN flowwow_inventory_sync sync ON sync.variant_id=v.id WHERE pub.channel='flowwow' ORDER BY p.name,v.id LIMIT 1000`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var i Item
		if e = rows.Scan(&i.VariantID, &i.ProductID, &i.Name, &i.SKU, &i.PriceMinor, &i.Stock, &i.RemoteID, &i.OfferID, &i.Status, &i.Message, &i.LastError); e != nil {
			return nil, e
		}
		items = append(items, i)
	}
	return map[string]any{"items": items, "configured": s.Configured(), "publicationMode": s.Mode, "shopId": s.Client.ShopID()}, rows.Err()
}
func (s *Service) Run(ctx context.Context, logger *slog.Logger) {
	if s.Mode != "live" || !s.Configured() {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if e := s.InventoryStep(ctx); e != nil && ctx.Err() == nil {
			logger.Error("Flowwow inventory sync", "error", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) InventoryStep(ctx context.Context) error {
	if s.Mode != "live" || !s.Configured() {
		return nil
	}
	if e := s.checkShop(ctx); e != nil {
		return e
	}
	conn, e := s.Pool.Acquire(ctx)
	if e != nil {
		return e
	}
	defer conn.Release()
	// An exact live link is authoritative, including links imported before the publication queue.
	rows, e := conn.Query(ctx, `SELECT l.variant_id FROM catalog_editor_remote_links l
 LEFT JOIN flowwow_inventory_sync sync ON sync.variant_id=l.variant_id
 WHERE l.channel='flowwow' AND l.execution_mode='live'
 AND (sync.next_attempt_at IS NULL OR sync.next_attempt_at<=NOW()) ORDER BY l.variant_id`)
	if e != nil {
		return e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[int64])
	if e != nil {
		return e
	}
	for _, variantID := range ids {
		var locked bool
		key := int64(620000000000000000) + variantID
		if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&locked); e != nil {
			return e
		}
		if !locked {
			continue
		}
		operationErr := func() error {
			defer func() {
				clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if _, err := conn.Exec(clean, `SELECT pg_advisory_unlock($1)`, key); err != nil {
					conn.Conn().Close(clean)
				}
			}()
			err := s.reconcileInventory(ctx, conn, variantID)

			if err != nil {
				if _, e = conn.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,shop_id,last_error,next_attempt_at) VALUES($1,$2,$3,NOW()+INTERVAL '1 minute') ON CONFLICT(variant_id) DO UPDATE SET last_error=$3,next_attempt_at=NOW()+INTERVAL '1 minute'`, variantID, s.Client.ShopID(), err.Error()); e != nil {
					return e
				}
			}
			return nil
		}()
		if operationErr != nil {
			return operationErr
		}
	}
	return nil
}

func (s *Service) reconcileInventory(ctx context.Context, conn *pgxpool.Conn, variantID int64) error {
	var offer, remote, hidden string
	var desired, lastStock *int
	var synced *time.Time
	shop := s.Client.ShopID()
	err := conn.QueryRow(ctx, `SELECT l.offer_id,l.remote_id,`+desiredStockSQL+`,
 CASE WHEN sync.synced_remote_id=l.remote_id THEN sync.stock END,
 CASE WHEN sync.synced_remote_id=l.remote_id AND sync.last_error='' THEN sync.synced_at END,
 COALESCE(sync.hidden_remote_id,'')
 FROM catalog_editor_remote_links l JOIN product_variants v ON v.id=l.variant_id JOIN products p ON p.id=v.product_id
 LEFT JOIN flowwow_inventory_sync sync ON sync.variant_id=l.variant_id AND sync.offer_id=l.offer_id AND sync.shop_id=$2
 WHERE l.variant_id=$1 AND l.channel='flowwow' AND l.execution_mode='live'`, variantID, shop).Scan(&offer, &remote, &desired, &lastStock, &synced, &hidden)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// A link may have been reassigned to another remote product under the same article.
	if hidden != remote {
		hidden = ""
	}
	if desired == nil || (lastStock != nil && *lastStock == *desired && synced != nil && time.Since(*synced) < time.Hour && (*desired == 0 || hidden == "")) {
		return nil
	}
	if *desired == 0 {
		zero, err := s.Client.HideOutOfStock(ctx, offer, remote, func() error {
			_, err := conn.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,offer_id,shop_id,hidden_remote_id) VALUES($1,$2,$3,$4)
    ON CONFLICT(variant_id) DO UPDATE SET offer_id=$2,shop_id=$3,hidden_remote_id=$4,synced_remote_id='',stock=NULL,synced_at=NULL`, variantID, offer, shop, remote)
			if err == nil {
				hidden = remote
			}
			return err
		})
		if err != nil {
			return err
		}
		if !zero {
			if err = s.Client.SyncStock(ctx, offer, remote, 0); err != nil {
				return err
			}
		}
	} else {
		if err := s.Client.SyncStock(ctx, offer, remote, *desired); err != nil {
			return err
		}
		if hidden != "" {
			if err := s.Client.RestoreInStock(ctx, offer, remote, *desired); err != nil {
				return err
			}
			hidden = ""
		}
	}
	_, err = conn.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,offer_id,shop_id,synced_remote_id,hidden_remote_id,stock,synced_at)
 VALUES($1,$2,$3,$4,$5,$6,NOW()) ON CONFLICT(variant_id) DO UPDATE SET offer_id=$2,shop_id=$3,synced_remote_id=$4,hidden_remote_id=$5,stock=$6,synced_at=NOW(),next_attempt_at=NOW(),last_error=''`, variantID, offer, shop, remote, hidden, desired)
	return err
}

func (s *Service) checkShop(ctx context.Context) error {
	if s.Mode != "live" {
		return nil
	}
	if !s.Configured() {
		return errors.New("Flowwow API не подключён")
	}
	if _, e := s.Pool.Exec(ctx, `INSERT INTO flowwow_shop_binding(singleton,shop_id) VALUES(TRUE,$1) ON CONFLICT DO NOTHING`, s.Client.ShopID()); e != nil {
		return e
	}
	var shop string
	if e := s.Pool.QueryRow(ctx, `SELECT shop_id FROM flowwow_shop_binding WHERE singleton`).Scan(&shop); e != nil {
		return e
	}
	if shop != s.Client.ShopID() {
		return errors.New("FLOWWOW_SHOP_ID изменён: существующие связи относятся к другому магазину. Проверьте настройку перед обменом")
	}
	return nil
}

func (s *Service) ReadEditorCardByArticle(ctx context.Context, channel, article string) (*ce.RemoteCard, error) {
	if s.Mode != "live" && s.Mode != "mock" {
		return nil, errors.New("Подключение Flowwow выключено")
	}
	return s.Client.ReadEditorCardByArticle(ctx, channel, article)
}
