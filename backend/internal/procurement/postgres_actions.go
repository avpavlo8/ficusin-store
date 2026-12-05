package procurement

// Товары поставщиков, наличие и очередь действий: то, что уходит наружу —
// в СБИС, на Wildberries и Ozon.
//
// Вынесено из postgres.go по той же причине, что и соседний файл.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (store *PostgresStore) ListSabyCatalogFolders(ctx context.Context) ([]SabyCatalogFolder, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT saby_id, COALESCE(parent_saby_id, ''), name, path
		FROM saby_catalog_folders
		WHERE missing_since IS NULL
		ORDER BY path, name
	`)
	if err != nil {
		return nil, fmt.Errorf("query Saby catalogue folders: %w", err)
	}
	defer rows.Close()
	items := make([]SabyCatalogFolder, 0)
	for rows.Next() {
		var item SabyCatalogFolder
		if err := rows.Scan(&item.ID, &item.ParentID, &item.Name, &item.Path); err != nil {
			return nil, fmt.Errorf("scan Saby catalogue folder: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) ListProducts(ctx context.Context, supplierID int64, query string) ([]ProductDirectoryItem, error) {
	items, _, err := store.listProductPage(ctx, supplierID, query, "", 300, 0)
	return items, err
}

func (store *PostgresStore) listProductPage(ctx context.Context, supplierID int64, query string, folder string, limit int, offset int) ([]ProductDirectoryItem, int, error) {
	rows, err := store.pool.Query(ctx, `
		WITH selected_cards AS (
			SELECT * FROM saby_nomenclature
			WHERE missing_since IS NULL
				AND ($3 = '' OR folder_saby_id=$3)
				AND ($2 = '' OR name ILIKE '%' || $2 || '%'
				OR code ILIKE '%' || $2 || '%' OR COALESCE(article,'') ILIKE '%' || $2 || '%'
				OR saby_id ILIKE '%' || $2 || '%')
			ORDER BY CASE WHEN EXISTS (SELECT 1 FROM UNNEST(section_path) part
				WHERE LOWER(BTRIM(part)) IN (LOWER('Цветы'), LOWER('Цветы маркетплейс'), LOWER('Комнатные растения')))
				THEN 0 ELSE 1 END, section_path, name
		), sales AS (
			SELECT saby_id,
				COALESCE(SUM(units) FILTER (WHERE channel='saby'),0)::INTEGER AS saby_sales,
				COALESCE(SUM(units) FILTER (WHERE channel='site'),0)::INTEGER AS site_sales,
				COALESCE(SUM(units) FILTER (WHERE channel='wb'),0)::INTEGER AS wb_sales,
				COALESCE(SUM(units) FILTER (WHERE channel='ozon'),0)::INTEGER AS ozon_sales
			FROM procurement_sales_daily
			WHERE sale_date >= CURRENT_DATE - ((SELECT recommendation_days FROM procurement_pricing_settings WHERE id=1)-1)
				AND saby_id IS NOT NULL
			GROUP BY saby_id
		)
		SELECT COALESCE(directory.variant_id,0), n.saby_id,
			COALESCE(NULLIF(n.code,''), n.saby_id), COALESCE(n.article,''), n.name,
			COALESCE(n.section_path[1],''), COALESCE(n.folder_saby_id,''),
			COALESCE(n.section_path,ARRAY[]::TEXT[]), COALESCE(catalog_product.status,''),
			COALESCE(n.balance,0), COALESCE(n.price_minor,0)::DOUBLE PRECISION / 100,
			s.id, s.name, COALESCE(sp.supplier_article,''), COALESCE(sp.availability_status,'unknown'),
			COALESCE(sp.check_after::TEXT, ''), COALESCE(pc.holland_article, ''),
			CASE WHEN directory.variant_id IS NULL THEN pc.wb_nm_id
				WHEN COALESCE(directory.wb_nm_ids[1], '') ~ '^[0-9]+$' THEN directory.wb_nm_ids[1]::BIGINT END,
			CASE WHEN directory.variant_id IS NULL THEN COALESCE(pc.wb_vendor_code,'') ELSE COALESCE(directory.wb_articles[1], '') END,
			CASE WHEN directory.variant_id IS NULL THEN COALESCE(pc.ozon_offer_id,'') ELSE COALESCE(directory.ozon_articles[1], '') END,
			CASE WHEN directory.variant_id IS NULL AND NULLIF(pc.wb_vendor_code,'') IS NOT NULL THEN ARRAY[pc.wb_vendor_code]
				ELSE COALESCE(directory.wb_articles,ARRAY[]::TEXT[]) END,
			COALESCE(directory.wb_legacy_articles,ARRAY[]::TEXT[]),
			CASE WHEN directory.variant_id IS NULL AND NULLIF(pc.ozon_offer_id,'') IS NOT NULL THEN ARRAY[pc.ozon_offer_id]
				ELSE COALESCE(directory.ozon_articles,ARRAY[]::TEXT[]) END,
			COALESCE(directory.ozon_legacy_articles,ARRAY[]::TEXT[]),
			COALESCE(sp.minimum_order_qty,1), COALESCE(sp.order_multiple,1),
			COALESCE((SELECT ARRAY_AGG(a.raw_name ORDER BY a.last_seen_at DESC NULLS LAST, a.id DESC)
				FROM procurement_supplier_aliases a
				WHERE a.supplier_id = s.id AND (a.canonical_variant_id=directory.variant_id
					OR (a.canonical_variant_id IS NULL AND a.matched_saby_id=n.saby_id))), ARRAY[]::TEXT[]),
			COALESCE((SELECT ARRAY_AGG(a.id ORDER BY a.last_seen_at DESC NULLS LAST, a.id DESC)
				FROM procurement_supplier_aliases a
				WHERE a.supplier_id = s.id AND (a.canonical_variant_id=directory.variant_id
					OR (a.canonical_variant_id IS NULL AND a.matched_saby_id=n.saby_id))), ARRAY[]::BIGINT[]),
			COALESCE(sales.saby_sales,0),COALESCE(sales.site_sales,0),
			COALESCE(sales.wb_sales,0),COALESCE(sales.ozon_sales,0),
			COALESCE(last_line.supplier_category,''),last_line.expected_unit_price,
			last_line.pot_diameter_cm,last_line.height_cm,last_line.units_per_package,
			COALESCE(pricing.order_id,0),COALESCE(pricing.order_number,''),
			pricing.unit_cost,pricing.marketplace,pricing.strike,pricing.wb,pricing.ozon,COUNT(*) OVER()::INTEGER
		FROM selected_cards n
		JOIN procurement_suppliers s ON s.active AND ($1=0 OR s.id=$1)
		LEFT JOIN LATERAL (
			SELECT candidate.*
			FROM canonical_product_directory candidate
			WHERE candidate.active AND candidate.saby_id=n.saby_id
			ORDER BY candidate.variant_id
			LIMIT 1
		) directory ON TRUE
		LEFT JOIN products catalog_product ON catalog_product.id=directory.product_id
		LEFT JOIN procurement_supplier_products sp ON sp.supplier_id=s.id
			AND (sp.canonical_variant_id=directory.variant_id
				OR (sp.canonical_variant_id IS NULL AND sp.saby_id=n.saby_id))
		LEFT JOIN procurement_product_channels pc ON pc.saby_id = n.saby_id
		LEFT JOIN sales ON sales.saby_id = n.saby_id
		LEFT JOIN LATERAL (
			SELECT l.supplier_category,l.expected_unit_price,l.pot_diameter_cm,l.height_cm,l.units_per_package
			FROM procurement_order_lines l JOIN procurement_orders o ON o.id=l.procurement_order_id
			WHERE o.supplier_id=s.id AND o.status<>'cancelled' AND
				(l.canonical_variant_id=directory.variant_id OR (l.canonical_variant_id IS NULL AND l.saby_id=n.saby_id))
			ORDER BY o.created_at DESC,l.id DESC LIMIT 1
		) last_line ON TRUE
		LEFT JOIN LATERAL (
			SELECT o.id AS order_id,COALESCE(o.order_number,'') AS order_number,
				(SUM(l.unit_cost_rub*COALESCE(l.invoiced_qty,l.ordered_qty))/NULLIF(SUM(COALESCE(l.invoiced_qty,l.ordered_qty)),0))::DOUBLE PRECISION AS unit_cost,
				NULL::DOUBLE PRECISION AS marketplace,NULL::DOUBLE PRECISION AS strike,
                MAX((l.channel_quotes->'wb'->>'priceRub')::DOUBLE PRECISION) AS wb,
                MAX((l.channel_quotes->'ozon'->>'priceRub')::DOUBLE PRECISION) AS ozon
			FROM procurement_order_lines l
			JOIN procurement_orders o ON o.id=l.procurement_order_id
			WHERE o.status<>'cancelled'
				AND l.saby_id=n.saby_id AND l.match_status='confirmed'
				AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded'
				AND l.unit_cost_rub IS NOT NULL AND l.channel_quotes<>'{}'::JSONB
			GROUP BY o.id,o.order_number,o.calculated_at,o.created_at
			ORDER BY o.calculated_at DESC NULLS LAST,o.created_at DESC,o.id DESC
			LIMIT 1
		) pricing ON TRUE
		ORDER BY CASE WHEN EXISTS (SELECT 1 FROM UNNEST(n.section_path) part
			WHERE LOWER(BTRIM(part)) IN (LOWER('Цветы'), LOWER('Цветы маркетплейс'), LOWER('Комнатные растения')))
			THEN 0 ELSE 1 END, n.section_path, n.name, n.saby_id, s.id
		LIMIT $4 OFFSET $5
	`, supplierID, query, folder, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query procurement product directory: %w", err)
	}
	defer rows.Close()
	items := make([]ProductDirectoryItem, 0)
	total := 0
	for rows.Next() {
		var item ProductDirectoryItem
		if err := rows.Scan(&item.VariantID, &item.SabyID, &item.SabyCode, &item.SabyArticle, &item.Name, &item.SabySection,
			&item.FolderID, &item.SectionPath, &item.SiteStatus,
			&item.Balance, &item.CurrentPriceRUB, &item.SupplierID, &item.SupplierName,
			&item.SupplierArticle, &item.AvailabilityStatus, &item.CheckAfter,
			&item.HollandArticle, &item.WBNmID, &item.WBVendorCode, &item.OzonOfferID,
			&item.WBArticles, &item.WBLegacyArticles,
			&item.OzonArticles, &item.OzonLegacyArticles,
			&item.MinimumOrderQty, &item.OrderMultiple,
			&item.Aliases, &item.AliasIDs, &item.SabySales, &item.SiteSales,
			&item.WBSales, &item.OzonSales, &item.SupplierCategory, &item.ExpectedUnitPrice,
			&item.PotDiameterCM, &item.HeightCM, &item.UnitsPerPackage,
			&item.LatestOrderID, &item.LatestOrderNumber, &item.LatestUnitCostRUB,
			&item.SuggestedMarketplaceRUB, &item.SuggestedMarketplaceStrikeRUB, &item.SuggestedWBRUB, &item.SuggestedOzonRUB, &total); err != nil {
			return nil, 0, fmt.Errorf("scan procurement product directory: %w", err)
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (store *PostgresStore) UpdateProduct(ctx context.Context, actor Actor, input ProductDirectoryUpdate) (ProductDirectoryItem, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ProductDirectoryItem{}, fmt.Errorf("begin update procurement product: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	input.SabyID = strings.TrimSpace(input.SabyID)
	var variantID int64
	if input.VariantID > 0 {
		if err := tx.QueryRow(ctx, `SELECT variant_id,saby_id FROM canonical_product_directory
			WHERE active AND variant_id=$1 LIMIT 1`, input.VariantID).Scan(&variantID, &input.SabyID); err != nil {
			return ProductDirectoryItem{}, ErrNotFound
		}
	} else {
		if input.SabyID == "" {
			return ProductDirectoryItem{}, ErrInvalidInput
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM saby_nomenclature WHERE saby_id=$1 AND missing_since IS NULL
		)`, input.SabyID).Scan(&exists); err != nil {
			return ProductDirectoryItem{}, fmt.Errorf("validate Saby mirror product: %w", err)
		}
		if !exists {
			return ProductDirectoryItem{}, ErrNotFound
		}
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO procurement_supplier_products (
			supplier_id, saby_id, canonical_variant_id, supplier_article, availability_status, check_after, unavailable_since,
			minimum_order_qty, order_multiple, updated_by
		) VALUES ($1, $2, NULLIF($9,0), $3, $4, NULLIF($5, '')::DATE,
			CASE WHEN $4 = 'temporarily_unavailable' THEN CURRENT_DATE ELSE NULL END, $6, $7, $8)
		ON CONFLICT (supplier_id, saby_id) DO UPDATE SET supplier_article = EXCLUDED.supplier_article,
			canonical_variant_id = EXCLUDED.canonical_variant_id,
			availability_status = EXCLUDED.availability_status, check_after = EXCLUDED.check_after,
			unavailable_since = CASE WHEN EXCLUDED.availability_status = 'temporarily_unavailable'
				THEN COALESCE(procurement_supplier_products.unavailable_since, CURRENT_DATE) ELSE NULL END,
			minimum_order_qty = EXCLUDED.minimum_order_qty, order_multiple = EXCLUDED.order_multiple,
			updated_by = EXCLUDED.updated_by, updated_at = CURRENT_TIMESTAMP
	`, input.SupplierID, input.SabyID, input.SupplierArticle, input.AvailabilityStatus, input.CheckAfter,
		input.MinimumOrderQty, input.OrderMultiple, actor.CustomerID, variantID)
	if err != nil {
		return ProductDirectoryItem{}, fmt.Errorf("upsert procurement supplier product: %w", err)
	}
	resolvedWBNmID := input.WBNmID
	if resolvedWBNmID == nil && strings.TrimSpace(input.WBVendorCode) != "" {
		// WB changes prices by numeric nmID, while a manager naturally enters
		// the seller article. Resolve that article against the already mirrored
		// WB catalogue, but only when it identifies exactly one card.
		if err := tx.QueryRow(ctx, `
			SELECT CASE WHEN COUNT(*)=1 THEN MIN(external_id)::BIGINT END
			FROM procurement_channel_products
			WHERE channel='wb' AND LOWER(BTRIM(article))=LOWER(BTRIM($1))
				AND external_id ~ '^[0-9]+$'
		`, input.WBVendorCode).Scan(&resolvedWBNmID); err != nil {
			return ProductDirectoryItem{}, fmt.Errorf("resolve Wildberries nmID from seller article: %w", err)
		}
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO procurement_product_channels (
			saby_id, holland_article, wb_nm_id, wb_vendor_code, ozon_offer_id, updated_by
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (saby_id) DO UPDATE SET holland_article = EXCLUDED.holland_article,
			wb_nm_id = COALESCE(EXCLUDED.wb_nm_id, procurement_product_channels.wb_nm_id),
			wb_vendor_code = EXCLUDED.wb_vendor_code,
			ozon_offer_id = EXCLUDED.ozon_offer_id, updated_by = EXCLUDED.updated_by,
			updated_at = CURRENT_TIMESTAMP
	`, input.SabyID, input.HollandArticle, resolvedWBNmID, input.WBVendorCode, input.OzonOfferID, actor.CustomerID)
	if err != nil {
		return ProductDirectoryItem{}, fmt.Errorf("upsert procurement product channels: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_supplier_aliases SET availability_status = $3,
			check_after = NULLIF($4, '')::DATE,
			canonical_variant_id = NULLIF($5,0),
			unavailable_since = CASE WHEN $3 = 'temporarily_unavailable' THEN COALESCE(unavailable_since, CURRENT_DATE) ELSE NULL END,
			updated_at = CURRENT_TIMESTAMP
		WHERE supplier_id = $1 AND matched_saby_id = $2
	`, input.SupplierID, input.SabyID, input.AvailabilityStatus, input.CheckAfter, variantID); err != nil {
		return ProductDirectoryItem{}, fmt.Errorf("sync procurement alias availability: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.product.update", "procurement_product", input.SupplierID, input); err != nil {
		return ProductDirectoryItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ProductDirectoryItem{}, fmt.Errorf("commit procurement product update: %w", err)
	}
	items, err := store.ListProducts(ctx, input.SupplierID, input.SabyID)
	if err != nil || len(items) == 0 {
		return ProductDirectoryItem{}, err
	}
	return items[0], nil
}

func (store *PostgresStore) AssignSupplier(ctx context.Context, actor Actor, sabyID string, supplierID int64) error {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin assign procurement supplier: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	command, err := tx.Exec(ctx, `
		INSERT INTO procurement_supplier_products (supplier_id, saby_id, updated_by)
		SELECT s.id, n.saby_id, $3
		FROM procurement_suppliers s CROSS JOIN saby_nomenclature n
		WHERE s.id=$1 AND s.active AND n.saby_id=$2 AND n.missing_since IS NULL
		ON CONFLICT (supplier_id, saby_id) DO UPDATE SET updated_by=$3, updated_at=CURRENT_TIMESTAMP
	`, supplierID, sabyID, actor.CustomerID)
	if err != nil {
		return fmt.Errorf("link procurement supplier: %w", err)
	}
	if command.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO procurement_product_channels (saby_id, preferred_supplier_id, updated_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (saby_id) DO UPDATE SET preferred_supplier_id=EXCLUDED.preferred_supplier_id,
			updated_by=EXCLUDED.updated_by, updated_at=CURRENT_TIMESTAMP
	`, sabyID, supplierID, actor.CustomerID); err != nil {
		return fmt.Errorf("prefer procurement supplier: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.supplier.assign", "procurement_supplier", supplierID, map[string]any{"sabyId": sabyID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpdateAvailability помечает наличие у поставщика. Ключ — пара
// поставщик+товар: раньше статус жил на алиасе, и товар, чьё название ни
// разу не встретилось в разобранном PDF, пометить было нечем.
//
// Алиасы того же товара обновляем следом, чтобы очередь сопоставления не
// показывала вчерашнюю правду, но читаем мы теперь только пару.
func (store *PostgresStore) UpdateAvailability(ctx context.Context, actor Actor, input AvailabilityUpdate) (AvailabilityItem, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return AvailabilityItem{}, fmt.Errorf("begin update procurement availability: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	action := map[string]string{"available": "marked_available", "temporarily_unavailable": "marked_unavailable", "check": "scheduled_check", "discontinued": "discontinued"}[input.Status]
	command, err := tx.Exec(ctx, `
		INSERT INTO procurement_supplier_products (
			supplier_id, saby_id, canonical_variant_id,availability_status, check_after, unavailable_since, updated_by,
			availability_reason,availability_comment,availability_last_action,availability_last_action_at
		)
		SELECT $1, $2,directory.variant_id,$3, NULLIF($4, '')::DATE,
			CASE WHEN $3 = 'temporarily_unavailable' THEN CURRENT_DATE ELSE NULL END, $5,$6,$7,$8,CURRENT_TIMESTAMP
		FROM canonical_product_directory directory
		WHERE directory.saby_id=$2 AND directory.active
			AND EXISTS (SELECT 1 FROM procurement_suppliers WHERE id = $1)
		ON CONFLICT (supplier_id, saby_id) DO UPDATE SET
			canonical_variant_id=EXCLUDED.canonical_variant_id,
			availability_status = EXCLUDED.availability_status,
			check_after = EXCLUDED.check_after,
				unavailable_since = CASE WHEN EXCLUDED.availability_status = 'temporarily_unavailable'
					THEN COALESCE(procurement_supplier_products.unavailable_since, CURRENT_DATE) ELSE NULL END,
				availability_reason=EXCLUDED.availability_reason,availability_comment=EXCLUDED.availability_comment,
				availability_last_action=EXCLUDED.availability_last_action,availability_last_action_at=CURRENT_TIMESTAMP,
				updated_by = EXCLUDED.updated_by, updated_at = CURRENT_TIMESTAMP
	`, input.SupplierID, input.SabyID, input.Status, input.CheckAfter, actor.CustomerID, input.Reason, input.Comment, action)
	if err != nil {
		return AvailabilityItem{}, fmt.Errorf("update procurement availability: %w", err)
	}
	if command.RowsAffected() == 0 {
		return AvailabilityItem{}, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_supplier_aliases SET availability_status = $3,
			check_after = NULLIF($4, '')::DATE,
			unavailable_since = CASE WHEN $3 = 'temporarily_unavailable'
				THEN COALESCE(unavailable_since, CURRENT_DATE) ELSE NULL END,
			updated_at = CURRENT_TIMESTAMP
		WHERE supplier_id = $1 AND matched_saby_id = $2
	`, input.SupplierID, input.SabyID, input.Status, input.CheckAfter); err != nil {
		return AvailabilityItem{}, fmt.Errorf("sync procurement alias availability: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO procurement_supplier_availability_events(supplier_id,saby_id,status,reason,comment,check_after,created_by)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::DATE,$7)`, input.SupplierID, input.SabyID, input.Status, input.Reason, input.Comment, input.CheckAfter, actor.CustomerID); err != nil {
		return AvailabilityItem{}, fmt.Errorf("record procurement availability action: %w", err)
	}
	var item AvailabilityItem
	if err := tx.QueryRow(ctx, `
		SELECT sp.supplier_id, s.name, sp.saby_id, COALESCE(n.name, ''),
			COALESCE(sp.supplier_article, ''), sp.availability_status,
			COALESCE(sp.check_after::TEXT, ''), COALESCE(sp.unavailable_since::TEXT, ''),
				COALESCE(n.balance, 0),sp.availability_reason,sp.availability_comment,
				sp.availability_last_action,sp.availability_last_action_at,
				(sp.availability_status IN('check','temporarily_unavailable') AND (sp.check_after IS NULL OR sp.check_after<=CURRENT_DATE))
		FROM procurement_supplier_products sp
		JOIN procurement_suppliers s ON s.id = sp.supplier_id
		LEFT JOIN saby_nomenclature n ON n.saby_id = sp.saby_id
		WHERE sp.supplier_id = $1 AND sp.saby_id = $2
	`, input.SupplierID, input.SabyID).Scan(&item.SupplierID, &item.SupplierName, &item.SabyID,
		&item.Name, &item.SupplierArticle, &item.Status, &item.CheckAfter,
		&item.UnavailableSince, &item.Balance, &item.Reason, &item.Comment, &item.LastAction,
		&item.LastActionAt, &item.Due); errors.Is(err, pgx.ErrNoRows) {
		return AvailabilityItem{}, ErrNotFound
	} else if err != nil {
		return AvailabilityItem{}, fmt.Errorf("load procurement availability: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.availability.update", "procurement_supplier_product", input.SupplierID, item); err != nil {
		return AvailabilityItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AvailabilityItem{}, fmt.Errorf("commit procurement availability: %w", err)
	}
	return item, nil
}

// SetExclusion stores the replenishment decision across suppliers.
func (store *PostgresStore) SetExclusion(ctx context.Context, actor Actor, input ExclusionUpdate) error {
	sabyIDs := input.SabyIDs
	if input.SabyID != "" {
		sabyIDs = []string{input.SabyID}
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin procurement exclusion: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if input.Excluded {
		command, err := tx.Exec(ctx, `
			INSERT INTO procurement_excluded_products (saby_id, reason, updated_by)
			SELECT saby_id, $2, $3 FROM saby_nomenclature WHERE saby_id = ANY($1::TEXT[]) ORDER BY saby_id
			ON CONFLICT (saby_id) DO UPDATE SET reason = EXCLUDED.reason,
				excluded_at = CURRENT_TIMESTAMP, updated_by = EXCLUDED.updated_by
		`, sabyIDs, input.Reason, actor.CustomerID)
		if err != nil {
			return fmt.Errorf("insert procurement exclusion: %w", err)
		}
		if command.RowsAffected() != int64(len(sabyIDs)) {
			return ErrNotFound
		}
	} else if _, err := tx.Exec(ctx,
		`DELETE FROM procurement_excluded_products WHERE saby_id = ANY($1::TEXT[])`, sabyIDs); err != nil {
		return fmt.Errorf("delete procurement exclusion: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.exclusion.update", "procurement_excluded_product", 0, input); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit procurement exclusion: %w", err)
	}
	return nil
}
func (store *PostgresStore) PrepareBatch(ctx context.Context, actor Actor, orderID int64, kind string, channels []string) (ActionBatch, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ActionBatch{}, fmt.Errorf("begin prepare procurement batch: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM procurement_orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return ActionBatch{}, ErrNotFound
	} else if err != nil {
		return ActionBatch{}, fmt.Errorf("lock procurement order for batch: %w", err)
	}
	if kind == "prices" && len(channels) == 1 && oneOf(channels[0], "wb", "ozon") && status == "received" {
		settings, err := loadPricingSettings(ctx, tx)
		if err != nil {
			return ActionBatch{}, err
		}
		if settings.Economics.Unified != nil && settings.Economics.Unified.Enabled {
			batchID, err := prepareUnifiedPriceBatch(ctx, tx, actor, orderID, settings, channels[0])
			if err != nil {
				return ActionBatch{}, err
			}
			if err = tx.Commit(ctx); err != nil {
				return ActionBatch{}, err
			}
			return store.batchByID(ctx, orderID, batchID)
		}
	}
	receiptScope := ""
	switch kind {
	case "receipt":
		receiptScope = "regular"
	case "mix_receipt":
		receiptScope = "mixes"
	}
	if receiptScope != "" {
		existing, err := preparedReceipt(ctx, tx, orderID, receiptScope)
		if err != nil {
			return ActionBatch{}, err
		}
		if existing != 0 {
			if err = tx.Commit(ctx); err != nil {
				return ActionBatch{}, err
			}
			return store.batchByID(ctx, orderID, existing)
		}
	}
	if status != "ready_to_receive" {
		return ActionBatch{}, ErrInvalidInput
	}
	if receiptScope != "" {
		if err := checkReceivingComplete(ctx, tx, orderID, receiptScope); err != nil {
			return ActionBatch{}, err
		}
		regularGaps, mixGaps, err := receiptCardGaps(ctx, tx, orderID)
		if err != nil {
			return ActionBatch{}, err
		}
		if (receiptScope == "regular" && regularGaps > 0) || (receiptScope == "mixes" && mixGaps > 0) {
			return ActionBatch{}, &UserFacingError{Message: "У части карточек сайта нет связи с СБИС. Свяжите карточки перед подготовкой поступления в СБИС."}
		}
	}
	var priceOmissions []PriceOmission
	if kind == "prices" {
		if priceOmissions, err = savedMarketplacePriceOmissions(ctx, tx, orderID, channels); err != nil {
			return ActionBatch{}, err
		}
		if err := validatePriceQuotes(ctx, tx, orderID, channels, 0); err != nil {
			return ActionBatch{}, err
		}
	}
	batchChannel := ""
	if kind == "prices" && len(channels) == 1 {
		batchChannel = channels[0]
	}
	var batchID int64
	var existingID int64
	var existingStatus string
	err = tx.QueryRow(ctx, `
		SELECT id, status FROM procurement_action_batches
		WHERE procurement_order_id = $1 AND kind = $2 AND status NOT IN ('cancelled', 'completed')
			AND (channel = $3 OR channel = '' OR $3 = '')
		ORDER BY id DESC LIMIT 1 FOR UPDATE
	`, orderID, kind, batchChannel).Scan(&existingID, &existingStatus)
	if err == nil && oneOf(existingStatus, "approved", "processing") {
		return ActionBatch{}, &UserFacingError{Message: "Для этой закупки уже выполняется пакет " + map[string]string{"receipt": "поступления", "mix_receipt": "поступления миксов", "prices": "изменения цен"}[kind] + ". Дождитесь его завершения или повторите ошибки в открытом пакете."}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ActionBatch{}, fmt.Errorf("lock procurement action batch: %w", err)
	}
	if existingID > 0 {
		if _, err := tx.Exec(ctx, `UPDATE procurement_action_batches SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP WHERE id = $1`, existingID); err != nil {
			return ActionBatch{}, fmt.Errorf("cancel stale procurement action batch: %w", err)
		}
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_action_batches (
			procurement_order_id, kind, channel, created_by, calculation_version, calculated_at
		) SELECT id, $2, $3, $4, calculation_version, calculated_at
		FROM procurement_orders WHERE id = $1 RETURNING id
	`, orderID, kind, batchChannel, actor.CustomerID).Scan(&batchID)
	if err != nil {
		return ActionBatch{}, fmt.Errorf("create procurement action batch: %w", err)
	}
	if len(priceOmissions) > 0 {
		encoded, err := json.Marshal(priceOmissions)
		if err != nil {
			return ActionBatch{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE procurement_action_batches SET price_omissions=$2 WHERE id=$1`, batchID, encoded); err != nil {
			return ActionBatch{}, err
		}
	}
	if receiptScope != "" {
		var inserted pgconn.CommandTag
		inserted, err = tx.Exec(ctx, `
			WITH receipt_lines AS (
				SELECT MIN(l.id) AS id, o.id AS order_id, o.order_number,
					supplier.name AS supplier_name, supplier.tax_id AS supplier_tax_id, supplier.kpp AS supplier_kpp,
					n.saby_id, COALESCE(NULLIF(n.code, ''), n.saby_id) AS code,
					COALESCE(NULLIF(n.name, ''), MAX(l.raw_name)) AS name,
					n.balance::INTEGER AS old_balance,
					(SUM(COALESCE(l.unit_cost_rub, l.purchase_unit_rub, l.unit_price, l.expected_unit_price, 0) * COALESCE(l.invoiced_qty,l.ordered_qty)) / NULLIF(SUM(COALESCE(l.invoiced_qty,l.ordered_qty)),0))::DOUBLE PRECISION AS unit_cost,
					SUM(COALESCE(l.invoiced_qty, l.ordered_qty))::INTEGER AS quantity
				FROM procurement_order_lines l
				JOIN procurement_orders o ON o.id = l.procurement_order_id
				JOIN procurement_suppliers supplier ON supplier.id = o.supplier_id
				LEFT JOIN canonical_product_directory d ON d.variant_id=l.canonical_variant_id
				JOIN saby_nomenclature n ON n.saby_id=COALESCE(NULLIF(d.saby_id,''),l.saby_id) AND n.missing_since IS NULL
				WHERE l.procurement_order_id = $2 AND l.match_status = 'confirmed'
					AND (l.receiving_parent_line_id IS NOT NULL)=($3::text='mixes')
					AND COALESCE(l.invoiced_qty,l.ordered_qty)>0 AND l.receiving_mode='catalog'
					AND NOT l.invoice_excluded
					AND l.reconciliation_status<>'superseded'
				GROUP BY o.id, o.order_number, supplier.name, supplier.tax_id, supplier.kpp,
					n.saby_id, n.code, n.name, n.balance
			)
			INSERT INTO procurement_action_items (
				batch_id, procurement_order_line_id, channel, external_article, new_value, quantity, payload
			)
			SELECT $1, MIN(id), 'saby_receipt', CASE WHEN $3='mixes' THEN order_id::TEXT||'-mix' ELSE order_id::TEXT END, 0, SUM(quantity)::INTEGER,
				jsonb_build_object(
					'orderId', order_id,
					'orderNumber', order_number,
					'receiptScope', $3,
					'supplier', jsonb_build_object('name', supplier_name, 'taxId', supplier_tax_id, 'kpp', supplier_kpp),
					'lines', jsonb_agg(jsonb_build_object(
						'sabyId', saby_id, 'code', code, 'name', name, 'quantity', quantity, 'unitCost', unit_cost,
						'oldBalance', old_balance, 'newBalance', old_balance + quantity
					) ORDER BY id)
				)
			FROM receipt_lines
			GROUP BY order_id, order_number, supplier_name, supplier_tax_id, supplier_kpp
		`, batchID, orderID, receiptScope)
		if err == nil && inserted.RowsAffected() == 0 {
			return ActionBatch{}, &UserFacingError{Message: "Нет позиций для этого поступления."}
		}
	} else {
		// Один товар СБИС может встретиться в накладной несколько раз с
		// разной закупочной ценой. Для продажи безопасно брать максимальную
		// рассчитанную цену: так дешёвая строка не заставит продавать более
		// дорогую поставку в убыток и Ozon не получит две команды на один SKU.
		_, err = tx.Exec(ctx, `
			WITH products AS (
				SELECT canonical_variant_id,
					MIN(id) AS line_id, MAX(proposed_retail_rub) AS retail,BOOL_OR(retail_override_rub IS NOT NULL) AS manual_retail,
					MAX((channel_quotes->'wb'->>'priceRub')::BIGINT) AS wb,BOOL_OR((channel_quotes->'wb'->>'manual')::BOOLEAN) AS manual_wb,
                    MAX((channel_quotes->'ozon'->>'priceRub')::BIGINT) AS ozon,BOOL_OR((channel_quotes->'ozon'->>'manual')::BOOLEAN) AS manual_ozon,
                    MAX((channel_quotes->'site'->>'breakEvenRub')::BIGINT) AS site_floor,
                    MAX((channel_quotes->'wb'->>'breakEvenRub')::BIGINT) AS wb_floor,
                    MAX((channel_quotes->'ozon'->>'breakEvenRub')::BIGINT) AS ozon_floor,
					MAX(baseline_site_price_minor) AS baseline_site_price_minor
				FROM procurement_order_lines
				WHERE procurement_order_id = $2 AND match_status = 'confirmed'
					AND NOT invoice_excluded AND reconciliation_status<>'superseded'
					AND canonical_variant_id IS NOT NULL AND proposed_retail_rub IS NOT NULL
				GROUP BY canonical_variant_id
			)
			INSERT INTO procurement_action_items (
				batch_id, procurement_order_line_id, channel, external_article, old_value, new_value, compare_at_value
			)
			SELECT $1, p.line_id, channel.name,
				CASE channel.name
					WHEN 'wb' THEN COALESCE(directory.wb_nm_ids[1], '')
					WHEN 'ozon' THEN COALESCE(directory.ozon_articles[1], '')
					ELSE pv.sku END,
				CASE channel.name
					WHEN 'site' THEN COALESCE(pv.base_price_minor, 0)::NUMERIC / 100
					WHEN 'wb' THEN wb_product.current_price
					WHEN 'ozon' THEN ozon_product.current_price
					ELSE NULL
				END,
				CASE channel.name WHEN 'wb' THEN p.wb WHEN 'ozon' THEN p.ozon ELSE p.retail END,
                NULL
			FROM products p
			LEFT JOIN canonical_product_directory directory ON directory.variant_id=p.canonical_variant_id
			JOIN product_variants pv ON pv.id = p.canonical_variant_id
			LEFT JOIN procurement_channel_products wb_product
				ON wb_product.channel = 'wb'
				AND wb_product.external_id = directory.wb_nm_ids[1]
			LEFT JOIN procurement_channel_products ozon_product
				ON ozon_product.channel = 'ozon'
				AND ozon_product.external_id = directory.ozon_articles[1]
			CROSS JOIN (VALUES ('site'), ('wb'), ('ozon')) AS channel(name)
				WHERE channel.name = ANY($3::TEXT[])
				AND (channel.name='site' OR (directory.active AND pv.marketplace_scope<>'site_only'
					AND CASE channel.name WHEN 'wb' THEN COALESCE(directory.wb_nm_ids[1],'') ELSE COALESCE(directory.ozon_articles[1],'') END<>''
					AND NOT EXISTS (SELECT 1 FROM procurement_action_batches b CROSS JOIN LATERAL jsonb_array_elements(b.price_omissions) skipped
						WHERE b.id=$1 AND skipped->>'channel'=channel.name AND (skipped->>'variantId')::bigint=p.canonical_variant_id)))
				AND p.canonical_variant_id IS NOT NULL
                AND (CASE channel.name WHEN 'wb' THEN p.wb WHEN 'ozon' THEN p.ozon ELSE p.retail END)>0
                AND (CASE channel.name
                  WHEN 'wb' THEN (p.manual_wb AND p.wb IS DISTINCT FROM wb_product.current_price) OR wb_product.current_price IS NULL OR wb_product.current_price<=p.wb_floor OR ABS(p.wb-wb_product.current_price)>wb_product.current_price*(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1)
                  WHEN 'ozon' THEN (p.manual_ozon AND p.ozon IS DISTINCT FROM ozon_product.current_price) OR ozon_product.current_price IS NULL OR ozon_product.current_price<=p.ozon_floor OR ABS(p.ozon-ozon_product.current_price)>ozon_product.current_price*(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1)
                  ELSE (p.manual_retail AND p.retail::NUMERIC<>pv.base_price_minor::NUMERIC/100) OR pv.base_price_minor<=p.site_floor*100 OR ABS(p.retail::NUMERIC-pv.base_price_minor::NUMERIC/100)>(pv.base_price_minor::NUMERIC/100)*(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1) END)
		`, batchID, orderID, channels)
		if err == nil {
			_, err = tx.Exec(ctx, `
				UPDATE procurement_action_items SET error_message = CASE
					WHEN channel='wb' AND external_article='' THEN
						'Не найден WB nmID. Артикул продавца сохранён, но карточка ещё не сопоставилась с зеркалом Wildberries.'
					WHEN channel='ozon' AND external_article='' THEN
						'Не заполнен Ozon offer_id для этого товара.'
					ELSE error_message END
				WHERE batch_id=$1 AND external_article='' AND channel IN ('wb','ozon')
			`, batchID)
		}
		if err == nil && containsString(channels, "saby_price") {
			_, err = tx.Exec(ctx, `
				WITH products AS (
					SELECT MIN(l.id) AS id, l.saby_id, MAX(l.canonical_variant_id) AS variant_id,
						MAX(l.proposed_retail_rub) AS new_price,BOOL_OR(l.retail_override_rub IS NOT NULL) AS manual_retail,
                        MAX((l.channel_quotes->'site'->>'breakEvenRub')::BIGINT) AS site_floor,
						MAX(l.baseline_site_price_minor) AS baseline_site_price_minor
					FROM procurement_order_lines l
					WHERE l.procurement_order_id = $2 AND l.match_status = 'confirmed'
						AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded'
						AND l.saby_id IS NOT NULL AND l.proposed_retail_rub IS NOT NULL
					GROUP BY l.saby_id
				), eligible AS (
					SELECT p.id, p.saby_id, COALESCE(NULLIF(n.code, ''), p.saby_id) AS code,
						n.name, n.price_minor::NUMERIC / 100 AS old_price, p.new_price
					FROM products p
					JOIN saby_nomenclature n ON n.saby_id = p.saby_id
					JOIN product_variants pv ON pv.id = p.variant_id
					WHERE (p.manual_retail AND p.new_price*100 IS DISTINCT FROM COALESCE(p.baseline_site_price_minor,pv.base_price_minor)) OR COALESCE(p.baseline_site_price_minor,pv.base_price_minor) <= COALESCE(p.site_floor,0)*100
						OR ABS(p.new_price::NUMERIC - COALESCE(p.baseline_site_price_minor,pv.base_price_minor)::NUMERIC / 100)
							> (COALESCE(p.baseline_site_price_minor,pv.base_price_minor)::NUMERIC / 100) *
								(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1)
				)
				INSERT INTO procurement_action_items (
					batch_id, procurement_order_line_id, channel, external_article,
					old_value, new_value, payload
				)
				SELECT $1, MIN(id), 'saby_price', $2::TEXT, MIN(old_price), 0,
					jsonb_build_object(
						'orderId', $2,
						'lines', jsonb_agg(jsonb_build_object(
							'sabyId', saby_id, 'code', code, 'name', name,
							'oldPrice', old_price, 'newPrice', new_price
						) ORDER BY id)
					)
				FROM eligible
				HAVING COUNT(*) > 0
			`, batchID, orderID)
		}
		if err == nil && containsString(channels, "avito") {
			_, err = tx.Exec(ctx, `
				WITH changed_variants AS (
					SELECT line.canonical_variant_id variant_id,MAX(line.proposed_retail_rub) new_price
					FROM procurement_order_lines line
					JOIN product_variants changed_variant ON changed_variant.id=line.canonical_variant_id
					WHERE line.procurement_order_id=$2 AND line.proposed_retail_rub IS NOT NULL
						AND line.match_status='confirmed' AND NOT line.invoice_excluded
						AND line.reconciliation_status<>'superseded'
						AND ((line.retail_override_rub IS NOT NULL AND line.proposed_retail_rub*100 IS DISTINCT FROM COALESCE(line.baseline_site_price_minor,changed_variant.base_price_minor)) OR COALESCE(line.baseline_site_price_minor,changed_variant.base_price_minor) <= COALESCE((line.channel_quotes->'site'->>'breakEvenRub')::BIGINT,0)*100
							OR ABS(line.proposed_retail_rub::NUMERIC - COALESCE(line.baseline_site_price_minor,changed_variant.base_price_minor)::NUMERIC/100)
							> (COALESCE(line.baseline_site_price_minor,changed_variant.base_price_minor)::NUMERIC/100) *
								(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1))
					GROUP BY line.canonical_variant_id
				), fresh_stock AS (
					SELECT v.id variant_id,GREATEST(i.available_qty-i.reserved_qty,0) qty
					FROM product_variants v
					JOIN products p ON p.id=v.product_id AND 'stock'=ANY(p.saby_fields)
					JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
					JOIN order_sale_inventory i ON i.variant_id=v.id AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'
					JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
					WHERE v.is_active<>0 AND v.archived_at IS NULL
				), affected AS (
					SELECT DISTINCT lp.item_id FROM changed_variants c
					JOIN product_variants v ON v.id=c.variant_id AND v.is_active<>0
					JOIN fresh_stock f ON f.variant_id=v.id AND f.qty>0
					JOIN avito_listing_products lp ON lp.product_id=v.product_id
				), prices AS (
					SELECT a.item_id,MIN(CASE WHEN f.qty>0 THEN COALESCE(cv.new_price,v.base_price_minor::NUMERIC/100) END) new_price,
						(SELECT MIN(id) FROM procurement_order_lines WHERE procurement_order_id=$2) line_id
					FROM affected a JOIN avito_listing_products lp ON lp.item_id=a.item_id
					JOIN product_variants v ON v.product_id=lp.product_id AND v.is_active<>0 AND v.archived_at IS NULL
					LEFT JOIN fresh_stock f ON f.variant_id=v.id
					LEFT JOIN changed_variants cv ON cv.variant_id=v.id
					GROUP BY a.item_id
					HAVING COUNT(*)=COUNT(f.variant_id)
				)
				INSERT INTO procurement_action_items(batch_id,procurement_order_line_id,channel,external_article,old_value,new_value)
				SELECT $1,p.line_id,'avito',p.item_id,al.remote_price_minor::NUMERIC/100,p.new_price
				FROM prices p JOIN avito_listings al ON al.item_id=p.item_id
				WHERE p.new_price IS NOT NULL
			`, batchID, orderID)
		}
	}
	if err != nil {
		return ActionBatch{}, fmt.Errorf("fill procurement action batch: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.batch.prepare", "procurement_action_batch", batchID, map[string]any{"kind": kind, "channels": channels}); err != nil {
		return ActionBatch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ActionBatch{}, fmt.Errorf("commit procurement action batch: %w", err)
	}
	batches, err := store.listBatches(ctx, orderID)
	if err != nil {
		return ActionBatch{}, err
	}
	for _, batch := range batches {
		if batch.ID == batchID {
			return batch, nil
		}
	}
	return ActionBatch{}, ErrNotFound
}

const externalPriceGuardQuery = `
		WITH expected AS (
			SELECT line.canonical_variant_id AS variant_id,
				MAX(line.proposed_retail_rub) AS proposed_price
			FROM procurement_order_lines line
			JOIN product_variants pv ON pv.id=line.canonical_variant_id
			WHERE line.procurement_order_id=$2 AND line.match_status='confirmed'
				AND NOT line.invoice_excluded AND line.reconciliation_status<>'superseded'
				AND line.proposed_retail_rub IS NOT NULL
				AND ((line.retail_override_rub IS NOT NULL AND line.proposed_retail_rub*100 IS DISTINCT FROM COALESCE(line.baseline_site_price_minor,pv.base_price_minor)) OR COALESCE(line.baseline_site_price_minor,pv.base_price_minor) <= COALESCE((line.channel_quotes->'site'->>'breakEvenRub')::BIGINT,0)*100
					OR ABS(line.proposed_retail_rub::NUMERIC - COALESCE(line.baseline_site_price_minor,pv.base_price_minor)::NUMERIC/100)
						> (COALESCE(line.baseline_site_price_minor,pv.base_price_minor)::NUMERIC/100) *
						(SELECT price_change_threshold FROM procurement_pricing_settings WHERE id=1))
			GROUP BY line.canonical_variant_id
		)
		SELECT COUNT(*) FROM expected e
		JOIN product_variants pv ON pv.id=e.variant_id
		WHERE EXISTS (SELECT 1 FROM procurement_action_items external
			WHERE external.batch_id=$1 AND external.channel IN ('saby_price','wb','ozon')
				AND (external.channel='saby_price' OR external.procurement_order_line_id IN (
					SELECT id FROM procurement_order_lines WHERE procurement_order_id=$2 AND canonical_variant_id=e.variant_id)))
			AND (pv.base_price_minor IS DISTINCT FROM ROUND(e.proposed_price*100)::BIGINT
				OR NOT EXISTS (
					SELECT 1 FROM procurement_action_items site
					JOIN procurement_order_lines site_line ON site_line.id=site.procurement_order_line_id
					JOIN procurement_action_batches site_batch ON site_batch.id=site.batch_id
					WHERE site.channel='site' AND site.status='completed'
						AND site_line.canonical_variant_id=e.variant_id
						AND site_batch.procurement_order_id=$2
						AND site_batch.calculation_version IS NOT DISTINCT FROM
							(SELECT calculation_version FROM procurement_action_batches WHERE id=$1)
						AND site.new_value=e.proposed_price))
	`

func (store *PostgresStore) ApproveBatch(ctx context.Context, actor Actor, batchID int64, configured map[string]bool, includeMeasurements ...bool) (ActionBatch, error) {
	combined := len(includeMeasurements) > 0 && includeMeasurements[0]
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ActionBatch{}, fmt.Errorf("begin approve procurement batch: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var orderID int64
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT procurement_order_id FROM procurement_action_batches WHERE id = $1
	`, batchID).Scan(&orderID); errors.Is(err, pgx.ErrNoRows) {
		return ActionBatch{}, ErrNotFound
	} else if err != nil {
		return ActionBatch{}, fmt.Errorf("load procurement batch: %w", err)
	}
	var unified bool
	if err := tx.QueryRow(ctx, `SELECT unified_price_snapshot IS NOT NULL FROM procurement_action_batches WHERE id=$1`, batchID).Scan(&unified); err != nil {
		return ActionBatch{}, err
	}
	if unified {
		if err := store.approveUnifiedPriceBatch(ctx, tx, actor, batchID, configured); err != nil {
			return ActionBatch{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return ActionBatch{}, err
		}
		return store.batchByID(ctx, orderID, batchID)
	}
	var staleCalculation bool
	var orderStatus string
	if err := tx.QueryRow(ctx, `
		SELECT batch.calculation_version IS DISTINCT FROM orders.calculation_version, orders.status
		FROM procurement_action_batches batch
		JOIN procurement_orders orders ON orders.id=batch.procurement_order_id
		WHERE batch.id=$1 FOR UPDATE OF orders
	`, batchID).Scan(&staleCalculation, &orderStatus); err != nil {
		return ActionBatch{}, fmt.Errorf("check procurement calculation version: %w", err)
	}
	if staleCalculation {
		return ActionBatch{}, &UserFacingError{Message: "Закупка пересчитана после подготовки цен. Подготовьте предложение заново."}
	}
	if err := tx.QueryRow(ctx, `SELECT status FROM procurement_action_batches WHERE id=$1 FOR UPDATE`, batchID).Scan(&status); err != nil {
		return ActionBatch{}, fmt.Errorf("lock procurement batch: %w", err)
	}
	if status != "draft" {
		if combined && oneOf(status, "processing", "completed", "partially_completed") {
			var alreadyApproved bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM admin_audit_log
  WHERE entity_type='procurement_action_batch' AND entity_id=$1::bigint::text AND action='procurement.batch.approve'
    AND after_data->>'includeMeasurements'='true')`, batchID).Scan(&alreadyApproved); err != nil {
				return ActionBatch{}, err
			}
			if alreadyApproved {
				if err := tx.Commit(ctx); err != nil {
					return ActionBatch{}, err
				}
				return store.batchByID(ctx, orderID, batchID)
			}
		}
		return ActionBatch{}, ErrInvalidInput
	}
	var batchKind, batchChannel string
	var requested []string
	if err := tx.QueryRow(ctx, `SELECT kind,channel,ARRAY(SELECT DISTINCT channel FROM procurement_action_items WHERE batch_id=$1 AND channel IN('site','wb','ozon','saby_price')) FROM procurement_action_batches WHERE id=$1`, batchID).Scan(&batchKind, &batchChannel, &requested); err != nil {
		return ActionBatch{}, err
	}
	if oneOf(batchKind, "receipt", "mix_receipt") {
		current, err := receiptRecheckStillCurrent(ctx, tx, batchID)
		if err != nil {
			return ActionBatch{}, err
		}
		if !current || orderStatus != "ready_to_receive" {
			return ActionBatch{}, &UserFacingError{Message: "Состав закупки изменился. Подготовьте поступление заново."}
		}
	}
	if batchKind == "prices" {
		if err := validatePriceQuotes(ctx, tx, orderID, requested, batchID); err != nil {
			return ActionBatch{}, err
		}
	}
	if combined {
		if batchKind != "prices" || !oneOf(batchChannel, "site", "saby_price", "wb", "ozon", "avito") || !oneOf(orderStatus, "ready_to_receive", "received") {
			return ActionBatch{}, ErrInvalidInput
		}
		// Catalogue changes lock the parent product before any variants.
		if err := lockProcurementCatalogueProducts(ctx, tx, orderID); err != nil {
			return ActionBatch{}, err
		}
	}
	// A channel button may be pressed only after the matching site proposal
	// from this calculation was approved. Lock the order and its variants so a
	// concurrent recalculation or manual site edit cannot pass this check while
	// the external actions are being queued.
	rows, err := tx.Query(ctx, `
		SELECT pv.id FROM product_variants pv
		WHERE EXISTS (SELECT 1 FROM procurement_order_lines line
			WHERE line.canonical_variant_id=pv.id AND line.procurement_order_id=$1)
		ORDER BY pv.id FOR UPDATE OF pv
	`, orderID)
	if err != nil {
		return ActionBatch{}, fmt.Errorf("lock procurement site prices: %w", err)
	}
	for rows.Next() {
		var variantID int64
		if err := rows.Scan(&variantID); err != nil {
			rows.Close()
			return ActionBatch{}, fmt.Errorf("lock procurement site price: %w", err)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ActionBatch{}, fmt.Errorf("lock procurement site prices: %w", err)
	}
	var unapprovedExternalPrices int
	if err := tx.QueryRow(ctx, externalPriceGuardQuery, batchID, orderID).Scan(&unapprovedExternalPrices); err != nil {
		return ActionBatch{}, fmt.Errorf("check approved site price before channel publication: %w", err)
	}
	if unapprovedExternalPrices > 0 {
		return ActionBatch{}, &UserFacingError{Message: "Сначала утвердите соответствующую цену сайта, затем отдельно подтвердите цену канала. Если цена сайта изменилась, пересчитайте закупку."}
	}
	var changedMarketplaceLinks int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items item
		JOIN procurement_order_lines line ON line.id=item.procurement_order_line_id
		LEFT JOIN canonical_product_directory directory ON directory.variant_id=line.canonical_variant_id
		WHERE item.batch_id=$1 AND item.channel IN ('wb','ozon') AND item.external_article<>''
			AND item.external_article IS DISTINCT FROM CASE item.channel
				WHEN 'wb' THEN COALESCE(directory.wb_nm_ids[1],'')
				ELSE COALESCE(directory.ozon_articles[1],'') END`, batchID).Scan(&changedMarketplaceLinks); err != nil {
		return ActionBatch{}, fmt.Errorf("check marketplace link before price approval: %w", err)
	}
	if changedMarketplaceLinks > 0 {
		return ActionBatch{}, &UserFacingError{Message: "Связь товара с площадкой изменилась. Подготовьте предложение цены заново."}
	}
	// A later manual edit must not be overwritten by a stale invoice proposal.
	var staleSitePrices int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM procurement_action_items item
		JOIN procurement_order_lines line ON line.id=item.procurement_order_line_id
		JOIN product_variants pv ON pv.id=line.canonical_variant_id
		WHERE item.batch_id=$1 AND item.channel='site'
			AND line.baseline_site_price_minor IS NOT NULL
			AND pv.base_price_minor IS DISTINCT FROM line.baseline_site_price_minor
	`, batchID).Scan(&staleSitePrices); err != nil {
		return ActionBatch{}, fmt.Errorf("check procurement site price baseline: %w", err)
	}
	if staleSitePrices > 0 {
		return ActionBatch{}, &UserFacingError{Message: "Цена на сайте изменилась после расчёта закупки. Пересчитайте закупку перед утверждением цены сайта."}
	}
	scheduledVariants := 0
	if batchKind == "prices" && batchChannel == "site" {
		ids, e := PricePublicationVariants(ctx, tx, orderID)
		if e != nil {
			return ActionBatch{}, e
		}
		scheduledVariants = len(ids)
		if _, e = tx.Exec(ctx, "UPDATE marketplace_price_checks SET due_at='-infinity' WHERE variant_id=ANY($1)", ids); e != nil {
			return ActionBatch{}, e
		}
	}
	measurements := 0
	if combined {
		switch batchChannel {
		case "site":
			measurements, err = saveProcurementReceiptMeasurements(ctx, tx, actor, orderID, false)
		case "saby_price":
			measurements, err = approveChannelMeasurements(ctx, tx, orderID, "saby")
		default:
			measurements, err = approveChannelMeasurements(ctx, tx, orderID, batchChannel)
		}
		if err != nil {
			return ActionBatch{}, err
		}
		if measurements == 0 && scheduledVariants == 0 {
			var prices bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement_action_items WHERE batch_id=$1)`, batchID).Scan(&prices); err != nil {
				return ActionBatch{}, err
			}
			if !prices {
				return ActionBatch{}, &UserFacingError{Message: "Для выбранного канала нет новых цен и подтверждённых размеров с настроенной связью."}
			}
		}
	}
	manualSabyFile := combined && batchChannel == "saby_price"
	// The site price is atomic with approval. External calls are queued in the
	// same transaction and are performed by a restart-safe worker afterwards.
	if _, err := tx.Exec(ctx, `
		UPDATE product_variants pv SET base_price_minor = ROUND(item.new_value * 100), updated_at = CURRENT_TIMESTAMP
		FROM procurement_action_items item
		JOIN procurement_order_lines line ON line.id = item.procurement_order_line_id
		WHERE item.batch_id = $1 AND item.channel = 'site' AND line.canonical_variant_id = pv.id
	`, batchID); err != nil {
		return ActionBatch{}, fmt.Errorf("apply procurement site prices: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_items SET status = CASE
				WHEN channel = 'site' THEN 'completed'
				WHEN channel IN ('wb','ozon') AND EXISTS (
					SELECT 1 FROM procurement_order_lines line JOIN product_variants pv ON pv.id=line.canonical_variant_id
					WHERE line.id=procurement_action_items.procurement_order_line_id AND pv.marketplace_scope='site_only') THEN 'skipped'
				WHEN channel = 'wb' AND $2 AND external_article <> '' THEN 'queued'
				WHEN channel = 'ozon' AND $3 AND external_article <> '' THEN 'queued'
				WHEN channel = 'saby_receipt' AND $4 THEN 'queued'
				WHEN channel = 'saby_price' AND $7 THEN 'completed'
				WHEN channel = 'saby_price' AND $5 THEN 'queued'
				WHEN channel = 'avito' AND $6 AND external_article <> '' THEN 'queued'
				WHEN channel IN ('wb', 'ozon', 'avito') AND external_article = '' THEN 'skipped'
				ELSE 'not_configured' END,
			error_message = CASE
				WHEN channel IN ('wb','ozon') AND EXISTS (
					SELECT 1 FROM procurement_order_lines line JOIN product_variants pv ON pv.id=line.canonical_variant_id
					WHERE line.id=procurement_action_items.procurement_order_line_id AND pv.marketplace_scope='site_only') THEN 'Маркетплейсы отключены для SKU на сайте.'
				WHEN channel = 'saby_price' AND $7 THEN 'Файл цен подготовлен. Импорт в СБИС выполняется вручную.'
				WHEN channel = 'site' OR (channel = 'wb' AND $2 AND external_article <> '') OR (channel = 'ozon' AND $3 AND external_article <> '')
					OR (channel = 'saby_receipt' AND $4) OR (channel = 'saby_price' AND $5) OR (channel = 'avito' AND $6 AND external_article <> '') THEN ''
				WHEN channel = 'wb' AND external_article = '' THEN 'Не заполнен WB nmID. Укажите его в справочнике закупок или нажмите «Сопоставить из зеркала».'
				WHEN channel = 'ozon' AND external_article = '' THEN 'Не заполнен Ozon offer_id. Укажите его в справочнике закупок или нажмите «Подтянуть артикулы».'
				ELSE 'API-адаптер канала не настроен' END,
			completed_at = CASE WHEN channel = 'site' OR (channel='saby_price' AND $7) THEN CURRENT_TIMESTAMP ELSE NULL END,
			next_attempt_at = CURRENT_TIMESTAMP, priority='interactive', updated_at = CURRENT_TIMESTAMP WHERE batch_id = $1
	`, batchID, configured["wb"], configured["ozon"], configured["saby_receipt"], configured["saby_price"], configured["avito"], manualSabyFile); err != nil {
		return ActionBatch{}, fmt.Errorf("update procurement action statuses: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches SET status = CASE
			WHEN EXISTS (SELECT 1 FROM procurement_action_items WHERE batch_id = $1 AND status = 'queued') THEN 'processing'
			WHEN EXISTS (SELECT 1 FROM procurement_action_items WHERE batch_id = $1 AND status IN ('not_configured', 'skipped', 'failed')) THEN 'partially_completed'
			ELSE 'completed' END,
			approved_by = $2, approved_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, batchID, actor.CustomerID); err != nil {
		return ActionBatch{}, fmt.Errorf("approve procurement action batch: %w", err)
	}
	details := map[string]any{"approved": true}
	if combined {
		details["includeMeasurements"], details["measurementCount"], details["channel"] = true, measurements, batchChannel
	}
	if err := audit(ctx, tx, actor, "procurement.batch.approve", "procurement_action_batch", batchID, details); err != nil {
		return ActionBatch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ActionBatch{}, fmt.Errorf("commit procurement batch approval: %w", err)
	}
	batches, err := store.listBatches(ctx, orderID)
	if err != nil {
		return ActionBatch{}, err
	}
	for _, batch := range batches {
		if batch.ID == batchID {
			return batch, nil
		}
	}
	return ActionBatch{}, ErrNotFound
}

func (store *PostgresStore) listBatches(ctx context.Context, orderID int64) ([]ActionBatch, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT b.id, b.kind, b.status, b.created_at, b.unified_price_snapshot IS NOT NULL,b.price_omissions,
			CASE WHEN b.channel='site' THEN COALESCE(a.measurements,0) ELSE 0 END,
			CASE WHEN b.channel IN ('wb','ozon','saby_price') THEN COALESCE(a.measurements,0) ELSE 0 END,
			CASE WHEN b.channel='avito' THEN COALESCE(a.measurements,0) ELSE 0 END
		FROM procurement_action_batches b
		LEFT JOIN LATERAL (
			SELECT (after_data->>'measurementCount')::int AS measurements
			FROM admin_audit_log WHERE entity_type='procurement_action_batch' AND entity_id=b.id::text
				AND action='procurement.batch.approve' AND after_data->>'includeMeasurements'='true'
			ORDER BY created_at DESC,id DESC LIMIT 1
		) a ON TRUE
		WHERE b.procurement_order_id = $1 ORDER BY b.id DESC
	`, orderID)
	if err != nil {
		return nil, fmt.Errorf("query procurement batches: %w", err)
	}
	defer rows.Close()
	batches := make([]ActionBatch, 0)
	for rows.Next() {
		var batch ActionBatch
		if err := rows.Scan(&batch.ID, &batch.Kind, &batch.Status, &batch.CreatedAt, &batch.Unified, &batch.PriceOmissions, &batch.MeasurementsApplied, &batch.MeasurementsQueued, &batch.MeasurementsInFeed); err != nil {
			return nil, fmt.Errorf("scan procurement batch: %w", err)
		}
		itemRows, err := store.pool.Query(ctx, `
			SELECT item.id, item.procurement_order_line_id, COALESCE(directory.name,n.name, line.raw_name), COALESCE(directory.master_code,n.code, ''),
				item.channel, item.external_article,
				CASE WHEN item.channel='wb' THEN COALESCE(NULLIF(wb_card.article,''),directory.wb_articles[1],'')
					WHEN item.channel='ozon' THEN COALESCE(directory.ozon_articles[1],item.external_article)
					ELSE item.external_article END,
				item.old_value::DOUBLE PRECISION,
				item.new_value::DOUBLE PRECISION, item.compare_at_value::DOUBLE PRECISION,
				item.quantity, item.status, item.error_message, item.external_operation_id, item.external_url, item.payload,
				item.attempts,item.last_attempt_at,item.next_attempt_at
			FROM procurement_action_items item
			JOIN procurement_order_lines line ON line.id = item.procurement_order_line_id
			LEFT JOIN saby_nomenclature n ON n.saby_id = line.saby_id
			LEFT JOIN canonical_product_directory directory ON directory.variant_id=COALESCE(item.pricing_variant_id,line.canonical_variant_id)
			LEFT JOIN procurement_channel_products wb_card ON item.channel='wb'
				AND wb_card.channel='wb' AND wb_card.external_id=item.external_article
			WHERE item.batch_id = $1 ORDER BY item.channel, item.id
		`, batch.ID)
		if err != nil {
			return nil, fmt.Errorf("query procurement batch items: %w", err)
		}
		batch.Items = make([]ActionItem, 0)
		for itemRows.Next() {
			var item ActionItem
			if err := itemRows.Scan(&item.ID, &item.LineID, &item.ProductName, &item.ProductCode, &item.Channel,
				&item.ExternalArticle, &item.DisplayArticle, &item.OldValue, &item.NewValue, &item.CompareAtValue, &item.Quantity,
				&item.Status, &item.ErrorMessage, &item.ExternalOperationID, &item.ExternalURL, &item.Payload,
				&item.Attempts, &item.LastAttemptAt, &item.NextAttemptAt); err != nil {
				itemRows.Close()
				return nil, fmt.Errorf("scan procurement batch item: %w", err)
			}
			populateActionPreview(&item)
			batch.Items = append(batch.Items, item)
		}
		itemRows.Close()
		batches = append(batches, batch)
	}
	return batches, rows.Err()
}

func populateActionPreview(item *ActionItem) {
	if item == nil || len(item.Payload) == 0 {
		return
	}
	var payload struct {
		ReceiptScope string              `json:"receiptScope"`
		Lines        []ActionPreviewLine `json:"lines"`
	}
	if json.Unmarshal(item.Payload, &payload) == nil {
		item.PreviewLines = payload.Lines
		item.ReceiptScope = payload.ReceiptScope
	}
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// A measurement update for Ozon reimports the current remote price. Never
// start a competing upload once its content operation has acquired a lease.
// A price operation already sent can still poll, since polling is read-only.
const procurementPriceContentAvailable = `(
 item.channel<>'ozon' OR COALESCE(item.external_operation_id,'')<>'' OR NOT EXISTS (
   SELECT 1 FROM catalog_editor_publications pub
   WHERE pub.variant_id=COALESCE(item.pricing_variant_id,
        (SELECT canonical_variant_id FROM procurement_order_lines WHERE id=item.procurement_order_line_id))
     AND pub.channel=item.channel AND pub.payload->>'procurementMeasurements'='true'
     AND (pub.status='processing' OR (pub.status='queued' AND COALESCE(pub.progress->>'stage','')<>'')
       OR (pub.status='needs_attention' AND pub.progress->>'ambiguous'='true'))
 ))`

func (store *PostgresStore) ClaimAction(ctx context.Context, owner string) (*ActionItem, error) {
	if owner == "" {
		return nil, ErrInvalidInput
	}
	var item ActionItem
	err := store.pool.QueryRow(ctx, `
		WITH candidate AS (
			SELECT item.id FROM procurement_action_items item
			WHERE ((status = 'queued' AND next_attempt_at <= CURRENT_TIMESTAMP)
				OR (status = 'processing' AND locked_until < CURRENT_TIMESTAMP))
			AND `+procurementPriceContentAvailable+`
			ORDER BY CASE WHEN priority='interactive' AND updated_at>CURRENT_TIMESTAMP-INTERVAL '5 minutes' THEN 0 ELSE 1 END,
				next_attempt_at, id FOR UPDATE SKIP LOCKED LIMIT 1
		)
		UPDATE procurement_action_items item SET status = 'processing', attempts = attempts + 1,
			last_attempt_at = CURRENT_TIMESTAMP, locked_until = CURRENT_TIMESTAMP + INTERVAL '2 minutes',
			lock_owner=$1,lock_token=lock_token+1,updated_at = CURRENT_TIMESTAMP
		FROM candidate WHERE item.id = candidate.id
		RETURNING item.id, COALESCE(item.procurement_order_line_id,0), item.channel, item.external_article,
			item.old_value::DOUBLE PRECISION, item.new_value::DOUBLE PRECISION,
			item.compare_at_value::DOUBLE PRECISION, item.quantity, item.external_operation_id,
			item.external_url, item.payload, item.attempts,item.lock_owner,item.lock_token
	`, owner).Scan(&item.ID, &item.LineID, &item.Channel, &item.ExternalArticle, &item.OldValue,
		&item.NewValue, &item.CompareAtValue, &item.Quantity, &item.ExternalOperationID,
		&item.ExternalURL, &item.Payload, &item.Attempts, &item.LockOwner, &item.LockToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim procurement action: %w", err)
	}
	return &item, nil
}

// ClaimActionGroup claims one marketplace upload at a time. Initial uploads
// are grouped by batch and channel; polling groups the rows sharing the same
// external operation id. Poll one product at a time because WB readback may
// require a separate request per nmID. Saby documents remain single actions.
func (store *PostgresStore) ClaimActionGroup(ctx context.Context, owner string) ([]ActionItem, error) {
	if owner == "" {
		return nil, ErrInvalidInput
	}
	rows, err := store.pool.Query(ctx, `
		WITH seed AS (
			SELECT item.id, item.batch_id, item.channel, COALESCE(item.external_operation_id, '') AS operation_id
			FROM procurement_action_items item
			WHERE ((status = 'queued' AND next_attempt_at <= CURRENT_TIMESTAMP)
				OR (status = 'processing' AND locked_until < CURRENT_TIMESTAMP))
			AND `+procurementPriceContentAvailable+`
			ORDER BY CASE WHEN priority='interactive' AND updated_at>CURRENT_TIMESTAMP-INTERVAL '5 minutes' THEN 0 ELSE 1 END,
				next_attempt_at, id FOR UPDATE SKIP LOCKED LIMIT 1
		), candidates AS (
			SELECT item.id FROM procurement_action_items item JOIN seed
				ON item.batch_id = seed.batch_id AND item.channel = seed.channel
				AND COALESCE(item.external_operation_id, '') = seed.operation_id
			WHERE seed.channel IN ('wb', 'ozon') AND ((item.status = 'queued' AND item.next_attempt_at <= CURRENT_TIMESTAMP)
				OR (item.status = 'processing' AND item.locked_until < CURRENT_TIMESTAMP))
			AND `+procurementPriceContentAvailable+`
			ORDER BY item.id FOR UPDATE SKIP LOCKED
			LIMIT (SELECT CASE WHEN operation_id = '' THEN 20 ELSE 1 END FROM seed)
		), claimed AS (
			UPDATE procurement_action_items item SET status = 'processing', attempts = attempts + 1,
				last_attempt_at = CURRENT_TIMESTAMP, locked_until = CURRENT_TIMESTAMP + INTERVAL '5 minutes',
				lock_owner=$1,lock_token=lock_token+1,updated_at = CURRENT_TIMESTAMP
			FROM candidates WHERE item.id = candidates.id
			RETURNING item.*
		)
		SELECT id, COALESCE(procurement_order_line_id,0), channel, external_article,
			old_value::DOUBLE PRECISION, new_value::DOUBLE PRECISION,
			compare_at_value::DOUBLE PRECISION, quantity, external_operation_id,
			external_url, payload, attempts,lock_owner,lock_token FROM claimed ORDER BY id
	`, owner)
	if err != nil {
		return nil, fmt.Errorf("claim procurement action group: %w", err)
	}
	defer rows.Close()
	items := make([]ActionItem, 0, 32)
	for rows.Next() {
		var item ActionItem
		if err := rows.Scan(&item.ID, &item.LineID, &item.Channel, &item.ExternalArticle, &item.OldValue,
			&item.NewValue, &item.CompareAtValue, &item.Quantity, &item.ExternalOperationID,
			&item.ExternalURL, &item.Payload, &item.Attempts, &item.LockOwner, &item.LockToken); err != nil {
			return nil, fmt.Errorf("scan procurement action group: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read procurement action group: %w", err)
	}
	if len(items) > 0 {
		return items, nil
	}
	item, err := store.ClaimAction(ctx, owner)
	if err != nil || item == nil {
		return nil, err
	}
	return []ActionItem{*item}, nil
}

// GuardClaimedPriceActions checks the site price once more immediately before
// the first external upload. Polling an already submitted marketplace upload
// must continue even if the site price changes afterwards.
func (store *PostgresStore) GuardClaimedPriceActions(ctx context.Context, items []ActionItem) (bool, error) {
	if len(items) == 0 || !oneOf(items[0].Channel, "wb", "ozon", "saby_price") || items[0].ExternalOperationID != "" {
		return true, nil
	}
	var unified bool
	if err := store.pool.QueryRow(ctx, `SELECT batch.unified_price_snapshot IS NOT NULL FROM procurement_action_batches batch
		JOIN procurement_action_items item ON item.batch_id=batch.id WHERE item.id=$1`, items[0].ID).Scan(&unified); err != nil {
		return false, fmt.Errorf("read price action source: %w", err)
	}
	if unified {
		return store.guardUnifiedPriceActions(ctx, items[0])
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin price action guard: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var batchID, orderID int64
	var channel string
	var staleCalculation bool
	var batchStatus string
	if err := tx.QueryRow(ctx, `
		SELECT batch.id, batch.procurement_order_id, item.channel, batch.status,
			batch.calculation_version IS DISTINCT FROM orders.calculation_version
            OR orders.calculation_version IS DISTINCT FROM (SELECT version FROM procurement_pricing_settings WHERE id=1)
		FROM procurement_action_items item
		JOIN procurement_action_batches batch ON batch.id=item.batch_id
		JOIN procurement_orders orders ON orders.id=batch.procurement_order_id
		WHERE item.id=$1 FOR UPDATE OF orders
	`, items[0].ID).Scan(&batchID, &orderID, &channel, &batchStatus, &staleCalculation); err != nil {
		return false, fmt.Errorf("lock price action order: %w", err)
	}
	stale := staleCalculation || oneOf(batchStatus, "cancelled", "draft")
	if !stale {
		rows, err := tx.Query(ctx, `
			SELECT pv.id FROM product_variants pv
			WHERE EXISTS (SELECT 1 FROM procurement_order_lines line
				WHERE line.canonical_variant_id=pv.id AND line.procurement_order_id=$1)
			ORDER BY pv.id FOR SHARE OF pv
		`, orderID)
		if err != nil {
			return false, fmt.Errorf("lock current site prices before upload: %w", err)
		}
		for rows.Next() {
			var variantID int64
			if err := rows.Scan(&variantID); err != nil {
				rows.Close()
				return false, fmt.Errorf("read locked site price: %w", err)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return false, fmt.Errorf("read current site prices before upload: %w", err)
		}
		var unapproved int
		if err := tx.QueryRow(ctx, externalPriceGuardQuery, batchID, orderID).Scan(&unapproved); err != nil {
			return false, fmt.Errorf("check site prices before upload: %w", err)
		}
		stale = unapproved > 0
		if !stale && oneOf(channel, "wb", "ozon") {
			var changedLinks int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items item
				JOIN procurement_order_lines line ON line.id=item.procurement_order_line_id
				LEFT JOIN canonical_product_directory directory ON directory.variant_id=line.canonical_variant_id
				WHERE item.batch_id=$1 AND item.channel=$2 AND item.status IN ('queued','processing')
					AND item.external_article IS DISTINCT FROM CASE item.channel
						WHEN 'wb' THEN COALESCE(directory.wb_nm_ids[1],'')
						ELSE COALESCE(directory.ozon_articles[1],'') END`, batchID, channel).Scan(&changedLinks); err != nil {
				return false, fmt.Errorf("check marketplace link before upload: %w", err)
			}
			stale = changedLinks > 0
			if !stale {
				var disallowed int
				if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM procurement_action_items item
					JOIN procurement_order_lines line ON line.id=item.procurement_order_line_id
					JOIN product_variants variant ON variant.id=line.canonical_variant_id
					WHERE item.batch_id=$1 AND item.channel=$2 AND item.status IN ('queued','processing')
					AND variant.marketplace_scope='site_only'`, batchID, channel).Scan(&disallowed); err != nil {
					return false, fmt.Errorf("check marketplace scope before upload: %w", err)
				}
				stale = disallowed > 0
			}
		}
	}
	if !stale {
		return true, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_items SET status='skipped',
		error_message='Цена сайта, расчёт закупки, связь или разрешённые каналы изменились после подтверждения. Проверьте товар и подготовьте цену снова.',
			locked_until=NULL,lock_owner='',lock_token=lock_token+1,updated_at=CURRENT_TIMESTAMP
		WHERE batch_id=$1 AND channel=$2 AND status IN ('queued','processing')
			AND COALESCE(external_operation_id,'')=''
	`, batchID, channel); err != nil {
		return false, fmt.Errorf("skip stale external price actions: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches SET status='partially_completed',updated_at=CURRENT_TIMESTAMP
		WHERE id=$1 AND status NOT IN ('cancelled','completed')
	`, batchID); err != nil {
		return false, fmt.Errorf("mark stale price batch: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit stale price action guard: %w", err)
	}
	return false, nil
}

func (store *PostgresStore) FinishAction(ctx context.Context, actionID int64, owner string, token int64, result ActionExecution, executeErr error) (bool, error) {
	if owner == "" || token <= 0 {
		return false, ErrInvalidInput
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin finish procurement action: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// Saby receipt finalization updates the order, then product variants.
	// Use the same order -> product -> variant locking as manual approval.
	var receiptOrderID int64
	if result.Completed && executeErr == nil {
		err = tx.QueryRow(ctx, `SELECT o.id FROM procurement_action_items i
  JOIN procurement_action_batches b ON b.id=i.batch_id
  JOIN procurement_orders o ON o.id=b.procurement_order_id
  WHERE i.id=$1 AND i.lock_owner=$2 AND i.lock_token=$3
    AND i.channel='saby_receipt' AND i.marketplace_return_id IS NULL FOR UPDATE OF o`, actionID, owner, token).Scan(&receiptOrderID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("lock procurement before verifying receipt: %w", err)
		}
	}
	var batchID *int64
	var returnID *int64
	var attempts int
	var channel string
	var checkReceiptLines bool
	if err := tx.QueryRow(ctx, `SELECT batch_id,marketplace_return_id,attempts,channel,(COALESCE((payload->>'verifyOnly')::BOOLEAN,FALSE) OR payload ? 'receiptScope') FROM procurement_action_items WHERE id=$1 AND lock_owner=$2 AND lock_token=$3 FOR UPDATE`, actionID, owner, token).Scan(&batchID, &returnID, &attempts, &channel, &checkReceiptLines); errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("lock finished procurement action: %w", err)
	}
	if channel == "saby_receipt" && checkReceiptLines && result.Completed && batchID != nil {
		current, err := receiptRecheckStillCurrent(ctx, tx, *batchID)
		if err != nil {
			return false, err
		}
		if !current {
			result.Completed = false
			executeErr = &UserFacingError{Message: "Состав или статус закупки изменился во время проверки СБИС. Закупка не завершена; новый документ не создавался."}
		}
	}
	status, message, delay := "queued", result.PendingMessage, result.RetryAfter
	if delay <= 0 {
		delay = 15 * time.Second
	}
	if executeErr != nil {
		message = executeErr.Error()
		// A marketplace 429 is known not to have applied the mutation and
		// carries RetryAfter. Keep it queued instead of turning a temporary
		// seller-wide limit into a permanent error after five attempts.
		if result.RetryAfter > 0 {
			marketplace := "Площадка"
			if channel == "wb" {
				marketplace = "Wildberries"
			}
			message = fmt.Sprintf("%s временно ограничил API; запрос сохранён и повторится автоматически не раньше чем через %s", marketplace, result.RetryAfter.Round(time.Second))
		} else if attempts >= 5 {
			status = "failed"
		} else {
			delay = time.Duration(attempts*attempts) * 15 * time.Second
		}
	} else if result.Completed {
		status = "completed"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_items SET status = $2, error_message = $3,
			external_operation_id = CASE WHEN $4 = '' THEN external_operation_id ELSE $4 END,
			external_url = CASE WHEN $5 = '' THEN external_url ELSE $5 END,
			completed_at = CASE WHEN $2 = 'completed' THEN CURRENT_TIMESTAMP ELSE NULL END,
			next_attempt_at = CURRENT_TIMESTAMP + ($6 * INTERVAL '1 second'), locked_until = NULL,
			lock_owner='',updated_at = CURRENT_TIMESTAMP WHERE id = $1 AND lock_owner=$7 AND lock_token=$8
	`, actionID, status, message, result.ExternalOperationID, result.ExternalURL, int(delay.Seconds()), owner, token); err != nil {
		return false, fmt.Errorf("update procurement action result: %w", err)
	}
	// Marketplace price actions complete only after a readback confirms the seller price.
	// The base price is refreshed by the catalogue sync; it can differ from
	// the requested strike-through price after channel promotions or discounts.
	if status == "completed" {
		if _, err := tx.Exec(ctx, `
			UPDATE procurement_channel_products product SET
				current_price = item.new_value,
				seen_at = CURRENT_TIMESTAMP
			FROM procurement_action_items item
			WHERE item.id = $1 AND item.channel IN ('wb','ozon')
				AND product.channel = item.channel AND product.external_id = item.external_article
		`, actionID); err != nil {
			return false, fmt.Errorf("update confirmed marketplace mirror price: %w", err)
		}
		if channel == "saby_receipt" && returnID == nil {
			if receiptOrderID > 0 {
				if err := lockProcurementCatalogueProducts(ctx, tx, receiptOrderID); err != nil {
					return false, err
				}
			}
			// The Saby adapter reports Completed only after it has read the same
			// document back as posted with the exact expected quantities. Record
			// the resulting cost once; a retry cannot create a second effective
			// cost or rewrite a historical sale snapshot.
			if _, err := tx.Exec(ctx, `UPDATE procurement_action_items
				SET receipt_verified_at=CURRENT_TIMESTAMP WHERE id=$1`, actionID); err != nil {
				return false, fmt.Errorf("mark Saby receipt verified: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				WITH source AS (
					SELECT batch.procurement_order_id,line.canonical_variant_id,COALESCE(NULLIF(d.saby_id,''),line.saby_id) AS saby_id,
						(batch.kind='mix_receipt') AS mix_receipt,
						MIN(line.id) AS line_id,SUM(line.unit_cost_rub*line.invoiced_qty)/NULLIF(SUM(line.invoiced_qty),0) AS unit_cost
					FROM procurement_action_items item
					JOIN procurement_action_batches batch ON batch.id=item.batch_id
					JOIN procurement_order_lines line ON line.procurement_order_id=batch.procurement_order_id
					LEFT JOIN canonical_product_directory d ON d.variant_id=line.canonical_variant_id
					WHERE item.id=$1 AND line.match_status='confirmed' AND NOT line.invoice_excluded
						AND line.reconciliation_status<>'superseded' AND line.canonical_variant_id IS NOT NULL
						AND (NOT (item.payload ? 'receiptScope') OR (line.receiving_parent_line_id IS NOT NULL)=(batch.kind='mix_receipt'))
						AND COALESCE(NULLIF(d.saby_id,''),line.saby_id) IS NOT NULL AND line.unit_cost_rub IS NOT NULL AND line.invoiced_qty>0
					GROUP BY batch.procurement_order_id,batch.kind,line.canonical_variant_id,COALESCE(NULLIF(d.saby_id,''),line.saby_id)
				), inserted AS (
					INSERT INTO procurement_cost_history(canonical_variant_id,saby_id,procurement_order_id,
						procurement_order_line_id,unit_cost_rub,cost_kind,source,effective_at,mix_receipt)
					SELECT canonical_variant_id,saby_id,procurement_order_id,line_id,unit_cost,
						'actual','saby_posted_receipt',CURRENT_TIMESTAMP,mix_receipt FROM source
					ON CONFLICT DO NOTHING RETURNING canonical_variant_id,unit_cost_rub,effective_at
				)
				UPDATE product_variants variant SET current_unit_cost_rub=inserted.unit_cost_rub,
					current_unit_cost_kind='actual',current_unit_cost_effective_at=inserted.effective_at,
					updated_at=CURRENT_TIMESTAMP
				FROM inserted WHERE variant.id=inserted.canonical_variant_id
			`, actionID); err != nil {
				return false, fmt.Errorf("apply verified receipt costs: %w", err)
			}
		}
	}
	if returnID != nil {
		if _, err := tx.Exec(ctx, `UPDATE marketplace_returns SET receipt_status=CASE WHEN receipt_status='correction_required' THEN receipt_status WHEN $2='completed' AND $6 THEN 'draft_created' WHEN $2='completed' THEN 'posted' WHEN $2='failed' THEN 'failed' WHEN $3<>'' THEN 'draft_created' ELSE 'checking' END,receipt_external_id=CASE WHEN $3='' THEN receipt_external_id ELSE $3 END,receipt_external_url=CASE WHEN $4='' THEN receipt_external_url ELSE $4 END,receipt_posted_at=CASE WHEN $2='completed' AND NOT $6 THEN CURRENT_TIMESTAMP ELSE receipt_posted_at END,updated_at=CURRENT_TIMESTAMP WHERE id=$1 OR receipt_action_id=$5`, *returnID, status, result.ExternalOperationID, result.ExternalURL, actionID, result.DraftCreated); err != nil {
			return false, fmt.Errorf("update marketplace return receipt: %w", err)
		}
	}
	if batchID != nil {
		if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches SET status = CASE
			WHEN EXISTS (SELECT 1 FROM procurement_action_items WHERE batch_id = $1 AND status IN ('queued', 'processing')) THEN 'processing'
			WHEN EXISTS (SELECT 1 FROM procurement_action_items WHERE batch_id = $1 AND status IN ('failed', 'not_configured', 'skipped')) THEN 'partially_completed'
			ELSE 'completed' END, updated_at = CURRENT_TIMESTAMP WHERE id = $1
	`, *batchID); err != nil {
			return false, fmt.Errorf("update procurement batch result: %w", err)
		}
		// A procurement is finished by the verified Saby receipt, not by a
		// separate manager click. Close it only after every receipt action in the
		// batch is completed and read back from Saby with verified quantities.
		var receivedOrderID int64
		err := tx.QueryRow(ctx, `
			UPDATE procurement_orders orders SET status='received',
				received_at=COALESCE(received_at,CURRENT_TIMESTAMP),updated_at=CURRENT_TIMESTAMP
			WHERE orders.id=(SELECT procurement_order_id FROM procurement_action_batches WHERE id=$1 AND kind IN ('receipt','mix_receipt'))
				AND orders.status='ready_to_receive' AND `+completedReceiptStagesSQL+`
			RETURNING orders.id
		`, *batchID).Scan(&receivedOrderID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Errorf("auto-complete procurement after verified receipt: %w", err)
		}
		if err == nil {
			if err := finalizeProcurementReceipt(ctx, tx, receivedOrderID); err != nil {
				return false, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit procurement action result: %w", err)
	}
	return true, nil
}

func (store *PostgresStore) RetryBatch(ctx context.Context, actor Actor, batchID int64, configured map[string]bool) (ActionBatch, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ActionBatch{}, fmt.Errorf("begin retry procurement batch: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var orderID int64
	var batchStatus string
	if err := tx.QueryRow(ctx, `SELECT procurement_order_id,status FROM procurement_action_batches WHERE id = $1 FOR UPDATE`, batchID).Scan(&orderID, &batchStatus); errors.Is(err, pgx.ErrNoRows) {
		return ActionBatch{}, ErrNotFound
	} else if err != nil {
		return ActionBatch{}, fmt.Errorf("lock retry procurement batch: %w", err)
	}
	if batchStatus == "cancelled" {
		return ActionBatch{}, &UserFacingError{Message: "Этот список отменён или заменён новым. Подготовьте актуальные цены заново."}
	}
	var failedReceipt bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement_action_items
		WHERE batch_id=$1 AND channel='saby_receipt' AND status='failed')`, batchID).Scan(&failedReceipt); err != nil {
		return ActionBatch{}, fmt.Errorf("check failed Saby receipt before retry: %w", err)
	}
	if failedReceipt {
		return ActionBatch{}, &UserFacingError{Message: "Поступление СБИС уже завершилось ошибкой. Сверьте фактический документ и товары в СБИС перед созданием нового поступления; повторная отправка этого пакета заблокирована."}
	}
	command, err := tx.Exec(ctx, `
		UPDATE procurement_action_items SET status = 'queued', attempts = 0, error_message = '',
			next_attempt_at = CURRENT_TIMESTAMP, locked_until = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE batch_id = $1 AND external_article <> '' AND (
			(status = 'failed' AND channel IN ('wb', 'ozon', 'avito', 'saby_price')) OR
			(status = 'not_configured' AND ((channel = 'wb' AND $2) OR (channel = 'ozon' AND $3)
				OR (channel = 'saby_receipt' AND $4) OR (channel = 'saby_price' AND $5) OR (channel = 'avito' AND $6)))
		)
	`, batchID, configured["wb"], configured["ozon"], configured["saby_receipt"], configured["saby_price"], configured["avito"])
	if err != nil {
		return ActionBatch{}, fmt.Errorf("retry procurement actions: %w", err)
	}
	if command.RowsAffected() == 0 {
		return ActionBatch{}, ErrInvalidInput
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_action_batches SET status = 'processing', updated_at = CURRENT_TIMESTAMP WHERE id = $1`, batchID); err != nil {
		return ActionBatch{}, fmt.Errorf("mark procurement batch retry: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.batch.retry", "procurement_action_batch", batchID, map[string]any{"retried": command.RowsAffected()}); err != nil {
		return ActionBatch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ActionBatch{}, fmt.Errorf("commit procurement batch retry: %w", err)
	}
	batches, err := store.listBatches(ctx, orderID)
	if err != nil {
		return ActionBatch{}, err
	}
	for _, batch := range batches {
		if batch.ID == batchID {
			return batch, nil
		}
	}
	return ActionBatch{}, ErrNotFound
}

type rowScanner interface {
	Scan(...any) error
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func scanDocument(row rowScanner, item *DocumentSummary) error {
	return row.Scan(
		&item.ID, &item.SupplierID, &item.SupplierName, &item.OrderID,
		&item.FileName, &item.ParserKind, &item.ParseStatus, &item.ArithmeticStatus,
		&item.DocumentNumber, &item.DocumentDate, &item.Currency, &item.Lines,
		&item.Units, &item.ProductSubtotal, &item.PackageTotal, &item.DocumentTotal,
		&item.CalculatedTotal, &item.ParseError, &item.CreatedAt,
		&item.RevisionNo, &item.Superseded,
	)
}

func loadAliasReview(ctx context.Context, querier queryRower, aliasID int64) (AliasReview, error) {
	var item AliasReview
	err := querier.QueryRow(ctx, `
		SELECT a.id, a.supplier_id, s.name, a.raw_name, a.supplier_article,
			a.pot_diameter_cm::DOUBLE PRECISION, a.height_cm::DOUBLE PRECISION,
			COALESCE(a.matched_saby_id, ''), COALESCE(n.name, ''),
			a.match_status, a.confidence::DOUBLE PRECISION, a.availability_status,
			a.last_seen_at
		FROM procurement_supplier_aliases a
		JOIN procurement_suppliers s ON s.id = a.supplier_id
		LEFT JOIN saby_nomenclature n ON n.saby_id = a.matched_saby_id
		WHERE a.id = $1
	`, aliasID).Scan(
		&item.ID, &item.SupplierID, &item.SupplierName, &item.RawName,
		&item.SupplierArticle, &item.PotDiameterCM, &item.HeightCM,
		&item.SuggestedSabyID, &item.SuggestedSabyName, &item.MatchStatus,
		&item.Confidence, &item.AvailabilityStatus, &item.LastSeenAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return AliasReview{}, ErrNotFound
	}
	if err != nil {
		return AliasReview{}, fmt.Errorf("load procurement alias: %w", err)
	}
	return item, nil
}

func loadDocumentByHash(
	ctx context.Context,
	querier queryRower,
	supplierID int64,
	hash string,
) (DocumentSummary, OrderSummary, bool, error) {
	var document DocumentSummary
	err := scanDocument(querier.QueryRow(ctx, `
		SELECT d.id, d.supplier_id, s.name, COALESCE(d.procurement_order_id, 0),
			d.file_name, d.parser_kind, d.parse_status, d.arithmetic_status,
			d.document_number, d.document_date, d.currency, d.line_count, d.unit_count,
			COALESCE(d.product_subtotal, 0)::DOUBLE PRECISION,
			COALESCE(d.package_total, 0)::DOUBLE PRECISION,
			COALESCE(d.document_total, 0)::DOUBLE PRECISION,
			COALESCE(d.calculated_total, 0)::DOUBLE PRECISION,
			d.parse_error, d.created_at,d.revision_no,(d.superseded_at IS NOT NULL)
		FROM procurement_documents d
		JOIN procurement_suppliers s ON s.id = d.supplier_id
		WHERE d.supplier_id = $1 AND d.sha256 = $2
	`, supplierID, hash), &document)
	if errors.Is(err, pgx.ErrNoRows) {
		return DocumentSummary{}, OrderSummary{}, false, nil
	}
	if err != nil {
		return DocumentSummary{}, OrderSummary{}, false, fmt.Errorf("query duplicate procurement document: %w", err)
	}
	var order OrderSummary
	if document.OrderID > 0 {
		order, err = loadOrderSummary(ctx, querier, document.OrderID)
		if err != nil {
			return DocumentSummary{}, OrderSummary{}, false, err
		}
	}
	return document, order, true, nil
}

func loadOrderSummary(ctx context.Context, querier queryRower, orderID int64) (OrderSummary, error) {
	var item OrderSummary
	err := querier.QueryRow(ctx, `
		SELECT o.id, o.supplier_id, s.name, o.order_number, o.document_number,
			o.document_date, COALESCE(o.expected_arrival_date::TEXT, ''), o.source_kind, o.currency, o.status,
			COUNT(l.id)::INTEGER,
			COALESCE(SUM(COALESCE(l.invoiced_qty, l.ordered_qty)), 0)::INTEGER,
			COALESCE(SUM(COALESCE(l.line_total, COALESCE(l.invoiced_qty, l.ordered_qty) * COALESCE(l.unit_price, l.expected_unit_price, 0))), 0)::DOUBLE PRECISION,
			COUNT(l.id) FILTER (WHERE l.match_status IN ('unmatched', 'suggested', 'new_product'))::INTEGER,
			o.created_at,o.title,
(SELECT COUNT(*)::INTEGER FROM procurement_order_lines p WHERE p.procurement_order_id=o.id AND NOT p.invoice_excluded AND p.reconciliation_status<>'superseded' AND p.reconciliation_status IN ('added','changed','missing') AND NOT p.comparison_accepted),
(SELECT COUNT(*)::INTEGER FROM procurement_action_items ai JOIN procurement_action_batches ab ON ab.id=ai.batch_id WHERE ab.procurement_order_id=o.id AND ai.status='failed')
		FROM procurement_orders o
		JOIN procurement_suppliers s ON s.id = o.supplier_id
		LEFT JOIN procurement_order_lines l ON l.procurement_order_id = o.id
			AND l.receiving_parent_line_id IS NULL AND l.reconciliation_status <> 'superseded' AND NOT l.invoice_excluded
			AND (l.reconciliation_status <> 'added' OR l.comparison_accepted)
		WHERE o.id = $1
		GROUP BY o.id, s.name
	`, orderID).Scan(
		&item.ID, &item.SupplierID, &item.SupplierName, &item.OrderNumber,
		&item.DocumentNumber, &item.DocumentDate, &item.ExpectedArrivalDate, &item.SourceKind, &item.Currency,
		&item.Status, &item.Lines, &item.Units, &item.Total, &item.Unmatched, &item.CreatedAt, &item.Title, &item.PendingReview, &item.FailedActions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderSummary{}, ErrNotFound
	}
	if err != nil {
		return OrderSummary{}, fmt.Errorf("load procurement order: %w", err)
	}
	return item, nil
}

func upsertAlias(
	ctx context.Context,
	tx pgx.Tx,
	supplierID int64,
	line ParsedLine,
	seenAt *time.Time,
) (int64, string, string, error) {
	var aliasID int64
	var sabyID, matchStatus string
	err := tx.QueryRow(ctx, `
		INSERT INTO procurement_supplier_aliases (
			supplier_id, raw_name, normalized_name, supplier_article,
			pot_diameter_cm, height_cm, occurrences, last_seen_at, availability_status
		) VALUES ($1, $2, $3, $4, $5, $6, 1, COALESCE($7, CURRENT_DATE), 'available')
		ON CONFLICT DO NOTHING
		RETURNING id, COALESCE(matched_saby_id, ''), match_status
	`, supplierID, line.RawName, normalizeAlias(line.RawName), line.SupplierArticle,
		line.PotDiameterCM, line.HeightCM, seenAt,
	).Scan(&aliasID, &sabyID, &matchStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			UPDATE procurement_supplier_aliases SET
				normalized_name = $3, occurrences = occurrences + 1,
				last_seen_at = COALESCE($7, CURRENT_DATE), availability_status = 'available',
				unavailable_since = NULL, check_after = NULL, updated_at = CURRENT_TIMESTAMP
			WHERE supplier_id = $1 AND LOWER(raw_name) = LOWER($2)
				AND COALESCE(supplier_article, '') = COALESCE($4, '')
				AND pot_diameter_cm IS NOT DISTINCT FROM $5::NUMERIC(6,1)
				AND height_cm IS NOT DISTINCT FROM $6::NUMERIC(6,1)
			RETURNING id, COALESCE(matched_saby_id, ''), match_status
		`, supplierID, line.RawName, normalizeAlias(line.RawName), line.SupplierArticle,
			line.PotDiameterCM, line.HeightCM, seenAt,
		).Scan(&aliasID, &sabyID, &matchStatus)
	}
	if err != nil {
		return 0, "", "", fmt.Errorf("upsert procurement supplier alias: %w", err)
	}
	if sabyID != "" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement_supplier_products (supplier_id, saby_id, canonical_variant_id,supplier_article, availability_status)
			SELECT $1, $2,directory.variant_id,$3,'available'
			FROM canonical_product_directory directory WHERE directory.saby_id=$2
			ORDER BY directory.variant_id LIMIT 1
			ON CONFLICT (supplier_id, saby_id) DO UPDATE SET availability_status = 'available',
				canonical_variant_id=EXCLUDED.canonical_variant_id,
				unavailable_since = NULL, check_after = NULL,
				supplier_article = CASE WHEN EXCLUDED.supplier_article <> '' THEN EXCLUDED.supplier_article ELSE procurement_supplier_products.supplier_article END,
				updated_at = CURRENT_TIMESTAMP
		`, supplierID, sabyID, line.SupplierArticle); err != nil {
			return 0, "", "", fmt.Errorf("refresh supplier product availability: %w", err)
		}
	}
	return aliasID, sabyID, matchStatus, nil
}

func normalizeAlias(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(value))), " ")
}

func countUnits(lines []ParsedLine) int {
	units := 0
	for _, line := range lines {
		units += line.Quantity
	}
	return units
}

type auditExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func audit(ctx context.Context, executor auditExecutor, actor Actor, action, entityType string, entityID int64, after any) error {
	payload, err := json.Marshal(after)
	if err != nil {
		return fmt.Errorf("encode procurement audit: %w", err)
	}
	var actorID any = actor.CustomerID
	if actor.CustomerID <= 0 {
		actorID = nil
	}
	role := actor.Role
	if role == "" {
		role = "system"
	}
	if _, err := executor.Exec(ctx, `
		INSERT INTO admin_audit_log (
			actor_customer_id, actor_role, action, entity_type, entity_id, after_data
		) VALUES ($1, $2, $3, $4, $5, $6)
	`, actorID, role, action, entityType, fmt.Sprint(entityID), string(payload)); err != nil {
		return fmt.Errorf("insert procurement audit: %w", err)
	}
	return nil
}

func uniqueViolation(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) && postgresError.Code == "23505"
}

// LinkChannelProducts связывает карточки маркетплейса с номенклатурой СБИС.
//
// Связь ставится только по точному совпадению кода, артикула или штрихкода
// и только там, где поле канала ещё пустое: подтягивание справочника не
// должно переписывать связь, которую человек проставил руками. Ключ,
// совпавший больше чем с одним товаром, пропускается — лучше оставить
// пустым, чем приписать продажи чужому растению.
func (store *PostgresStore) LinkChannelProducts(
	ctx context.Context,
	actor Actor,
	channel string,
	items []ChannelProduct,
) (ChannelLinkResult, error) {
	result := ChannelLinkResult{Channel: channel, Fetched: len(items)}
	rows, err := store.pool.Query(ctx, `
		SELECT saby_id, LOWER(TRIM(code)), LOWER(TRIM(article)), LOWER(TRIM(barcode)), barcodes
		FROM saby_nomenclature WHERE missing_since IS NULL
	`)
	if err != nil {
		return ChannelLinkResult{}, fmt.Errorf("query saby nomenclature keys: %w", err)
	}
	defer rows.Close()
	bySabyKey := make(map[string]string, 4096)
	ambiguous := make(map[string]bool)
	for rows.Next() {
		var sabyID, code, article, barcode string
		var barcodes []string
		if err := rows.Scan(&sabyID, &code, &article, &barcode, &barcodes); err != nil {
			return ChannelLinkResult{}, fmt.Errorf("scan saby nomenclature key: %w", err)
		}
		// Штрихкод, выданный маркетплейсом, — единственное, что совпадает у
		// СБИС и площадки: код товара и артикул у них свои.
		keys := []string{code, article, barcode}
		for _, extra := range barcodes {
			keys = append(keys, strings.ToLower(strings.TrimSpace(extra)))
		}
		for _, key := range keys {
			if key == "" {
				continue
			}
			if existing, seen := bySabyKey[key]; seen && existing != sabyID {
				ambiguous[key] = true
				continue
			}
			bySabyKey[key] = sabyID
			if len(result.CatalogSamples) < 5 {
				result.CatalogSamples = append(result.CatalogSamples, key)
			}
		}
	}
	if rows.Err() != nil {
		return ChannelLinkResult{}, fmt.Errorf("read saby nomenclature keys: %w", rows.Err())
	}
	result.CatalogKeys = len(bySabyKey)

	matched := make(map[string]string, len(items))
	for _, item := range items {
		keys := append([]string{item.Article}, item.Barcodes...)
		found := false
		for _, key := range keys {
			key = strings.ToLower(strings.TrimSpace(key))
			if key == "" {
				continue
			}
			result.ChannelKeys++
			if ambiguous[key] {
				continue
			}
			if sabyID, ok := bySabyKey[key]; ok && !found {
				matched[sabyID] = item.ExternalID
				found = true
			}
		}
		if !found && len(result.ChannelSamples) < 5 {
			sample := strings.TrimSpace(item.Article)
			if len(item.Barcodes) > 0 {
				sample += " / " + item.Barcodes[0]
			}
			result.ChannelSamples = append(result.ChannelSamples, strings.TrimSpace(sample))
		}
	}
	result.Unmatched = len(items) - len(matched)
	var updatedBy any
	if actor.CustomerID > 0 {
		updatedBy = actor.CustomerID
	}

	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ChannelLinkResult{}, fmt.Errorf("begin channel link: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	for sabyID, externalID := range matched {
		var command pgconn.CommandTag
		if channel == "wb" {
			nmID, convErr := strconv.ParseInt(externalID, 10, 64)
			if convErr != nil {
				continue
			}
			command, err = tx.Exec(ctx, `
				INSERT INTO procurement_product_channels (saby_id, wb_nm_id, updated_by)
				VALUES ($1, $2, $3)
				ON CONFLICT (saby_id) DO UPDATE SET wb_nm_id = EXCLUDED.wb_nm_id,
					updated_by = EXCLUDED.updated_by, updated_at = CURRENT_TIMESTAMP
				WHERE procurement_product_channels.wb_nm_id IS NULL
			`, sabyID, nmID, updatedBy)
		} else {
			command, err = tx.Exec(ctx, `
				INSERT INTO procurement_product_channels (saby_id, ozon_offer_id, updated_by)
				VALUES ($1, $2, $3)
				ON CONFLICT (saby_id) DO UPDATE SET ozon_offer_id = EXCLUDED.ozon_offer_id,
					updated_by = EXCLUDED.updated_by, updated_at = CURRENT_TIMESTAMP
				WHERE procurement_product_channels.ozon_offer_id = ''
			`, sabyID, externalID, updatedBy)
		}
		if err != nil {
			return ChannelLinkResult{}, fmt.Errorf("link channel product: %w", err)
		}
		result.Linked += int(command.RowsAffected())
	}
	if err := audit(ctx, tx, actor, "procurement.channel.link", "procurement_product_channels", 0, result); err != nil {
		return ChannelLinkResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChannelLinkResult{}, fmt.Errorf("commit channel link: %w", err)
	}
	return result, nil
}
