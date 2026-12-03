package procurement

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/fileassets"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"math"
	"math/big"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct {
	fileStorage fileassets.Storage
	pool        *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (store *PostgresStore) Dashboard(ctx context.Context) (Dashboard, error) {
	var result Dashboard
	if err := store.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM procurement_orders WHERE status NOT IN ('received', 'cancelled'))::INTEGER,
			(SELECT COUNT(*) FROM procurement_supplier_aliases a WHERE `+activeAliasReviewPredicate+`)::INTEGER,
			(SELECT COUNT(*) FROM procurement_supplier_products WHERE availability_status IN ('check','temporarily_unavailable') AND (check_after IS NULL OR check_after <= CURRENT_DATE))::INTEGER,
			(SELECT COUNT(*) FROM procurement_requests WHERE status = 'open')::INTEGER
	`).Scan(
		&result.Summary.OpenOrders,
		&result.Summary.UnresolvedAliases,
		&result.Summary.AvailabilityChecks,
		&result.Summary.OpenRequests,
	); err != nil {
		return Dashboard{}, fmt.Errorf("query procurement totals: %w", err)
	}

	suppliers, err := store.listSuppliers(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	orders, err := store.listOrders(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	review, err := store.listReview(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	documents, err := store.listDocuments(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	settings, err := store.loadSettings(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	requests, err := store.listRequests(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	availability, err := store.listAvailability(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	recommendations, err := store.listRecommendations(ctx, settings)
	if err != nil {
		return Dashboard{}, err
	}
	salesSync, err := store.listSalesSync(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	result.Settings = settings
	result.Suppliers, result.Orders, result.Documents, result.Review = suppliers, orders, documents, review
	result.Requests, result.Availability, result.Recommendations = requests, availability, recommendations
	result.SalesSync = salesSync
	integrationSync, err := store.ListIntegrationSync(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	result.IntegrationSync = integrationSync
	return result, nil
}

func (store *PostgresStore) ListIntegrationHealth(ctx context.Context) ([]IntegrationHealth, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT channel, false, last_checked_at, last_success_at, last_error
		FROM procurement_integration_health ORDER BY CASE channel WHEN 'saby' THEN 1 WHEN 'wb' THEN 2 ELSE 3 END
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement integration health: %w", err)
	}
	defer rows.Close()
	items := make([]IntegrationHealth, 0, 3)
	for rows.Next() {
		var item IntegrationHealth
		if err := rows.Scan(&item.Channel, &item.Configured, &item.LastCheckedAt, &item.LastSuccessAt, &item.LastError); err != nil {
			return nil, fmt.Errorf("scan procurement integration health: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) RecordIntegrationCheck(ctx context.Context, channel string, configured bool, checkErr error) (IntegrationHealth, error) {
	message := ""
	if checkErr != nil {
		message = safeError(checkErr.Error())
	}
	var item IntegrationHealth
	err := store.pool.QueryRow(ctx, `
		INSERT INTO procurement_integration_health (channel, last_checked_at, last_success_at, last_error)
		VALUES ($1, CURRENT_TIMESTAMP, CASE WHEN $3 = '' THEN CURRENT_TIMESTAMP ELSE NULL END, $3)
		ON CONFLICT (channel) DO UPDATE SET last_checked_at = CURRENT_TIMESTAMP,
			last_success_at = CASE WHEN EXCLUDED.last_error = '' THEN CURRENT_TIMESTAMP ELSE procurement_integration_health.last_success_at END,
			last_error = EXCLUDED.last_error
		RETURNING channel, $2::BOOLEAN, last_checked_at, last_success_at, last_error
	`, channel, configured, message).Scan(
		&item.Channel, &item.Configured, &item.LastCheckedAt, &item.LastSuccessAt, &item.LastError,
	)
	if err != nil {
		return IntegrationHealth{}, fmt.Errorf("record procurement integration check: %w", err)
	}
	return item, nil
}

func safeError(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
	if len([]rune(value)) > 500 {
		return string([]rune(value)[:500]) + "…"
	}
	return value
}

func (store *PostgresStore) loadSettings(ctx context.Context) (PricingSettings, error) {
	return loadPricingSettings(ctx, store.pool)
}

func loadPricingSettings(ctx context.Context, db pricingReader) (PricingSettings, error) {
	var item PricingSettings
	err := db.QueryRow(ctx, `
		SELECT version, default_exchange_rate::DOUBLE PRECISION,
			trolley_cost_currency::DOUBLE PRECISION, trolley_cost_rub::DOUBLE PRECISION, trolley_volume_cm3::DOUBLE PRECISION,
			trolley_fill_ratio::DOUBLE PRECISION, return_loss_rate::DOUBLE PRECISION,
			marketplace_cost_rate::DOUBLE PRECISION, tax_rate::DOUBLE PRECISION,
			reserve_rate::DOUBLE PRECISION, package_rub::DOUBLE PRECISION,
			price_change_threshold::DOUBLE PRECISION, marketplace_strike_markup::DOUBLE PRECISION,
			recommendation_days, target_cover_days,
			retail_markup_multiplier::DOUBLE PRECISION, round_prices,
			marketplace_logistics_per_cm::DOUBLE PRECISION, economics
		FROM procurement_pricing_settings WHERE id = 1
	`).Scan(
		&item.Version, &item.DefaultExchangeRate, &item.TrolleyCostCurrency, &item.TrolleyCostRUB,
		&item.TrolleyVolumeCM3, &item.TrolleyFillRatio, &item.ReturnLossRate,
		&item.MarketplaceCostRate, &item.TaxRate, &item.ReserveRate, &item.PackageRUB,
		&item.PriceChangeThreshold, &item.MarketplaceStrikeMarkup,
		&item.RecommendationDays, &item.TargetCoverDays,
		&item.RetailMarkupMultiplier, &item.RoundPrices,
		&item.MarketplaceLogisticsPerCM, &item.Economics,
	)
	if err != nil {
		return PricingSettings{}, fmt.Errorf("load procurement pricing settings: %w", err)
	}
	return item, nil
}

func (store *PostgresStore) UpdateSettings(ctx context.Context, actor Actor, input PricingSettings) (PricingSettings, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return PricingSettings{}, fmt.Errorf("begin update procurement settings: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	economics, err := json.Marshal(input.Economics)
	if err != nil {
		return PricingSettings{}, ErrInvalidInput
	}
	var version int
	err = tx.QueryRow(ctx, `
		UPDATE procurement_pricing_settings SET
			version = version + 1, default_exchange_rate = $1, trolley_cost_currency = $2, trolley_cost_rub = $3,
			trolley_volume_cm3 = $4, trolley_fill_ratio = $5, return_loss_rate = $6,
			marketplace_cost_rate = $7, tax_rate = $8, reserve_rate = $9, package_rub = $10,
			price_change_threshold = $11, marketplace_strike_markup = $12,
			recommendation_days = $13, target_cover_days = $14,
			retail_markup_multiplier = $15, round_prices = $16,
			marketplace_logistics_per_cm = $17, economics = $19::JSONB,
			updated_by = $18, updated_at = CURRENT_TIMESTAMP
		WHERE id = 1 AND version=$20
		RETURNING version
	`, input.DefaultExchangeRate, input.TrolleyCostCurrency, input.TrolleyCostRUB, input.TrolleyVolumeCM3,
		input.TrolleyFillRatio, input.ReturnLossRate, input.MarketplaceCostRate,
		input.TaxRate, input.ReserveRate, input.PackageRUB, input.PriceChangeThreshold,
		input.MarketplaceStrikeMarkup, input.RecommendationDays,
		input.TargetCoverDays, input.RetailMarkupMultiplier, input.RoundPrices,
		input.MarketplaceLogisticsPerCM, actor.CustomerID, string(economics), input.Version,
	).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return PricingSettings{}, &UserFacingError{Message: "Настройки уже изменились. Обновите страницу перед сохранением."}
	}
	if err != nil {
		return PricingSettings{}, fmt.Errorf("update procurement settings: %w", err)
	}
	item, err := loadPricingSettings(ctx, tx)
	if err != nil {
		return PricingSettings{}, err
	}
	if err := audit(ctx, tx, actor, "procurement.settings.update", "procurement_settings", 1, item); err != nil {
		return PricingSettings{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PricingSettings{}, fmt.Errorf("commit procurement settings: %w", err)
	}
	return item, nil
}

func (store *PostgresStore) CreateSupplier(
	ctx context.Context,
	actor Actor,
	input SupplierCreate,
) (Supplier, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return Supplier{}, fmt.Errorf("begin create supplier: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var item Supplier
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_suppliers (name, kind, country_code, tax_id, kpp, default_currency)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, kind, country_code, tax_id, kpp, default_currency, active, created_at
	`, input.Name, input.Kind, input.CountryCode, input.TaxID, input.KPP, input.DefaultCurrency).Scan(
		&item.ID, &item.Name, &item.Kind, &item.CountryCode, &item.TaxID, &item.KPP,
		&item.DefaultCurrency, &item.Active, &item.CreatedAt,
	)
	if err != nil {
		if uniqueViolation(err) {
			return Supplier{}, ErrInvalidInput
		}
		return Supplier{}, fmt.Errorf("insert procurement supplier: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.supplier.create", "procurement_supplier", item.ID, item); err != nil {
		return Supplier{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Supplier{}, fmt.Errorf("commit create supplier: %w", err)
	}
	return item, nil
}

func (store *PostgresStore) DeleteSupplier(ctx context.Context, actor Actor, supplierID int64) error {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete supplier: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var item Supplier
	err = tx.QueryRow(ctx, `
		SELECT id, name, kind, country_code, tax_id, kpp, default_currency, active, created_at
		FROM procurement_suppliers WHERE id = $1 FOR UPDATE
	`, supplierID).Scan(&item.ID, &item.Name, &item.Kind, &item.CountryCode, &item.TaxID, &item.KPP, &item.DefaultCurrency, &item.Active, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load procurement supplier for deletion: %w", err)
	}

	var used bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM procurement_orders WHERE supplier_id = $1)
		    OR EXISTS (SELECT 1 FROM procurement_documents WHERE supplier_id = $1)
	`, supplierID).Scan(&used)
	if err != nil {
		return fmt.Errorf("check procurement supplier usage: %w", err)
	}
	if used {
		return ErrSupplierInUse
	}
	if err := audit(ctx, tx, actor, "procurement.supplier.delete", "procurement_supplier", supplierID, item); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM procurement_suppliers WHERE id = $1`, supplierID); err != nil {
		return fmt.Errorf("delete procurement supplier: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete supplier: %w", err)
	}
	return nil
}

func (store *PostgresStore) CreateOrder(
	ctx context.Context,
	actor Actor,
	input OrderCreate,
) (OrderSummary, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderSummary{}, fmt.Errorf("begin create procurement order: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var item OrderSummary
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_orders (
			supplier_id, order_number, source_kind, currency, notes, created_by
		)
		SELECT id, $2, $3, $4, $5, $6
		FROM procurement_suppliers
		WHERE id = $1 AND active = TRUE
		RETURNING id, supplier_id, order_number, document_number, document_date,
			source_kind, currency, status, created_at
	`, input.SupplierID, input.OrderNumber, input.SourceKind, input.Currency, input.Notes, actor.CustomerID).Scan(
		&item.ID, &item.SupplierID, &item.OrderNumber, &item.DocumentNumber,
		&item.DocumentDate, &item.SourceKind, &item.Currency, &item.Status, &item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderSummary{}, ErrNotFound
	}
	if err != nil {
		return OrderSummary{}, fmt.Errorf("insert procurement order: %w", err)
	}
	if err := tx.QueryRow(ctx, `SELECT name FROM procurement_suppliers WHERE id = $1`, item.SupplierID).Scan(&item.SupplierName); err != nil {
		return OrderSummary{}, fmt.Errorf("load procurement supplier name: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.order.create", "procurement_order", item.ID, item); err != nil {
		return OrderSummary{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderSummary{}, fmt.Errorf("commit create procurement order: %w", err)
	}
	return item, nil
}

func (store *PostgresStore) CreatePlan(ctx context.Context, actor Actor, input PlanCreate) (OrderSummary, error) {
	if input.SourceKind == "" {
		input.SourceKind = SourceRecommendation
	}
	var calculated []calculatedLine
	var settings PricingSettings
	if input.Costs != nil {
		var err error
		settings, err = store.loadSettings(ctx)
		if err != nil {
			return OrderSummary{}, err
		}
		var kind string
		if err := store.pool.QueryRow(ctx, `SELECT kind FROM procurement_suppliers WHERE id=$1 AND active`, input.SupplierID).Scan(&kind); err != nil {
			return OrderSummary{}, ErrNotFound
		}
		calculated, _, err = calculatePlan(settings, kind, input)
		if err != nil {
			return OrderSummary{}, err
		}
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderSummary{}, fmt.Errorf("begin create procurement plan: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var orderID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_orders (supplier_id, order_number, source_kind, currency, status, created_by, title)
		SELECT id, $2, $4, default_currency, 'ordered', $3, $5
		FROM procurement_suppliers WHERE id = $1 AND active = TRUE RETURNING id
	`, input.SupplierID, input.OrderNumber, actor.CustomerID, input.SourceKind, input.Title).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderSummary{}, ErrNotFound
	}
	if err != nil {
		return OrderSummary{}, fmt.Errorf("insert procurement plan: %w", err)
	}
	for index, source := range input.Items {
		if source.SiteVariantID > 0 {
			err := tx.QueryRow(ctx, `SELECT COALESCE(n.saby_id,'') FROM canonical_product_directory d
            LEFT JOIN saby_nomenclature n ON n.saby_id=d.saby_id AND n.missing_since IS NULL
            WHERE d.variant_id=$1 AND d.active AND d.product_status<>'archived'`, source.SiteVariantID).Scan(&source.SabyID)
			if errors.Is(err, pgx.ErrNoRows) {
				return OrderSummary{}, ErrNotFound
			}
			if err != nil {
				return OrderSummary{}, err
			}
			input.Items[index].SabyID = source.SabyID
		}
		quantity := source.Quantity
		if source.PackageCount > 0 && source.UnitsPerPackage > 0 {
			quantity = source.PackageCount * source.UnitsPerPackage
		}
		if quantity <= 0 {
			return OrderSummary{}, ErrInvalidInput
		}
		loadUnit := strings.TrimSpace(source.LoadUnit)
		if loadUnit == "" {
			loadUnit = "shelf"
		}
		var aliasID int64
		aliasStatus := "new_product"
		if source.SiteVariantID > 0 || strings.TrimSpace(source.SabyID) != "" {
			aliasStatus = "confirmed"
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO procurement_supplier_aliases (supplier_id,raw_name,normalized_name,supplier_article,
				pot_diameter_cm,height_cm,matched_saby_id,match_status,availability_status,
				supplier_category,expected_unit_price,units_per_package,occurrences,last_seen_at)
			VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,'unknown',$9,NULLIF($10::NUMERIC, 0),NULLIF($11,0),1,CURRENT_DATE)
			ON CONFLICT DO NOTHING RETURNING id
		`, input.SupplierID, strings.TrimSpace(source.RawName), normalizeAlias(source.RawName),
			strings.TrimSpace(source.SupplierArticle), source.PotDiameterCM, source.HeightCM,
			strings.TrimSpace(source.SabyID), aliasStatus, strings.TrimSpace(source.Category),
			source.ExpectedUnitPrice, source.UnitsPerPackage).Scan(&aliasID)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, `UPDATE procurement_supplier_aliases SET
				normalized_name=$3, matched_saby_id=CASE WHEN canonical_variant_id IS NULL THEN COALESCE(matched_saby_id,NULLIF($7,'')) ELSE matched_saby_id END,
				match_status=CASE WHEN $7<>'' AND canonical_variant_id IS NULL AND matched_saby_id IS NULL THEN $8::TEXT ELSE match_status END,
				supplier_category=$9,expected_unit_price=NULLIF($10::NUMERIC, 0),units_per_package=NULLIF($11,0),
				occurrences=occurrences+1,last_seen_at=CURRENT_DATE,updated_at=CURRENT_TIMESTAMP
				WHERE supplier_id=$1 AND LOWER(raw_name)=LOWER($2) AND COALESCE(supplier_article,'')=$4
				AND COALESCE(pot_diameter_cm,-1)=COALESCE($5::NUMERIC,-1) AND COALESCE(height_cm,-1)=COALESCE($6::NUMERIC,-1)
				RETURNING id`, input.SupplierID, strings.TrimSpace(source.RawName), normalizeAlias(source.RawName),
				strings.TrimSpace(source.SupplierArticle), source.PotDiameterCM, source.HeightCM,
				strings.TrimSpace(source.SabyID), aliasStatus, strings.TrimSpace(source.Category),
				source.ExpectedUnitPrice, source.UnitsPerPackage).Scan(&aliasID)
		}
		if err != nil {
			return OrderSummary{}, fmt.Errorf("save procurement plan directory entry: %w", err)
		}
		if source.SiteVariantID > 0 {
			tag, err := tx.Exec(ctx, `UPDATE procurement_supplier_aliases SET canonical_variant_id=$2,matched_saby_id=NULLIF($3,''),match_status='confirmed'
                WHERE id=$1 AND (canonical_variant_id IS NULL OR canonical_variant_id=$2)
                    AND (matched_saby_id IS NULL OR matched_saby_id=$3)`, aliasID, source.SiteVariantID, source.SabyID)
			if err != nil {
				return OrderSummary{}, err
			}
			if tag.RowsAffected() == 0 {
				// This supplier name belongs to another SKU. Keep the buyer's
				// choice on this plan without changing that shared mapping.
				aliasID = 0
			}
		}
		if strings.TrimSpace(source.SabyID) == "" {
			rawName := strings.TrimSpace(source.RawName)
			if rawName == "" {
				return OrderSummary{}, ErrInvalidInput
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO procurement_order_lines (procurement_order_id, supplier_alias_id, raw_name, supplier_article,
					ordered_qty, expected_unit_price, load_unit, pot_diameter_cm, height_cm, match_status,canonical_variant_id)
                SELECT $1,a.id,$3,$4,$5,NULLIF($6::NUMERIC,0),$7,$8,$9, CASE WHEN $10::BIGINT>0 OR a.canonical_variant_id IS NOT NULL THEN 'confirmed' ELSE 'new_product' END,COALESCE(NULLIF($10,0),a.canonical_variant_id) FROM (SELECT $2::BIGINT AS alias_id) source LEFT JOIN procurement_supplier_aliases a ON a.id=source.alias_id
			`, orderID, aliasID, rawName, strings.TrimSpace(source.SupplierArticle), quantity,
				source.ExpectedUnitPrice, loadUnit, source.PotDiameterCM, source.HeightCM, source.SiteVariantID)
			if err != nil {
				return OrderSummary{}, fmt.Errorf("insert manual procurement plan line: %w", err)
			}
			continue
		}
		var lineID int64
		insertErr := tx.QueryRow(ctx, `
			INSERT INTO procurement_order_lines (procurement_order_id, supplier_alias_id, saby_id,
				canonical_variant_id, raw_name, supplier_article, ordered_qty, expected_unit_price,
				load_unit, pot_diameter_cm, height_cm, match_status, customer_request)
			SELECT $1, CASE WHEN $11::BIGINT>0 THEN NULLIF($12::BIGINT,0) ELSE alias.id END, nomenclature.saby_id, directory.variant_id,
				$6, $7, $4, NULLIF($5::NUMERIC, 0), $8,
				$9, $10, 'confirmed',
				EXISTS (SELECT 1 FROM procurement_requests r WHERE ((directory.variant_id IS NOT NULL AND r.canonical_variant_id=directory.variant_id)
					OR (r.canonical_variant_id IS NULL AND r.saby_id=nomenclature.saby_id)) AND r.status = 'open')
			FROM saby_nomenclature nomenclature
			LEFT JOIN LATERAL (
				SELECT variant_id FROM canonical_product_directory
				WHERE active AND saby_id=nomenclature.saby_id AND ($11::BIGINT=0 OR variant_id=$11) ORDER BY variant_id LIMIT 1
			) directory ON TRUE
			LEFT JOIN LATERAL (
				SELECT id, raw_name, supplier_article, pot_diameter_cm, height_cm
				FROM procurement_supplier_aliases WHERE supplier_id = $2 AND
					((directory.variant_id IS NOT NULL AND canonical_variant_id=directory.variant_id) OR
					(canonical_variant_id IS NULL AND matched_saby_id=nomenclature.saby_id))
					AND match_status = 'confirmed'
				ORDER BY last_seen_at DESC NULLS LAST, id DESC LIMIT 1
			) alias ON TRUE
			WHERE nomenclature.missing_since IS NULL AND nomenclature.saby_id = $3
			RETURNING procurement_order_lines.id
		`, orderID, input.SupplierID, source.SabyID, quantity, source.ExpectedUnitPrice,
			strings.TrimSpace(source.RawName), strings.TrimSpace(source.SupplierArticle), loadUnit,
			source.PotDiameterCM, source.HeightCM, source.SiteVariantID, aliasID).Scan(&lineID)
		if insertErr != nil {
			if errors.Is(insertErr, pgx.ErrNoRows) {
				return OrderSummary{}, ErrNotFound
			}
			return OrderSummary{}, fmt.Errorf("insert procurement plan line: %w", insertErr)
		}
		if err := allocateRequests(ctx, tx, lineID, source.SabyID, quantity); err != nil {
			return OrderSummary{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement_supplier_products (supplier_id, saby_id, canonical_variant_id,
				supplier_article, availability_status, updated_by)
			SELECT $1, nomenclature.saby_id, directory.variant_id, $3, 'unknown', $4
			FROM saby_nomenclature nomenclature
			LEFT JOIN LATERAL (
				SELECT variant_id FROM canonical_product_directory
				WHERE active AND saby_id=nomenclature.saby_id AND ($5::BIGINT=0 OR variant_id=$5) ORDER BY variant_id LIMIT 1
			) directory ON TRUE
			WHERE nomenclature.saby_id=$2
			ON CONFLICT (supplier_id, saby_id) DO UPDATE SET
				canonical_variant_id=COALESCE(EXCLUDED.canonical_variant_id, procurement_supplier_products.canonical_variant_id),
				supplier_article=CASE WHEN EXCLUDED.supplier_article<>'' THEN EXCLUDED.supplier_article ELSE procurement_supplier_products.supplier_article END,
				updated_by=EXCLUDED.updated_by, updated_at=CURRENT_TIMESTAMP
		`, input.SupplierID, source.SabyID, strings.TrimSpace(source.SupplierArticle), actor.CustomerID, source.SiteVariantID); err != nil {
			return OrderSummary{}, fmt.Errorf("link procurement plan product to supplier: %w", err)
		}
	}
	if input.Costs != nil {
		if err := savePlanCalculation(ctx, tx, orderID, input, calculated, settings); err != nil {
			return OrderSummary{}, err
		}
	}
	order, err := loadOrderSummary(ctx, tx, orderID)
	if err != nil {
		return OrderSummary{}, err
	}
	if err := audit(ctx, tx, actor, "procurement.plan.create", "procurement_order", orderID, input); err != nil {
		return OrderSummary{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderSummary{}, fmt.Errorf("commit procurement plan: %w", err)
	}
	return order, nil
}

func (store *PostgresStore) OrderDetail(ctx context.Context, orderID int64) (OrderDetail, error) {
	repairTx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("begin invoice trolley repair: %w", err)
	}
	if err := repairStoredInvoiceLoadUnits(ctx, repairTx, orderID); err != nil {
		_ = repairTx.Rollback(ctx)
		return OrderDetail{}, err
	}
	if err := repairTx.Commit(ctx); err != nil {
		return OrderDetail{}, fmt.Errorf("commit invoice trolley repair: %w", err)
	}
	order, err := loadOrderSummary(ctx, store.pool, orderID)
	if err != nil {
		return OrderDetail{}, err
	}
	settings, err := store.loadSettings(ctx)
	if err != nil {
		return OrderDetail{}, err
	}
	var detail OrderDetail
	detail.Order = order
	detail.Costs.CurrentDefaultExchangeRate = settings.DefaultExchangeRate
	err = store.pool.QueryRow(ctx, `
		SELECT COALESCE(exchange_rate, 0)::DOUBLE PRECISION,
			trolley_cost_currency::DOUBLE PRECISION, trolley_cost_rub::DOUBLE PRECISION,
			delivery_to_moscow_rub::DOUBLE PRECISION, delivery_to_ryazan_rub::DOUBLE PRECISION,additional_costs_rub::DOUBLE PRECISION,supplier_charges_rub::DOUBLE PRECISION,returnable_deposit_rub::DOUBLE PRECISION
		FROM procurement_orders WHERE id = $1
	`, orderID).Scan(&detail.Costs.ExchangeRate, &detail.Costs.TrolleyCostCurrency, &detail.Costs.TrolleyCostRUB,
		&detail.Costs.DeliveryToMoscowRUB, &detail.Costs.DeliveryToRyazanRUB, &detail.Costs.AdditionalCostsRUB, &detail.Costs.SupplierChargesRUB, &detail.Costs.ReturnableDepositRUB)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("load procurement order costs: %w", err)
	}
	rows, err := store.pool.Query(ctx, `
		SELECT l.id, l.canonical_variant_id, COALESCE(l.saby_id, ''), COALESCE(n.code, ''), COALESCE(n.name, ''), l.raw_name,
			l.supplier_article, l.supplier_category, l.package_count, l.units_per_package,
			l.invoice_raw_name, l.invoice_supplier_article, l.reconciliation_status,
			l.invoice_excluded, l.invoice_exclusion_reason, COALESCE(l.invoiced_qty, l.ordered_qty),
			l.ordered_qty, l.invoiced_qty,
			COALESCE(l.unit_price, l.expected_unit_price, 0)::DOUBLE PRECISION,
			l.expected_unit_price::DOUBLE PRECISION, l.load_unit,
			l.pot_diameter_cm::DOUBLE PRECISION, l.height_cm::DOUBLE PRECISION, l.match_status,
			l.purchase_unit_rub::DOUBLE PRECISION, l.trolley_delivery_unit_rub::DOUBLE PRECISION,
			l.ryazan_delivery_unit_rub::DOUBLE PRECISION, l.unit_cost_rub::DOUBLE PRECISION,
			pv.current_unit_cost_rub::DOUBLE PRECISION,COALESCE(pv.current_unit_cost_kind,''),pv.current_unit_cost_effective_at,
			COALESCE(pv.base_price_minor, 0)::DOUBLE PRECISION / 100,
			l.proposed_retail_rub, l.proposed_marketplace_rub,
			l.proposed_marketplace_strike_rub, l.customer_request,
			l.comparison_accepted, l.comparison_note, l.invoice_components,
            CASE WHEN alias.id IS NOT NULL THEN jsonb_build_object(
              'id',alias.id,'supplierId',alias.supplier_id,'rawName',alias.raw_name,
              'supplierArticle',alias.supplier_article,'potDiameterCm',alias.pot_diameter_cm,
              'heightCm',alias.height_cm,'matchStatus',alias.match_status) END,
            l.receiving_mode,l.customer_handed_over,l.channel_costs,l.channel_quotes,l.channel_prices,l.dimensions_reviewed,l.retail_override_rub,l.additional_purchase_unit_rub::DOUBLE PRECISION,l.baseline_site_price_minor::DOUBLE PRECISION/100,COALESCE(pv.label,''),
            COALESCE(p.name,''),variant_numeric_attribute(pv.id,'pot_diameter_cm')::DOUBLE PRECISION,
            variant_numeric_attribute(pv.id,'height_cm')::DOUBLE PRECISION,
            delivery_size.pot_diameter_cm::float8, delivery_size.height_cm::float8, l.procurement_document_id, invoice_size.pot_diameter_cm::float8, invoice_size.height_cm::float8, rs.pot_diameter_cm::float8,rs.height_cm::float8,
            COALESCE((SELECT jsonb_agg(jsonb_build_object('sabyId',child.saby_id,'name',n.name,'code',n.code,'quantity',child.invoiced_qty,'currentRetailRub',COALESCE(child.baseline_site_price_minor,child_variant.base_price_minor,0)::NUMERIC/100) ORDER BY child.id)
             FROM procurement_order_lines child JOIN saby_nomenclature n ON n.saby_id=child.saby_id
             LEFT JOIN product_variants child_variant ON child_variant.id=child.canonical_variant_id
             WHERE child.receiving_parent_line_id=l.id AND child.reconciliation_status<>'superseded'),'[]'::jsonb)
		FROM procurement_order_lines l
        LEFT JOIN procurement_supplier_aliases alias ON alias.id=l.supplier_alias_id
		LEFT JOIN saby_nomenclature n ON n.saby_id = l.saby_id
		LEFT JOIN product_variants pv ON pv.id=l.canonical_variant_id
        LEFT JOIN products p ON p.id=pv.product_id
        LEFT JOIN procurement_delivery_dimensions delivery_size ON delivery_size.line_id=l.id
        LEFT JOIN procurement_invoice_dimensions invoice_size ON invoice_size.line_id=l.id
        LEFT JOIN procurement_receipt_sizes rs ON rs.order_line_id=l.id AND rs.document_id=l.procurement_document_id AND rs.variant_id=l.canonical_variant_id
		WHERE l.procurement_order_id = $1 AND l.receiving_parent_line_id IS NULL AND l.reconciliation_status <> 'superseded'
		ORDER BY l.load_unit, l.id
	`, orderID)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("query procurement order lines: %w", err)
	}
	defer rows.Close()
	detail.Lines = make([]OrderLine, 0)
	for rows.Next() {
		var line OrderLine
		if err := rows.Scan(&line.ID, &line.CanonicalVariantID, &line.SabyID, &line.SabyCode, &line.SabyName, &line.RawName,
			&line.SupplierArticle, &line.SupplierCategory, &line.PackageCount, &line.UnitsPerPackage,
			&line.InvoiceRawName, &line.InvoiceSupplierArticle, &line.ReconciliationStatus,
			&line.InvoiceExcluded, &line.InvoiceExclusionReason,
			&line.Quantity, &line.OrderedQuantity, &line.InvoicedQuantity,
			&line.UnitPrice, &line.ExpectedUnitPrice, &line.LoadUnit,
			&line.PotDiameterCM, &line.HeightCM, &line.MatchStatus,
			&line.PurchaseUnitRUB, &line.TrolleyDeliveryUnitRUB, &line.RyazanDeliveryUnitRUB,
			&line.UnitCostRUB, &line.CurrentUnitCostRUB, &line.CurrentUnitCostKind, &line.CurrentUnitCostEffectiveAt,
			&line.CurrentRetailRUB, &line.ProposedRetailRUB,
			&line.ProposedMarketplaceRUB, &line.ProposedMarketplaceStrikeRUB,
			&line.CustomerRequest, &line.ComparisonAccepted, &line.ComparisonNote, &line.InvoiceComponents, &line.MatchAlias, &line.ReceivingMode, &line.CustomerHandedOver, &line.ChannelCosts, &line.ChannelQuotes, &line.ChannelPrices, &line.DimensionsReviewed, &line.RetailOverrideRUB, &line.AdditionalPurchaseUnitRUB, &line.LabelRetailRUB, &line.CatalogueLabel, &line.CatalogueName, &line.CataloguePotDiameterCM, &line.CatalogueHeightCM, &line.DeliveryPotDiameterCM, &line.DeliveryHeightCM, &line.InvoiceDocumentID, &line.InvoicePotDiameterCM, &line.InvoiceHeightCM, &line.ReceiptPotDiameterCM, &line.ReceiptHeightCM, &line.ReceivingAllocations); err != nil {
			return OrderDetail{}, fmt.Errorf("scan procurement order line: %w", err)
		}
		if line.ReceivingMode != "catalog" {
			line.CatalogueLabel = ""
			line.CurrentRetailRUB = 0
			line.CurrentUnitCostRUB = nil
			line.CurrentUnitCostKind = ""
			line.CurrentUnitCostEffectiveAt = nil
		}
		line.DimensionWarning = dimensionWarning(line.PotDiameterCM, line.HeightCM, line.MatchAlias, line.DimensionsReviewed, line.CatalogueLabel)
		if line.MatchAlias != nil {
			line.MatchAlias.SupplierName = order.SupplierName
		}
		if line.ReceivingMode == "catalog" && line.CanonicalVariantID != nil && line.ProposedRetailRUB != nil {
			line.PriceChangeNeeded = priceChangeNeeded(line.CurrentRetailRUB, *line.ProposedRetailRUB, settings.PriceChangeThreshold)
			if line.RetailOverrideRUB != nil && line.CurrentRetailRUB != float64(*line.ProposedRetailRUB) {
				line.PriceChangeNeeded = true
			}
			if q, ok := line.ChannelQuotes["site"]; ok && q.BreakEvenRUB != nil && line.CurrentRetailRUB <= float64(*q.BreakEvenRUB) {
				line.PriceChangeNeeded = true
			}
		}
		if line.LabelRetailRUB != nil && line.ProposedRetailRUB != nil {
			line.LabelReprintNeeded = priceChangeNeeded(*line.LabelRetailRUB, *line.ProposedRetailRUB, settings.PriceChangeThreshold)
			if line.RetailOverrideRUB != nil && *line.LabelRetailRUB != float64(*line.ProposedRetailRUB) {
				line.LabelReprintNeeded = true
			}
			if q := line.ChannelQuotes["site"]; q.BreakEvenRUB != nil && *line.LabelRetailRUB <= float64(*q.BreakEvenRUB) && *line.LabelRetailRUB != float64(*line.ProposedRetailRUB) {
				line.LabelReprintNeeded = true
			}
		}
		if line.ProposedRetailRUB != nil {
			for i := range line.ReceivingAllocations {
				part := &line.ReceivingAllocations[i]
				part.PriceChangeNeeded = priceChangeNeeded(part.CurrentRetailRUB, *line.ProposedRetailRUB, settings.PriceChangeThreshold) || (line.RetailOverrideRUB != nil && part.CurrentRetailRUB != float64(*line.ProposedRetailRUB))
			}
		}
		detail.Lines = append(detail.Lines, line)
	}
	if err := rows.Err(); err != nil {
		return OrderDetail{}, err
	}
	for index := range detail.Lines {
		line := &detail.Lines[index]
		line.ComparisonMismatch = !line.InvoiceExcluded && (line.ReconciliationStatus == "changed" || line.ReconciliationStatus == "missing" || line.ReconciliationStatus == "added")
	}
	if oneOf(order.Status, "ready_to_receive", "received") {
		if err := store.loadPublicationValues(ctx, &detail); err != nil {
			return OrderDetail{}, err
		}
	}
	detail.UnifiedPreview, err = loadUnifiedOrderPreview(ctx, store.pool, settings, orderID)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("load unified price preview: %w", err)
	}
	detail.Batches, err = store.listBatches(ctx, orderID)
	if err != nil {
		return OrderDetail{}, err
	}
	detail.Validation, err = store.loadOrderValidation(ctx, orderID, detail)
	if err != nil {
		return OrderDetail{}, err
	}
	return detail, nil
}

func (store *PostgresStore) loadOrderValidation(ctx context.Context, orderID int64, detail OrderDetail) (OrderValidation, error) {
	result := OrderValidation{Blockers: make([]string, 0)}
	var kind, status string
	var documents int
	if err := store.pool.QueryRow(ctx, `
		SELECT s.kind, o.status,
			COUNT(d.id) FILTER (WHERE d.superseded_at IS NULL)::INTEGER,
			COUNT(d.id) FILTER (WHERE d.superseded_at IS NULL AND d.arithmetic_status <> 'ok')::INTEGER,
			COUNT(DISTINCT NULLIF(BTRIM(l.load_unit), '')) FILTER (WHERE l.match_status IN ('confirmed','deferred') AND l.receiving_parent_line_id IS NULL
				AND NOT l.invoice_excluded AND l.reconciliation_status <> 'superseded'
				AND BTRIM(l.load_unit) ~ '^[0-9]+$')::INTEGER
		FROM procurement_orders o
		JOIN procurement_suppliers s ON s.id = o.supplier_id
		LEFT JOIN procurement_documents d ON d.procurement_order_id = o.id
		LEFT JOIN procurement_order_lines l ON l.procurement_order_id = o.id
		WHERE o.id = $1 GROUP BY s.kind, o.status
	`, orderID).Scan(&kind, &status, &documents, &result.ArithmeticMismatch, &result.TrolleyCount); err != nil {
		return OrderValidation{}, fmt.Errorf("validate procurement order: %w", err)
	}
	// The joins above multiply documents by lines; use an exact document count.
	if err := store.pool.QueryRow(ctx, `
		SELECT COUNT(*)::INTEGER, COUNT(*) FILTER (WHERE arithmetic_status <> 'ok')::INTEGER
		FROM procurement_documents WHERE procurement_order_id = $1 AND superseded_at IS NULL
	`, orderID).Scan(&documents, &result.ArithmeticMismatch); err != nil {
		return OrderValidation{}, fmt.Errorf("validate procurement documents: %w", err)
	}
	allocatedTrolley, allocatedRyazan := new(big.Rat), new(big.Rat)

	for _, line := range detail.Lines {
		if line.InvoiceExcluded {
			continue
		}
		if line.MatchStatus != "confirmed" && line.MatchStatus != "ignored" && line.MatchStatus != "deferred" {
			result.Unmatched++
		}
		if line.ReceivingMode == "awaiting_catalog" {
			result.PendingCatalog++
		}
		if line.ReceivingMode == "assortment" {
			allocated := 0
			for _, part := range line.ReceivingAllocations {
				allocated += part.Quantity
			}
			if allocated != line.Quantity || allocated <= 0 {
				result.PendingAssortments++
			}
		}
		if line.MatchStatus != "confirmed" && line.MatchStatus != "deferred" {
			continue
		}
		if documents > 0 && (line.InvoicedQuantity == nil || line.Quantity <= 0 || line.UnitPrice <= 0) {
			result.InvalidLines++
		}
		if line.ComparisonMismatch && !line.ComparisonAccepted {
			result.ComparisonMismatch++
		}
		if kind == KindInternational && (line.DeliveryPotDiameterCM == nil || *line.DeliveryPotDiameterCM <= 0 || line.DeliveryHeightCM == nil || *line.DeliveryHeightCM <= 0) {
			result.MissingDimensions++
		}
		if kind == KindInternational && documents > 0 && !validInvoiceLoadUnit(line.LoadUnit) {
			result.MissingLoadUnits++
		}
		quantity := float64(line.Quantity)
		if line.TrolleyDeliveryUnitRUB != nil {
			allocatedTrolley.Add(allocatedTrolley, new(big.Rat).Mul(money.Decimal(*line.TrolleyDeliveryUnitRUB), money.Decimal(quantity)))
		}
		if line.RyazanDeliveryUnitRUB != nil {
			allocatedRyazan.Add(allocatedRyazan, new(big.Rat).Mul(money.Decimal(*line.RyazanDeliveryUnitRUB), money.Decimal(quantity)))
		}
	}
	result.AllocatedTrolleyRUB = decimalFloat(allocatedTrolley)
	result.AllocatedRyazanRUB = decimalFloat(allocatedRyazan)
	if kind == KindInternational {
		result.ExpectedTrolleyRUB = detail.Costs.DeliveryToMoscowRUB
		if result.ExpectedTrolleyRUB == 0 {
			result.ExpectedTrolleyRUB = decimalProduct(float64(result.TrolleyCount), detail.Costs.TrolleyCostRUB)
		}
	} else {
		result.ExpectedTrolleyRUB = detail.Costs.DeliveryToMoscowRUB
	}
	result.ExpectedRyazanRUB = detail.Costs.DeliveryToRyazanRUB
	if documents == 0 {
		result.Blockers = append(result.Blockers, "Не загружен инвойс или счёт")
	}
	if result.ArithmeticMismatch > 0 {
		result.Blockers = append(result.Blockers, "Итог документа не совпадает с суммой строк")
	}
	if result.Unmatched > 0 {
		result.Blockers = append(result.Blockers, fmt.Sprintf("Не сопоставлены позиции: %d", result.Unmatched))
	}
	if result.ComparisonMismatch > 0 {
		result.Blockers = append(result.Blockers, fmt.Sprintf("Не подтверждено расхождений заказа и инвойса: %d", result.ComparisonMismatch))
	}
	if result.MissingDimensions > 0 {
		result.Blockers = append(result.Blockers, fmt.Sprintf("Укажите недостающие размеры для расчёта доставки. Строк: %d", result.MissingDimensions))
	}
	if result.MissingLoadUnits > 0 {
		result.Blockers = append(result.Blockers, fmt.Sprintf("Не указана телега: %d", result.MissingLoadUnits))
	}
	if result.InvalidLines > 0 {
		result.Blockers = append(result.Blockers, fmt.Sprintf("В инвойсе нет количества или цены: %d", result.InvalidLines))
	}
	result.CanCalculate = status != "received" && status != "cancelled" && len(result.Blockers) == 0
	result.CanPrepareActions = status == "ready_to_receive" && result.CanCalculate && detail.Order.Status == "ready_to_receive"
	if result.CanPrepareActions {
		regular, mixes, err := receiptCardGaps(ctx, store.pool, orderID)
		if err != nil {
			return OrderValidation{}, err
		}
		result.MissingReceiptSabyCards, result.MissingMixReceiptSabyCards = regular, mixes
		var hasRegular, hasMixes bool
		for _, line := range detail.Lines {
			if line.InvoiceExcluded || line.Quantity <= 0 {
				continue
			}
			hasRegular = hasRegular || (line.ReceivingMode == "catalog" && line.MatchStatus == "confirmed")
			hasMixes = hasMixes || line.ReceivingMode == "assortment"
		}
		result.CanPrepareReceipt = hasRegular && result.PendingCatalog == 0 && regular == 0
		result.CanPrepareMixReceipt = hasMixes && result.PendingAssortments == 0 && mixes == 0
		for _, batch := range detail.Batches {
			for _, item := range batch.Items {
				if item.Channel != "saby_receipt" || item.Status == "draft" ||
					(batch.Status == "cancelled" && item.Attempts == 0 && item.ExternalOperationID == "" && item.Status != "completed") {
					continue
				}
				if item.ReceiptScope != "mixes" {
					result.CanPrepareReceipt = false
				}
				if item.ReceiptScope != "regular" {
					result.CanPrepareMixReceipt = false
				}
			}
		}
		result.CanCompleteReceipt, err = canCompleteReceipt(ctx, store.pool, orderID)
		if err != nil {
			return OrderValidation{}, err
		}
	}
	return result, nil
}

func (store *PostgresStore) CalculateOrder(ctx context.Context, actor Actor, orderID int64, input CalculationInput) (OrderDetail, error) {
	settings, err := store.loadSettings(ctx)
	if err != nil {
		return OrderDetail{}, err
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("begin procurement calculation: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var kind, status string
	if err := tx.QueryRow(ctx, `
		SELECT s.kind, o.status FROM procurement_orders o
		JOIN procurement_suppliers s ON s.id = o.supplier_id
		WHERE o.id = $1 FOR UPDATE OF o
	`, orderID).Scan(&kind, &status); errors.Is(err, pgx.ErrNoRows) {
		return OrderDetail{}, ErrNotFound
	} else if err != nil {
		return OrderDetail{}, fmt.Errorf("lock procurement order: %w", err)
	}
	if status == "received" || status == "cancelled" {
		return OrderDetail{}, ErrInvalidInput
	}
	var activeApproved bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM procurement_action_batches
			WHERE procurement_order_id = $1 AND status NOT IN ('draft', 'cancelled', 'completed'))
		OR `+dispatchedSplitReceiptSQL, orderID).Scan(&activeApproved); err != nil {
		return OrderDetail{}, fmt.Errorf("check active procurement actions: %w", err)
	}
	if activeApproved {
		if err := refreshPricesAfterTerminalActions(ctx, tx, actor, orderID, input, settings); err != nil {
			return OrderDetail{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderDetail{}, fmt.Errorf("commit procurement price refresh: %w", err)
		}
		return store.OrderDetail(ctx, orderID)
	}

	// A Saby card may have been selected before its site SKU was imported.
	// Resolve only a single active SKU; never replace an explicit variant choice.
	if err := resolveNewlyImportedProcurementVariants(ctx, tx, orderID); err != nil {
		return OrderDetail{}, fmt.Errorf("resolve newly imported procurement variants: %w", err)
	}

	// The confirmed supplier alias is the operator's explicit identity decision.
	// Older imports can still carry the pre-match Saby id on the order line
	// (notably when a Saby-only product was created after the invoice arrived).
	// Reconcile that stale identity immediately before recalculation so the new
	// marketplace price is written against the product the manager actually
	// selected. Ignored/excluded/history rows are deliberately left untouched.
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_order_lines line SET
			saby_id=alias.matched_saby_id,
			canonical_variant_id=alias.canonical_variant_id,
			match_status='confirmed',
			purchase_unit_rub=NULL,additional_purchase_unit_rub=NULL,trolley_delivery_unit_rub=NULL,
			ryazan_delivery_unit_rub=NULL,unit_cost_rub=NULL,
			proposed_retail_rub=NULL,proposed_marketplace_rub=NULL,
			proposed_marketplace_strike_rub=NULL,channel_quotes='{}'::JSONB,baseline_site_price_minor=NULL,updated_at=CURRENT_TIMESTAMP
		FROM procurement_supplier_aliases alias
		WHERE line.procurement_order_id=$1
			AND line.supplier_alias_id=alias.id
			AND alias.match_status='confirmed'
			AND alias.matched_saby_id IS NOT NULL
            AND (line.canonical_variant_id IS NULL OR line.canonical_variant_id=alias.canonical_variant_id)
			AND line.match_status<>'ignored' AND line.receiving_mode='catalog'
            AND (jsonb_array_length(line.invoice_components)=0 OR line.match_status='confirmed')
			AND NOT line.invoice_excluded
			AND line.reconciliation_status<>'superseded'
			AND (
				line.saby_id IS DISTINCT FROM alias.matched_saby_id
				OR line.canonical_variant_id IS DISTINCT FROM alias.canonical_variant_id
				OR line.match_status IS DISTINCT FROM 'confirmed'
			)
	`, orderID); err != nil {
		return OrderDetail{}, fmt.Errorf("reconcile procurement line identity before calculation: %w", err)
	}
	if kind == KindInternational {
		if err := repairStoredInvoiceLoadUnits(ctx, tx, orderID); err != nil {
			return OrderDetail{}, err
		}
	}
	type sourceLine struct {
		id                     int64
		quantity               int
		unitPrice, pot, height float64
		invoicedQty            *int
		matchStatus, loadUnit  string
		reconciliationStatus   string
		channelCosts           map[string]ChannelCosts
		channelPrices          map[string]int64
		retailOverride         *int64
		comparisonAccepted     bool
		currentRetail          float64
	}
	rows, err := tx.Query(ctx, `
		SELECT id, COALESCE(invoiced_qty, ordered_qty), COALESCE(unit_price, expected_unit_price, 0)::DOUBLE PRECISION,
			COALESCE(sz.pot_diameter_cm,0)::float8, COALESCE(sz.height_cm,0)::float8, match_status, load_unit,
			invoiced_qty, comparison_accepted,
			reconciliation_status,channel_costs,channel_prices,retail_override_rub,
            COALESCE((SELECT base_price_minor::DOUBLE PRECISION/100 FROM product_variants WHERE id=canonical_variant_id),0)
		FROM procurement_order_lines LEFT JOIN procurement_delivery_dimensions sz ON sz.line_id=procurement_order_lines.id WHERE procurement_order_id = $1 AND receiving_parent_line_id IS NULL
			AND reconciliation_status<>'superseded' AND NOT invoice_excluded
			AND (reconciliation_status<>'added' OR comparison_accepted) FOR UPDATE OF procurement_order_lines
	`, orderID)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("lock procurement lines: %w", err)
	}
	lines := make([]sourceLine, 0)
	totalHeightUnits := 0.0
	loadVolumes := make(map[string]float64)
	for rows.Next() {
		var line sourceLine
		if err := rows.Scan(&line.id, &line.quantity, &line.unitPrice, &line.pot, &line.height, &line.matchStatus,
			&line.loadUnit, &line.invoicedQty, &line.comparisonAccepted,
			&line.reconciliationStatus, &line.channelCosts, &line.channelPrices, &line.retailOverride, &line.currentRetail); err != nil {
			rows.Close()
			return OrderDetail{}, fmt.Errorf("scan procurement calculation line: %w", err)
		}
		if line.matchStatus != "confirmed" && line.matchStatus != "ignored" && line.matchStatus != "deferred" {
			rows.Close()
			return OrderDetail{}, ErrInvalidInput
		}
		if line.matchStatus == "confirmed" || line.matchStatus == "deferred" {
			if line.quantity <= 0 || line.unitPrice <= 0 || line.invoicedQty == nil {
				rows.Close()
				return OrderDetail{}, ErrInvalidInput
			}
			if kind == KindInternational && (line.pot <= 0 || line.height <= 0 || !validInvoiceLoadUnit(line.loadUnit)) {
				rows.Close()
				return OrderDetail{}, ErrInvalidInput
			}
			totalHeightUnits += line.height * float64(line.quantity)
			if kind == KindInternational {
				volume := math.Pi * math.Pow(line.pot/2, 2) * line.height
				loadVolumes[line.loadUnit] += volume * float64(line.quantity)
			}
		}
		if (line.reconciliationStatus == "changed" || line.reconciliationStatus == "missing" || line.reconciliationStatus == "added") && !line.comparisonAccepted {
			rows.Close()
			return OrderDetail{}, ErrInvalidInput
		}
		lines = append(lines, line)
	}
	rows.Close()
	if len(lines) == 0 {
		return OrderDetail{}, ErrInvalidInput
	}
	deliveryToMoscowRUB := input.DeliveryToMoscowRUB
	if deliveryToMoscowRUB == 0 && input.TrolleyCostRUB > 0 {
		deliveryToMoscowRUB = input.TrolleyCostRUB * float64(len(loadVolumes))
	}
	perTrolleyRUB := 0.0
	perTrolleyRUB = deliveryPerTrolley(deliveryToMoscowRUB, len(loadVolumes))
	var documentCount, arithmeticMismatch int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::INTEGER, COUNT(*) FILTER (WHERE arithmetic_status <> 'ok')::INTEGER
		FROM procurement_documents WHERE procurement_order_id = $1 AND superseded_at IS NULL
	`, orderID).Scan(&documentCount, &arithmeticMismatch); err != nil {
		return OrderDetail{}, fmt.Errorf("validate documents before calculation: %w", err)
	}
	if documentCount == 0 || arithmeticMismatch > 0 || (kind == KindInternational && input.DeliveryToRyazanRUB > 0 && totalHeightUnits <= 0) {
		return OrderDetail{}, ErrInvalidInput
	}
	supplierCharges, deposit, err := loadSupplierCharges(ctx, tx, orderID, input.ExchangeRate)
	if err != nil {
		return OrderDetail{}, err
	}
	if !finiteNonnegative(input.AdditionalCostsRUB) || input.AdditionalCostsRUB > 1e12 {
		return OrderDetail{}, ErrInvalidInput
	}
	extraWeights := []allocationWeight{}
	for _, line := range lines {
		if line.matchStatus == "confirmed" || line.matchStatus == "deferred" {
			extraWeights = append(extraWeights, allocationWeight{ID: line.id, Weight: decimalProduct(line.unitPrice, float64(line.quantity)), Quantity: line.quantity})
		}
	}
	extraPerUnit := allocateMoneyPerUnit(supplierCharges+input.AdditionalCostsRUB, extraWeights)
	if _, err := tx.Exec(ctx, `UPDATE procurement_orders SET supplier_charges_rub=$2,returnable_deposit_rub=$3,additional_costs_rub=$4 WHERE id=$1`, orderID, supplierCharges, deposit, input.AdditionalCostsRUB); err != nil {
		return OrderDetail{}, err
	}
	moscowWeights := make([]allocationWeight, 0, len(lines))
	ryazanWeights := make([]allocationWeight, 0, len(lines))
	for _, line := range lines {
		if line.matchStatus != "confirmed" && line.matchStatus != "deferred" {
			continue
		}
		if kind == KindInternational && loadVolumes[line.loadUnit] > 0 && len(loadVolumes) > 0 {
			unitVolume := math.Pi * math.Pow(line.pot/2, 2) * line.height
			moscowWeights = append(moscowWeights, allocationWeight{ID: line.id,
				Weight: unitVolume * float64(line.quantity) / loadVolumes[line.loadUnit] / float64(len(loadVolumes)), Quantity: line.quantity})
		}
		if kind == KindDomestic {
			moscowWeights = append(moscowWeights, allocationWeight{ID: line.id, Weight: decimalProduct(line.unitPrice, float64(line.quantity)), Quantity: line.quantity})
			ryazanWeights = append(ryazanWeights, allocationWeight{ID: line.id, Weight: decimalProduct(line.unitPrice, float64(line.quantity)), Quantity: line.quantity})
		} else if totalHeightUnits > 0 {
			ryazanWeights = append(ryazanWeights, allocationWeight{ID: line.id,
				Weight: line.height * float64(line.quantity), Quantity: line.quantity})
		}
	}
	moscowPerUnit := allocateMoneyPerUnit(deliveryToMoscowRUB, moscowWeights)
	ryazanPerUnit := allocateMoneyPerUnit(input.DeliveryToRyazanRUB, ryazanWeights)
	for _, line := range lines {
		if line.matchStatus == "ignored" {
			continue
		}
		calculated := calculateAllocatedLine(
			settings, kind, line.unitPrice, input.ExchangeRate,
			moscowPerUnit[line.id], ryazanPerUnit[line.id], extraPerUnit[line.id],
		)
		// A suppressed small site change must not anchor MP prices to a price
		// that will never be published. Keep the current profitable site price.
		if line.retailOverride == nil && line.currentRetail > 0 && math.Trunc(line.currentRetail) == line.currentRetail && !priceChangeNeeded(line.currentRetail, calculated.ProposedRetailRUB, settings.PriceChangeThreshold) {
			q := calculateChannelQuotes(settings, calculated.UnitCostRUB, int64(line.currentRetail), line.channelCosts)
			if q["site"].PriceRUB != nil {
				calculated.ProposedRetailRUB = int64(line.currentRetail)
			}
		}
		if line.retailOverride != nil {
			calculated.ProposedRetailRUB = *line.retailOverride
		}
		quotes, err := json.Marshal(calculateChannelQuotes(settings, calculated.UnitCostRUB, calculated.ProposedRetailRUB, line.channelCosts, line.channelPrices))
		if err != nil {
			return OrderDetail{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement_order_lines SET purchase_unit_rub = $2,
				trolley_delivery_unit_rub = $3, ryazan_delivery_unit_rub = $4,
				unit_cost_rub = $5, proposed_retail_rub = $6,
				proposed_marketplace_rub = NULL, proposed_marketplace_strike_rub = NULL,channel_quotes=$7::JSONB,additional_purchase_unit_rub=$8,
				baseline_site_price_minor = (SELECT pv.base_price_minor FROM product_variants pv WHERE pv.id=procurement_order_lines.canonical_variant_id),
				updated_at = CURRENT_TIMESTAMP WHERE id = $1
		`, line.id, calculated.PurchaseUnitRUB, calculated.TrolleyDeliveryUnitRUB,
			calculated.RyazanDeliveryUnitRUB, calculated.UnitCostRUB,
			calculated.ProposedRetailRUB, string(quotes), calculated.AdditionalPurchaseUnitRUB); err != nil {
			return OrderDetail{}, fmt.Errorf("save procurement calculation line: %w", err)
		}
	}
	if err := syncReceivingChildCosts(ctx, tx, orderID, 0); err != nil {
		return OrderDetail{}, err
	}
	if err := saveUnifiedOrderQuotes(ctx, tx, settings, orderID); err != nil {
		return OrderDetail{}, err
	}
	// A calculation describes the incoming batch. It cannot change the cost
	// of stock already held; actual costs are recorded after verified receipt.
	snapshot, err := json.Marshal(settings)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("encode procurement calculation settings: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP
		WHERE procurement_order_id = $1 AND status = 'draft'
	`, orderID); err != nil {
		return OrderDetail{}, fmt.Errorf("cancel stale procurement batches: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_orders SET exchange_rate = $2, trolley_cost_currency = $3, trolley_cost_rub = $4,
			delivery_to_moscow_rub = $5, delivery_to_ryazan_rub = $6, calculation_version = $7,
			calculation_settings = $8, calculated_at = CURRENT_TIMESTAMP,
			status = 'ready_to_receive', updated_at = CURRENT_TIMESTAMP WHERE id = $1
	`, orderID, input.ExchangeRate, input.TrolleyCostCurrency, perTrolleyRUB, deliveryToMoscowRUB,
		input.DeliveryToRyazanRUB, settings.Version, snapshot); err != nil {
		return OrderDetail{}, fmt.Errorf("save procurement calculation: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.order.calculate", "procurement_order", orderID, input); err != nil {
		return OrderDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderDetail{}, fmt.Errorf("commit procurement calculation: %w", err)
	}
	return store.OrderDetail(ctx, orderID)
}

func (store *PostgresStore) ImportDocument(
	ctx context.Context,
	actor Actor,
	input DocumentUpload,
	parsed ParsedDocument,
) (ImportResult, error) {
	if store.fileStorage == nil || !store.fileStorage.Configured() {
		return ImportResult{}, fileassets.ErrUnavailable
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return ImportResult{}, fmt.Errorf("begin import procurement document: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var supplierName, supplierKind, supplierCurrency string
	if err := tx.QueryRow(ctx, `
		SELECT name, kind, default_currency FROM procurement_suppliers WHERE id = $1 AND active = TRUE FOR SHARE
	`, input.SupplierID).Scan(&supplierName, &supplierKind, &supplierCurrency); errors.Is(err, pgx.ErrNoRows) {
		return ImportResult{}, ErrNotFound
	} else if err != nil {
		return ImportResult{}, fmt.Errorf("load procurement supplier: %w", err)
	}
	if supplierKind == KindDomestic && (parsed.ParserKind != "domestic_payment_invoice" || parsed.Currency != "RUB") ||
		supplierKind == KindInternational && (parsed.ParserKind != "holland_packing_list" || parsed.Currency != supplierCurrency) {
		return ImportResult{}, ErrUnsupportedDocument
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(input.Content))
	if existing, order, found, err := loadDocumentByHash(ctx, tx, input.SupplierID, hash); err != nil {
		return ImportResult{}, err
	} else if found {
		if input.OrderID > 0 && order.ID > 0 && order.ID != input.OrderID {
			return ImportResult{}, &UserFacingError{Message: fmt.Sprintf("Этот файл уже связан с закупкой №%d. Откройте её и явно разрешите конфликт перед переносом.", order.ID)}
		}
		return ImportResult{Document: existing, Order: order, Duplicate: true}, nil
	}

	orderID := input.OrderID
	sourceKind := SourceInvoice
	if parsed.ParserKind == "domestic_payment_invoice" {
		sourceKind = SourcePaymentInvoice
	}
	if orderID == 0 {
		err = tx.QueryRow(ctx, `
			INSERT INTO procurement_orders (
				supplier_id, order_number, document_number, document_date,
				source_kind, currency, status, created_by, expected_arrival_date
			) VALUES ($1, $2, $2, $3, $4, $5, 'invoice_received', $6, NULLIF($7,'')::DATE)
			RETURNING id
		`, input.SupplierID, parsed.DocumentNumber, parsed.DocumentDate, sourceKind, parsed.Currency, actor.CustomerID, input.ExpectedArrivalDate).Scan(&orderID)
	} else {
		err = tx.QueryRow(ctx, `
			UPDATE procurement_orders SET
				order_number = CASE WHEN BTRIM(order_number)='' AND BTRIM($3)<>'' THEN $3 ELSE order_number END,
				document_number = $3, document_date = $4, source_kind = $5,
				currency = $6, status = 'invoice_received', updated_at = CURRENT_TIMESTAMP,
				expected_arrival_date = COALESCE(NULLIF($7,'')::DATE, expected_arrival_date)
			WHERE id = $1 AND supplier_id = $2 AND status NOT IN ('received', 'cancelled')
			RETURNING id
		`, orderID, input.SupplierID, parsed.DocumentNumber, parsed.DocumentDate, sourceKind, parsed.Currency, input.ExpectedArrivalDate).Scan(&orderID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportResult{}, ErrNotFound
	}
	if err != nil {
		return ImportResult{}, fmt.Errorf("create or attach procurement order: %w", err)
	}
	if parsed.DocumentNumber != "" {
		var conflictOrderID int64
		err = tx.QueryRow(ctx, `SELECT procurement_order_id FROM procurement_documents
			WHERE supplier_id=$1 AND document_number=$2 AND procurement_order_id<>$3
				AND superseded_at IS NULL AND procurement_order_id IS NOT NULL
			ORDER BY created_at DESC LIMIT 1`, input.SupplierID, parsed.DocumentNumber, orderID).Scan(&conflictOrderID)
		if err == nil {
			return ImportResult{}, &UserFacingError{Message: fmt.Sprintf("Инвойс %s уже связан с закупкой №%d. Откройте её и явно разрешите конфликт перед переносом.", parsed.DocumentNumber, conflictOrderID)}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ImportResult{}, fmt.Errorf("check procurement document conflict: %w", err)
		}
	}
	// An invoice is the composition when there is no pre-existing plan to compare.
	// Keep ordered quantities empty: accepting a document must not invent a plan.
	var hasPlan bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procurement_order_lines
		WHERE procurement_order_id=$1 AND ordered_qty>0 AND reconciliation_status<>'superseded')`, orderID).Scan(&hasPlan); err != nil {
		return ImportResult{}, fmt.Errorf("check procurement plan before invoice: %w", err)
	}
	var receivingStarted bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procurement_order_lines WHERE procurement_order_id=$1 AND receiving_mode<>'catalog' AND reconciliation_status<>'superseded')`, orderID).Scan(&receivingStarted); err != nil {
		return ImportResult{}, err
	}
	if receivingStarted {
		return ImportResult{}, &UserFacingError{Message: "В закупке настроен разбор или передача под заказ. Перед заменой инвойса верните эти строки к обычной приёмке."}
	}
	var previousDocumentID int64
	var revisionNo = 1
	err = tx.QueryRow(ctx, `SELECT id,revision_no+1 FROM procurement_documents
		WHERE procurement_order_id=$1 AND superseded_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 1 FOR UPDATE`, orderID).Scan(&previousDocumentID, &revisionNo)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ImportResult{}, fmt.Errorf("load active procurement document: %w", err)
	}

	arithmeticStatus := "mismatch"
	if parsed.ArithmeticOK {
		arithmeticStatus = "ok"
	}
	key, err := fileassets.Save(ctx, store.fileStorage, fmt.Sprintf("procurement/%d", orderID), input.ContentType, input.Content)
	if err != nil {
		return ImportResult{}, err
	}
	keepFile := false
	defer func() {
		if !keepFile {
			fileassets.Discard(store.fileStorage, key)
		}
	}()
	var document DocumentSummary
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_documents (
			supplier_id, procurement_order_id, file_name, content_type, size_bytes,
			sha256, object_key, parser_kind, parser_version, parse_status,
			arithmetic_status, document_number, document_date, currency,
			line_count, unit_count, product_subtotal, package_total,
			document_total, calculated_total, extracted_text, created_by,
			supersedes_document_id, revision_no
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, 'review', $10, $11, $12,
			$13, $14, $15, $16, $17, $18, $19, $20, $21, NULLIF($22,0), $23
		)
		RETURNING id, supplier_id, procurement_order_id, file_name, parser_kind,
			parse_status, arithmetic_status, document_number, document_date, currency,
			line_count, unit_count, product_subtotal::DOUBLE PRECISION,
			package_total::DOUBLE PRECISION, document_total::DOUBLE PRECISION,
			calculated_total::DOUBLE PRECISION, parse_error, created_at,revision_no,FALSE
	`, input.SupplierID, orderID, input.FileName, input.ContentType, len(input.Content),
		hash, key, parsed.ParserKind, parserVersion, arithmeticStatus,
		parsed.DocumentNumber, parsed.DocumentDate, parsed.Currency, len(parsed.Lines),
		countUnits(parsed.Lines), parsed.ProductSubtotal, parsed.PackageTotal,
		parsed.DocumentTotal, parsed.CalculatedTotal, parsed.ExtractedText, actor.CustomerID,
		previousDocumentID, revisionNo,
	).Scan(
		&document.ID, &document.SupplierID, &document.OrderID, &document.FileName,
		&document.ParserKind, &document.ParseStatus, &document.ArithmeticStatus,
		&document.DocumentNumber, &document.DocumentDate, &document.Currency,
		&document.Lines, &document.Units, &document.ProductSubtotal,
		&document.PackageTotal, &document.DocumentTotal, &document.CalculatedTotal,
		&document.ParseError, &document.CreatedAt, &document.RevisionNo, &document.Superseded,
	)
	if err != nil {
		if uniqueViolation(err) {
			return ImportResult{}, ErrDuplicate
		}
		return ImportResult{}, fmt.Errorf("insert procurement document: %w", err)
	}
	document.SupplierName = supplierName
	if previousDocumentID > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO procurement_invoice_line_history(
			procurement_order_line_id,procurement_document_id,invoice_raw_name,invoice_supplier_article,
			invoiced_qty,unit_price,line_total,reconciliation_status,invoice_excluded,invoice_exclusion_reason,invoice_components)
			SELECT id,procurement_document_id,invoice_raw_name,invoice_supplier_article,invoiced_qty,
				unit_price,line_total,reconciliation_status,invoice_excluded,invoice_exclusion_reason,invoice_components
			FROM procurement_order_lines WHERE procurement_order_id=$1 AND reconciliation_status<>'superseded'`, orderID); err != nil {
			return ImportResult{}, fmt.Errorf("archive procurement invoice lines: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_documents SET superseded_at=CURRENT_TIMESTAMP,updated_at=CURRENT_TIMESTAMP
			WHERE procurement_order_id=$1 AND superseded_at IS NULL AND id<>$2`, orderID, document.ID); err != nil {
			return ImportResult{}, fmt.Errorf("supersede procurement document: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET
			procurement_document_id=NULL,invoiced_qty=NULL,unit_price=NULL,line_total=NULL,invoice_components='[]'::JSONB,dimensions_reviewed=FALSE,
			invoice_raw_name='',invoice_supplier_article='',invoice_excluded=FALSE,
			invoice_exclusion_reason='',invoice_excluded_at=NULL,invoice_excluded_by=NULL,
			comparison_accepted=FALSE,comparison_note='',reconciliation_status='planned',updated_at=CURRENT_TIMESTAMP
			WHERE procurement_order_id=$1 AND ordered_qty>0 AND reconciliation_status<>'superseded'`, orderID); err != nil {
			return ImportResult{}, fmt.Errorf("reset procurement plan comparison: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET reconciliation_status='superseded',updated_at=CURRENT_TIMESTAMP
			WHERE procurement_order_id=$1 AND ordered_qty=0 AND reconciliation_status<>'superseded'`, orderID); err != nil {
			return ImportResult{}, fmt.Errorf("archive added procurement lines: %w", err)
		}
	}

	unmatched := 0
	for _, line := range parsed.Lines {
		aliasID, sabyID, matchStatus, err := upsertAlias(ctx, tx, input.SupplierID, line, parsed.DocumentDate)
		if err != nil {
			return ImportResult{}, err
		}
		if matchStatus != "confirmed" && matchStatus != "ignored" {
			unmatched++
		}
		var reconciledID int64
		var candidateCount int
		if line.SupplierArticle != "" {
			err = tx.QueryRow(ctx, `SELECT COUNT(*)::INTEGER,COALESCE(MIN(id),0) FROM procurement_order_lines
				WHERE procurement_order_id=$1 AND ordered_qty>0 AND procurement_document_id IS NULL
					AND reconciliation_status='planned' AND LOWER(supplier_article)=LOWER($2)
                    AND NOT EXISTS(SELECT 1 FROM procurement_supplier_aliases a WHERE a.id=$3 AND a.match_status='confirmed' AND
                        (a.canonical_variant_id<>procurement_order_lines.canonical_variant_id OR
                        ((a.canonical_variant_id IS NULL OR procurement_order_lines.canonical_variant_id IS NULL)
                         AND a.matched_saby_id IS NOT NULL AND (procurement_order_lines.canonical_variant_id IS NOT NULL OR procurement_order_lines.saby_id IS NOT NULL)
                         AND a.matched_saby_id IS DISTINCT FROM procurement_order_lines.saby_id)))
                    `, orderID, line.SupplierArticle, aliasID).Scan(&candidateCount, &reconciledID)
		} else if matchStatus == "confirmed" {
			err = tx.QueryRow(ctx, `SELECT COUNT(*)::INTEGER,COALESCE(MIN(p.id),0) FROM procurement_order_lines p
                JOIN procurement_supplier_aliases a ON a.id=$2
				WHERE p.procurement_order_id=$1 AND p.ordered_qty>0 AND p.procurement_document_id IS NULL
					AND p.reconciliation_status='planned' AND (p.canonical_variant_id=a.canonical_variant_id OR
                    ((p.canonical_variant_id IS NULL OR a.canonical_variant_id IS NULL) AND p.saby_id=a.matched_saby_id))`, orderID, aliasID).Scan(&candidateCount, &reconciledID)
		}
		if err != nil {
			return ImportResult{}, fmt.Errorf("find procurement plan line: %w", err)
		}
		if candidateCount == 1 {
			var planVariant int64
			var planSaby string
			if err := tx.QueryRow(ctx, `SELECT COALESCE(canonical_variant_id,0),COALESCE(saby_id,'') FROM procurement_order_lines WHERE id=$1 FOR UPDATE`, reconciledID).Scan(&planVariant, &planSaby); err != nil {
				return ImportResult{}, err
			}
			if planVariant > 0 && matchStatus != "confirmed" && matchStatus != "ignored" {
				// An exact plan article identifies this delivery. Only an explicit buyer
				// confirmation may remap the supplier name in other purchases.
				matchStatus, sabyID = "confirmed", planSaby
				unmatched--
			}
			err = tx.QueryRow(ctx, `
				UPDATE procurement_order_lines SET procurement_document_id = $2,
					supplier_alias_id = $3, saby_id=CASE WHEN canonical_variant_id IS NOT NULL THEN saby_id ELSE COALESCE(NULLIF($4,''),saby_id) END,
					invoice_raw_name = $5, invoice_supplier_article = $6,
					canonical_variant_id=COALESCE(canonical_variant_id,(SELECT canonical_variant_id FROM procurement_supplier_aliases WHERE id=$3)),
					invoiced_qty = $7, unit_price = $8, line_total = $9, load_unit = $10,
					match_status = $11, source_page = $12, source_line = $13,
					reconciliation_status=CASE WHEN ordered_qty<>$7 OR expected_unit_price IS NULL OR
						ABS(expected_unit_price-($8::NUMERIC))>.005
						THEN 'changed' ELSE 'matched' END,updated_at = CURRENT_TIMESTAMP
				WHERE id = $14 AND procurement_order_id=$1 RETURNING id
			`, orderID, document.ID, aliasID, sabyID, line.RawName, line.SupplierArticle,
				line.Quantity, line.UnitPrice, line.LineTotal, line.LoadUnit, matchStatus,
				line.SourcePage, line.SourceLine, reconciledID,
			).Scan(&reconciledID)
		}
		if candidateCount != 1 || errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `
				INSERT INTO procurement_order_lines (
					procurement_order_id, procurement_document_id, supplier_alias_id, saby_id,canonical_variant_id,
					raw_name, supplier_article, invoice_raw_name, invoice_supplier_article,
					invoiced_qty, unit_price, line_total,load_unit, match_status, source_page, source_line,
					pot_diameter_cm, height_cm,reconciliation_status
				) VALUES ($1, $2, $3, NULLIF($4, ''),(SELECT canonical_variant_id FROM procurement_supplier_aliases WHERE id=$3), $5, $6, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,CASE WHEN $16 THEN 'added' ELSE 'matched' END)
			`, orderID, document.ID, aliasID, sabyID, line.RawName, line.SupplierArticle,
				line.Quantity, line.UnitPrice, line.LineTotal, line.LoadUnit, matchStatus,
				line.SourcePage, line.SourceLine, line.PotDiameterCM, line.HeightCM, hasPlan || previousDocumentID > 0,
			)
		}
		if err != nil {
			return ImportResult{}, fmt.Errorf("reconcile procurement document line: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET reconciliation_status='missing',updated_at=CURRENT_TIMESTAMP
		WHERE procurement_order_id=$1 AND ordered_qty>0 AND procurement_document_id IS NULL
			AND reconciliation_status='planned'`, orderID); err != nil {
		return ImportResult{}, fmt.Errorf("mark missing procurement plan lines: %w", err)
	}
	if err := reconcileConfirmedInvoiceGroups(ctx, tx, actor.CustomerID, orderID); err != nil {
		return ImportResult{}, err
	}
	// A reconciled invoice sets the current supplier price. Planned prices stay
	// on the order lines. An invoice with broken arithmetic awaits review.
	if parsed.ArithmeticOK {
		if _, err := tx.Exec(ctx, `
		INSERT INTO procurement_product_defaults
			(supplier_id,saby_id,currency,pot_diameter_cm,height_cm,category,supplier_article,unit_price,price_source,updated_by)
		SELECT DISTINCT ON (line.saby_id,COALESCE(line.pot_diameter_cm,-1),COALESCE(line.height_cm,-1))
			$1,line.saby_id,$5,COALESCE(line.pot_diameter_cm,-1),COALESCE(line.height_cm,-1),
			COALESCE(alias.supplier_category,''),COALESCE(NULLIF(line.invoice_supplier_article,''),line.supplier_article,''),
			line.unit_price,'invoice',$3
		FROM procurement_order_lines line
		LEFT JOIN procurement_supplier_aliases alias ON alias.id=line.supplier_alias_id
		WHERE line.procurement_order_id=$2 AND line.procurement_document_id=$4
			AND line.saby_id IS NOT NULL AND line.unit_price IS NOT NULL
			AND line.match_status='confirmed' AND NOT line.invoice_excluded
		ORDER BY line.saby_id,COALESCE(line.pot_diameter_cm,-1),COALESCE(line.height_cm,-1),line.id DESC
		ON CONFLICT (supplier_id,saby_id,pot_diameter_cm,height_cm) DO UPDATE SET
			unit_price=EXCLUDED.unit_price,currency=EXCLUDED.currency,price_source='invoice',
			supplier_article=CASE WHEN EXCLUDED.supplier_article<>'' THEN EXCLUDED.supplier_article ELSE procurement_product_defaults.supplier_article END,
			updated_by=EXCLUDED.updated_by,updated_at=CURRENT_TIMESTAMP
	`, input.SupplierID, orderID, actor.CustomerID, document.ID, parsed.Currency); err != nil {
			return ImportResult{}, fmt.Errorf("save current invoice supplier prices: %w", err)
		}
	}

	parseStatus, orderStatus := "parsed", "invoice_received"
	var comparisonMismatches int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::INTEGER FROM procurement_order_lines
		WHERE procurement_order_id = $1 AND reconciliation_status IN ('changed','missing','added')
			AND NOT invoice_excluded
	`, orderID).Scan(&comparisonMismatches); err != nil {
		return ImportResult{}, fmt.Errorf("compare procurement plan with invoice: %w", err)
	}
	if unmatched > 0 || comparisonMismatches > 0 || !parsed.ArithmeticOK {
		parseStatus, orderStatus = "review", "review"
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_documents SET parse_status = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`, document.ID, parseStatus); err != nil {
		return ImportResult{}, fmt.Errorf("update procurement document status: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_orders SET status = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`, orderID, orderStatus); err != nil {
		return ImportResult{}, fmt.Errorf("update procurement order status: %w", err)
	}
	document.ParseStatus = parseStatus
	if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
		return ImportResult{}, fmt.Errorf("rebalance requests after invoice: %w", err)
	}

	order, err := loadOrderSummary(ctx, tx, orderID)
	if err != nil {
		return ImportResult{}, err
	}
	if err := audit(ctx, tx, actor, "procurement.document.import", "procurement_document", document.ID, document); err != nil {
		return ImportResult{}, err
	}
	// Preserve the object after a COMMIT attempt with an uncertain outcome.
	keepFile = true
	if err := tx.Commit(ctx); err != nil {
		return ImportResult{}, fmt.Errorf("commit procurement document import: %w", err)
	}
	return ImportResult{Document: document, Order: order}, nil
}

func (store *PostgresStore) WithFileStorage(storage fileassets.Storage) *PostgresStore {
	store.fileStorage = storage
	return store
}

func resolveNewlyImportedProcurementVariants(ctx context.Context, tx pgx.Tx, orderID int64) error {
	_, err := tx.Exec(ctx, `
		UPDATE procurement_supplier_aliases alias SET canonical_variant_id=resolved.variant_id,
			updated_at=CURRENT_TIMESTAMP
		FROM (`+uniquePricingSabyVariants+`) resolved
		WHERE alias.match_status='confirmed' AND alias.canonical_variant_id IS NULL
			AND alias.matched_saby_id=resolved.saby_id AND EXISTS (
				SELECT 1 FROM procurement_order_lines line WHERE line.procurement_order_id=$1
				AND line.supplier_alias_id=alias.id AND line.receiving_mode='catalog'
				AND NOT line.invoice_excluded AND line.reconciliation_status<>'superseded')
	`, orderID)
	return err
}
