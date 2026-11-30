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
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	Pool   *pgxpool.Pool
	Client *integration.FlowwowClient
	Mode   string
}

func (s *Service) Configured() bool { return s.Client.Configured() }

// Match storefront availability, including freshness, warehouse and disabled SKUs.
const stockSQL = `CASE WHEN p.status='published' AND v.is_active=1 AND v.archived_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)
 THEN COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty,0)) FROM order_sale_inventory i
 JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 WHERE i.variant_id=v.id AND 'stock'=ANY(p.saby_fields) AND i.synced_at>=NOW()-INTERVAL '2 hours'),0)::int ELSE 0 END`

const verifiedStockSourceSQL = `p.status='published' AND v.is_active=1 AND v.archived_at IS NULL
 AND 'stock'=ANY(p.saby_fields)
 AND NOT EXISTS(SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)
 AND EXISTS(SELECT 1 FROM order_sale_inventory i
 JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 WHERE i.variant_id=v.id AND i.synced_at>=NOW()-INTERVAL '2 hours')`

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
	if e = conn.QueryRow(ctx, `SELECT COALESCE((SELECT preserve_price FROM catalog_editor_remote_links
		WHERE variant_id=v.id AND channel='flowwow' AND execution_mode=$2),false), v.base_price_minor
		FROM product_variants v WHERE v.id=$1`, r.VariantID, s.Mode).Scan(&r.FlowwowPreservePrice, &r.PriceMinor); e != nil {
		return ce.Result{}, e
	}
	if r.SavedContent && r.Action == "update" {
		r.FlowwowPreservePrice = true
	}
	if p.Stage == "" || p.Stage == "create" || p.Stage == "update" {
		var stock int
		if e = conn.QueryRow(ctx, `SELECT `+stockSQL+` FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.id=$1`, r.VariantID).Scan(&stock); e != nil {
			return ce.Result{}, e
		}
		attrs := map[string]any{}
		for k, v := range r.Channel.Attributes {
			attrs[k] = v
		}
		delete(attrs, "productionTime")
		delete(attrs, "stock")
		if stock > 0 && !r.FlowwowPreservePrice {
			attrs["stock"] = stock
		} else if p.Stage == "create" || p.Stage == "" && r.Action == "create" {
			// No provider write took place. Restart safely once the site can sell the variant.
			return ce.Result{Status: "prepared", Message: "Flowwow: ждём доступный остаток СБИС. Карточка создастся автоматически"}, nil
		}
		r.Channel.Attributes = attrs
	}
	result, err := s.Client.Advance(ctx, ch, r, p)
	if err == nil && !r.FlowwowPreservePrice && result.Progress.Stage == "verify" && (p.Stage == "create" || p.Stage == "update") {
		_, err = conn.Exec(ctx, `UPDATE flowwow_inventory_sync SET price_minor=NULL,next_attempt_at=NOW() WHERE variant_id=$1`, r.VariantID)
	}
	return result, err
}
func (s *Service) Reference(ctx context.Context, kind, category string) (json.RawMessage, error) {
	return s.Client.Reference(ctx, kind, category)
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
	Stock      int    `json:"stock"`
	RemoteID   string `json:"remoteId"`
	OfferID    string `json:"offerId"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	LastError  string `json:"lastError"`
}

func (s *Service) List(ctx context.Context) (any, error) {
	rows, e := s.Pool.Query(ctx, `SELECT v.id,p.id,p.name,v.sku,v.base_price_minor,`+stockSQL+`,COALESCE(l.remote_id,''),COALESCE(l.offer_id,''),pub.status,pub.message,COALESCE(sync.last_error,'') FROM catalog_editor_publications pub JOIN product_variants v ON v.id=pub.variant_id JOIN products p ON p.id=v.product_id LEFT JOIN catalog_editor_remote_links l ON l.variant_id=v.id AND l.channel='flowwow' AND l.execution_mode=pub.execution_mode LEFT JOIN flowwow_inventory_sync sync ON sync.variant_id=v.id WHERE pub.channel='flowwow' ORDER BY p.name,v.id LIMIT 1000`)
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
	// Only finished live cards qualify. Disabled/mock preparations are never promoted.
	rows, e := conn.Query(ctx, `SELECT l.variant_id
		FROM catalog_editor_remote_links l
		JOIN catalog_editor_publications pub ON pub.variant_id=l.variant_id AND pub.channel='flowwow' AND pub.execution_mode='live'
		JOIN product_variants v ON v.id=l.variant_id JOIN products p ON p.id=v.product_id
		LEFT JOIN flowwow_inventory_sync sync ON sync.variant_id=l.variant_id
		WHERE l.channel='flowwow' AND l.execution_mode='live'
		AND (NOT l.preserve_price OR sync.synced_at IS NOT NULL OR (`+verifiedStockSourceSQL+`))
		AND (sync.next_attempt_at IS NULL OR sync.next_attempt_at<=NOW()) ORDER BY l.variant_id`)
	if e != nil {
		return e
	}
	var variants []int64
	for rows.Next() {
		var variantID int64
		if e = rows.Scan(&variantID); e != nil {
			rows.Close()
			return e
		}
		variants = append(variants, variantID)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, variantID := range variants {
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
			err := func() error {
				// Re-read under the same lock used by the content publisher.
				var price int64
				var stock int
				var offer, remoteID string
				var preservePrice, freshStock bool
				if e := conn.QueryRow(ctx, `SELECT v.base_price_minor,`+stockSQL+`,l.offer_id,l.remote_id,l.preserve_price,(`+verifiedStockSourceSQL+`)
					FROM product_variants v JOIN products p ON p.id=v.product_id
					JOIN catalog_editor_remote_links l ON l.variant_id=v.id AND l.channel='flowwow' AND l.execution_mode='live'
					WHERE v.id=$1`, variantID).Scan(&price, &stock, &offer, &remoteID, &preservePrice, &freshStock); e != nil {
					return e
				}
				if preservePrice {
					// Zero distinguishes a stock-only snapshot from a price publication.
					price = 0
				}
				var lastSync *time.Time
				if e := conn.QueryRow(ctx, `SELECT max(synced_at) FROM flowwow_inventory_sync WHERE variant_id=$1 AND price_minor=$2 AND stock=$3 AND offer_id=$4 AND shop_id=$5 AND last_error=''`, variantID, price, stock, offer, s.Client.ShopID()).Scan(&lastSync); e != nil {
					return e
				}
				confirmedZero := stock == 0 && freshStock
				if lastSync != nil && (!confirmedZero || time.Since(*lastSync) < time.Hour) {
					return nil
				}
				writeInventory := true
				if confirmedZero {
					alreadyZero, err := s.Client.HideOutOfStock(ctx, offer, remoteID)
					if err != nil {
						return err
					}
					writeInventory = !alreadyZero || (!preservePrice && lastSync == nil)
				}
				if writeInventory {
					if preservePrice {
						if err := s.Client.SyncStock(ctx, offer, remoteID, stock); err != nil {
							return err
						}
					} else if err := s.Client.SyncInventory(ctx, offer, price, stock); err != nil {
						return err
					}
				}
				_, e := conn.Exec(ctx, `INSERT INTO flowwow_inventory_sync(variant_id,price_minor,stock,offer_id,shop_id,synced_at) VALUES($1,$2,$3,$4,$5,NOW()) ON CONFLICT(variant_id) DO UPDATE SET price_minor=$2,stock=$3,offer_id=$4,shop_id=$5,last_error='',next_attempt_at=NOW(),synced_at=NOW()`, variantID, price, stock, offer, s.Client.ShopID())
				return e
			}()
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
