package procurement

// Справочники, продажи и строки заказа: чтение того, что уже собрано, и
// ручной разбор кодов, которым не нашлось товара.
//
// Вынесено из postgres.go: в одном файле лежало две с половиной тысячи
// строк, и найти в нём нужный запрос было отдельной работой.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (store *PostgresStore) listSuppliers(ctx context.Context) ([]Supplier, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT id, name, kind, country_code, tax_id, kpp, default_currency, active, created_at
		FROM procurement_suppliers
		ORDER BY active DESC, name
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement suppliers: %w", err)
	}
	defer rows.Close()
	items := make([]Supplier, 0)
	for rows.Next() {
		var item Supplier
		if err := rows.Scan(&item.ID, &item.Name, &item.Kind, &item.CountryCode, &item.TaxID, &item.KPP, &item.DefaultCurrency, &item.Active, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan procurement supplier: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) listOrders(ctx context.Context) ([]OrderSummary, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT o.id, o.supplier_id, s.name, o.order_number, o.document_number,
			o.document_date, COALESCE(o.expected_arrival_date::TEXT, ''), o.source_kind, o.currency, o.status,
			COUNT(l.id)::INTEGER,
			COALESCE(SUM(COALESCE(l.invoiced_qty, l.ordered_qty)), 0)::INTEGER,
			COALESCE(SUM(COALESCE(l.line_total, COALESCE(l.invoiced_qty, l.ordered_qty) * COALESCE(l.unit_price, l.expected_unit_price, 0))), 0)::DOUBLE PRECISION,
			COUNT(l.id) FILTER (WHERE l.match_status IN ('unmatched', 'suggested', 'new_product'))::INTEGER,
			o.created_at, o.title,
            (SELECT COUNT(*)::INTEGER FROM procurement_order_lines p WHERE p.procurement_order_id=o.id AND NOT p.invoice_excluded AND p.reconciliation_status<>'superseded' AND ((p.reconciliation_status='added' AND NOT p.comparison_accepted) OR (p.reconciliation_status IN ('changed','missing') AND NOT p.comparison_accepted))),
            (SELECT COUNT(*)::INTEGER FROM procurement_action_items ai JOIN procurement_action_batches ab ON ab.id=ai.batch_id WHERE ab.procurement_order_id=o.id AND ai.status='failed')
		FROM procurement_orders o
		JOIN procurement_suppliers s ON s.id = o.supplier_id
		LEFT JOIN procurement_order_lines l ON l.procurement_order_id = o.id
			AND l.receiving_parent_line_id IS NULL AND l.reconciliation_status <> 'superseded' AND NOT l.invoice_excluded
			AND (l.reconciliation_status <> 'added' OR l.comparison_accepted)
		GROUP BY o.id, s.name
		ORDER BY o.created_at DESC
		LIMIT 100
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement orders: %w", err)
	}
	defer rows.Close()
	items := make([]OrderSummary, 0)
	for rows.Next() {
		var item OrderSummary
		if err := rows.Scan(
			&item.ID, &item.SupplierID, &item.SupplierName, &item.OrderNumber,
			&item.DocumentNumber, &item.DocumentDate, &item.ExpectedArrivalDate, &item.SourceKind, &item.Currency,
			&item.Status, &item.Lines, &item.Units, &item.Total, &item.Unmatched, &item.CreatedAt, &item.Title, &item.PendingReview, &item.FailedActions,
		); err != nil {
			return nil, fmt.Errorf("scan procurement order: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) listDocuments(ctx context.Context) ([]DocumentSummary, error) {
	rows, err := store.pool.Query(ctx, `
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
		ORDER BY d.created_at DESC
		LIMIT 50
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement documents: %w", err)
	}
	defer rows.Close()
	items := make([]DocumentSummary, 0)
	for rows.Next() {
		var item DocumentSummary
		if err := scanDocument(rows, &item); err != nil {
			return nil, fmt.Errorf("scan procurement document: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Historical plan names and superseded invoice rows are retained for audit,
// but only aliases still needed by an unfinished purchase belong in the queue.
const activeAliasReviewPredicate = `a.match_status IN ('unmatched', 'suggested', 'new_product')
 AND EXISTS (
  SELECT 1 FROM procurement_order_lines line
  JOIN procurement_orders purchase ON purchase.id=line.procurement_order_id
  WHERE line.supplier_alias_id=a.id AND purchase.status NOT IN ('received','cancelled')
   AND (line.match_status IN ('unmatched','suggested','new_product') OR line.receiving_mode='awaiting_catalog')
   AND NOT line.invoice_excluded AND line.reconciliation_status<>'superseded'
 )`

func (store *PostgresStore) listReview(ctx context.Context) ([]AliasReview, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT a.id, a.supplier_id, s.name, a.raw_name, a.supplier_article,
			a.pot_diameter_cm::DOUBLE PRECISION, a.height_cm::DOUBLE PRECISION,
			COALESCE(a.matched_saby_id, ''), COALESCE(n.name, ''),
			a.match_status, a.confidence::DOUBLE PRECISION, a.availability_status,
			a.last_seen_at
		FROM procurement_supplier_aliases a
		JOIN procurement_suppliers s ON s.id = a.supplier_id
		LEFT JOIN saby_nomenclature n ON n.saby_id = a.matched_saby_id
		WHERE `+activeAliasReviewPredicate+`
		ORDER BY a.occurrences DESC, a.last_seen_at DESC NULLS LAST, a.id
		LIMIT 100
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement alias review: %w", err)
	}
	defer rows.Close()
	items := make([]AliasReview, 0)
	for rows.Next() {
		var item AliasReview
		if err := rows.Scan(
			&item.ID, &item.SupplierID, &item.SupplierName, &item.RawName,
			&item.SupplierArticle, &item.PotDiameterCM, &item.HeightCM,
			&item.SuggestedSabyID, &item.SuggestedSabyName, &item.MatchStatus,
			&item.Confidence, &item.AvailabilityStatus, &item.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan procurement alias review: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) listAvailability(ctx context.Context) ([]AvailabilityItem, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT sp.supplier_id, s.name, sp.saby_id, COALESCE(n.name, ''),
			COALESCE(NULLIF(sp.supplier_article, ''), NULLIF(pc.holland_article, ''), ''),
			sp.availability_status, COALESCE(sp.check_after::TEXT, ''),
			COALESCE(sp.unavailable_since::TEXT, ''), COALESCE(n.balance, 0), a.last_seen_at,
			sp.availability_reason,sp.availability_comment,sp.availability_last_action,
			sp.availability_last_action_at,
			(sp.availability_status IN('check','temporarily_unavailable') AND (sp.check_after IS NULL OR sp.check_after<=CURRENT_DATE)) AS due
		FROM procurement_supplier_products sp
		JOIN procurement_suppliers s ON s.id = sp.supplier_id
		LEFT JOIN saby_nomenclature n ON n.saby_id = sp.saby_id
		LEFT JOIN procurement_product_channels pc ON pc.saby_id = sp.saby_id
		LEFT JOIN LATERAL (
			SELECT last_seen_at FROM procurement_supplier_aliases
			WHERE supplier_id = sp.supplier_id AND matched_saby_id = sp.saby_id
			ORDER BY last_seen_at DESC NULLS LAST, id DESC LIMIT 1
		) a ON TRUE
		WHERE sp.availability_status IN ('check', 'temporarily_unavailable', 'discontinued')
			OR (sp.check_after IS NOT NULL AND sp.check_after <= CURRENT_DATE)
		ORDER BY CASE sp.availability_status WHEN 'check' THEN 0
				WHEN 'temporarily_unavailable' THEN 1 ELSE 2 END,
			sp.check_after NULLS FIRST, a.last_seen_at DESC NULLS LAST, sp.saby_id
		LIMIT 300
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement availability: %w", err)
	}
	defer rows.Close()
	items := make([]AvailabilityItem, 0)
	for rows.Next() {
		var item AvailabilityItem
		if err := rows.Scan(&item.SupplierID, &item.SupplierName, &item.SabyID, &item.Name,
			&item.SupplierArticle, &item.Status, &item.CheckAfter, &item.UnavailableSince,
			&item.Balance, &item.LastSeenAt, &item.Reason, &item.Comment, &item.LastAction,
			&item.LastActionAt, &item.Due); err != nil {
			return nil, fmt.Errorf("scan procurement availability: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) listRequests(ctx context.Context) ([]Request, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT r.id,r.kind,COALESCE(r.saby_id,''),r.requested_name,r.quantity,r.status,r.notes,r.created_at,
			r.customer_order_id,COALESCE(o.customer_name,''),r.source,COALESCE(r.due_date::TEXT,''),r.assignee,
			COALESCE(SUM(a.active_quantity) FILTER(WHERE a.status='active'),0)::INTEGER
		FROM procurement_requests r
		LEFT JOIN orders o ON o.id=r.customer_order_id
		LEFT JOIN procurement_request_allocations a ON a.request_id=r.id
		GROUP BY r.id,o.customer_name
		ORDER BY CASE WHEN r.status IN ('open','included') THEN 0 ELSE 1 END, CASE kind WHEN 'customer_order' THEN 0 ELSE 1 END, created_at DESC
		LIMIT 100
	`)
	if err != nil {
		return nil, fmt.Errorf("query procurement requests: %w", err)
	}
	defer rows.Close()
	items := make([]Request, 0)
	for rows.Next() {
		var item Request
		if err := rows.Scan(&item.ID, &item.Kind, &item.SabyID, &item.RequestedName,
			&item.Quantity, &item.Status, &item.Notes, &item.CreatedAt, &item.CustomerOrderID,
			&item.CustomerName, &item.Source, &item.DueDate, &item.Assignee, &item.AllocatedQuantity); err != nil {
			return nil, fmt.Errorf("scan procurement request: %w", err)
		}
		item.RemainingQuantity = max(0, item.Quantity-item.AllocatedQuantity)
		item.Allocations = []RequestAllocation{}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for index := range items {
		allocationRows, err := store.pool.Query(ctx, `
		SELECT l.procurement_order_id,COALESCE(o.order_number,''),a.active_quantity,a.status
		FROM procurement_request_allocations a JOIN procurement_order_lines l ON l.id=a.procurement_order_line_id
		JOIN procurement_orders o ON o.id=l.procurement_order_id WHERE a.request_id=$1 AND a.active_quantity>0 ORDER BY a.created_at`, items[index].ID)
		if err != nil {
			return nil, fmt.Errorf("query request allocations: %w", err)
		}
		for allocationRows.Next() {
			var a RequestAllocation
			if err := allocationRows.Scan(&a.ProcurementOrderID, &a.OrderNumber, &a.Quantity, &a.Status); err != nil {
				allocationRows.Close()
				return nil, err
			}
			items[index].Allocations = append(items[index].Allocations, a)
		}
		if err := allocationRows.Err(); err != nil {
			allocationRows.Close()
			return nil, err
		}
		allocationRows.Close()
	}
	historyRows, err := store.pool.Query(ctx, "SELECT entity_id,created_at,COALESCE(after_data->>'status','open'),COALESCE((after_data->>'quantity')::INTEGER,0),COALESCE(after_data->>'requestedName',''),COALESCE(after_data->>'notes',''),COALESCE(after_data->>'dueDate',''),COALESCE(after_data->>'assignee','') FROM admin_audit_log WHERE entity_type='procurement_request' ORDER BY created_at DESC LIMIT 1000")
	if err != nil {
		return nil, err
	}
	defer historyRows.Close()
	for historyRows.Next() {
		var id string
		var event RequestEvent
		if err := historyRows.Scan(&id, &event.At, &event.Status, &event.Quantity, &event.Name, &event.Notes, &event.DueDate, &event.Assignee); err != nil {
			return nil, err
		}
		for i := range items {
			if fmt.Sprint(items[i].ID) == id && len(items[i].History) < 20 {
				items[i].History = append(items[i].History, event)
			}
		}
	}
	return items, historyRows.Err()
}

func (store *PostgresStore) listRecommendations(ctx context.Context, settings PricingSettings) ([]Recommendation, error) {
	rows, err := store.pool.Query(ctx, `
		WITH catalog_stock AS MATERIALIZED (
			SELECT * FROM procurement_plant_catalog_stock
		), request_remaining AS (
			SELECT r.id,r.kind,r.saby_id,r.due_date,GREATEST(0,r.quantity-COALESCE(SUM(a.active_quantity) FILTER(WHERE a.status='active'),0))::INTEGER quantity,
				COALESCE(SUM(a.active_quantity) FILTER(WHERE a.status='active'),0)::INTEGER allocated_quantity
			FROM procurement_requests r LEFT JOIN procurement_request_allocations a ON a.request_id=r.id
			WHERE r.status IN('open','included') AND r.saby_id IS NOT NULL GROUP BY r.id
		), sales AS (
			SELECT event.saby_id,
				COALESCE(SUM(event.units*event.effect) FILTER (WHERE channel='site'),0)::INTEGER site_units,
				COALESCE(SUM(event.units*event.effect) FILTER (WHERE channel='saby'),0)::INTEGER saby_units,
				COALESCE(SUM(event.units*event.effect) FILTER (WHERE channel='wb'),0)::INTEGER wb_units,
				COALESCE(SUM(event.units*event.effect) FILTER (WHERE channel='ozon'),0)::INTEGER ozon_units,
				COALESCE(SUM(event.units*event.effect),0)::INTEGER units,
				COALESCE(SUM(event.units) FILTER(WHERE event.effect=1),0)::INTEGER gross_units,
				COALESCE(SUM(event.units) FILTER(WHERE event.effect=-1),0)::INTEGER return_units,
				MAX(event.event_at) FILTER (WHERE event.effect=1) AS last_sale_at
			FROM sales_events event
			WHERE event.event_at >= (((CURRENT_TIMESTAMP AT TIME ZONE 'Europe/Moscow')::DATE-($1-1))::TIMESTAMP AT TIME ZONE 'Europe/Moscow')
				AND event.saby_id IS NOT NULL AND event.event_status='confirmed' AND event.reconciliation_status='counted'
				AND NOT (event.channel='site' AND EXISTS(SELECT 1 FROM procurement_requests r JOIN orders o ON o.id=r.customer_order_id
					WHERE r.saby_id=event.saby_id AND o.order_number=event.source_document_id AND r.status IN('open','included')))
			GROUP BY event.saby_id
		), last_sales AS (
			SELECT saby_id, MAX(event_at) AS last_sale_at
			FROM sales_events
			WHERE event_at>=CURRENT_TIMESTAMP-INTERVAL '365 days' AND effect=1
				AND event_status='confirmed' AND reconciliation_status='counted'
			GROUP BY saby_id
		), stock_history AS (
			SELECT variant_id,COUNT(*)::INTEGER AS observed_days,
				COUNT(*) FILTER(WHERE in_stock)::INTEGER AS in_stock_days
			FROM procurement_plant_stock_days
			WHERE observed_date >= (CURRENT_TIMESTAMP AT TIME ZONE 'Europe/Moscow')::DATE-($1-1)
			GROUP BY variant_id
		), requests AS (
			SELECT saby_id,
				COALESCE(SUM(quantity) FILTER (WHERE kind = 'customer_order'), 0)::INTEGER AS customer_units,
				COALESCE(SUM(quantity) FILTER (WHERE kind = 'staff_recommendation'), 0)::INTEGER AS staff_units,
				COALESCE(SUM(quantity+allocated_quantity) FILTER (WHERE kind='customer_order'),0)::INTEGER AS customer_waiting,
				COALESCE((MIN(due_date) FILTER (WHERE kind='customer_order'))::TEXT,'') AS customer_due_date,
				COALESCE(SUM(allocated_quantity),0)::INTEGER AS allocated_units
			FROM request_remaining GROUP BY saby_id
		), incoming AS (
				SELECT l.saby_id, COALESCE(SUM(COALESCE(l.invoiced_qty, l.ordered_qty)), 0)::INTEGER AS units
				FROM procurement_order_lines l
				JOIN procurement_orders o ON o.id = l.procurement_order_id
				WHERE l.saby_id IS NOT NULL AND l.match_status = 'confirmed'
					AND NOT l.invoice_excluded AND l.reconciliation_status NOT IN ('missing','superseded')
					AND (l.reconciliation_status <> 'added' OR l.comparison_accepted)
					AND o.status IN ('ordered', 'invoice_received', 'review', 'ready_to_receive')
				GROUP BY l.saby_id
		), last_orders AS (
			SELECT l.saby_id, MAX(o.created_at) AS last_ordered_at
			FROM procurement_order_lines l JOIN procurement_orders o ON o.id = l.procurement_order_id
			WHERE l.saby_id IS NOT NULL AND o.status <> 'cancelled' GROUP BY l.saby_id
		), products AS (
			-- Товар может быть заведён у нескольких поставщиков. Берём того,
			-- назначенного вручную, иначе поставщика с лучшим статусом наличия.
			SELECT sp.supplier_id, sp.saby_id, sp.availability_status, sp.minimum_order_qty, sp.order_multiple,
				COALESCE(a.id, 0) AS alias_id,
				COALESCE(NULLIF(sp.supplier_article, ''), NULLIF(pc.holland_article, ''), '') AS article,
				COALESCE(NULLIF(defaults.category, ''), NULLIF(last_line.supplier_category, ''), '') AS dutch_name,
				COALESCE(last_line.pot_diameter_cm, a.pot_diameter_cm) AS pot_diameter_cm,
				COALESCE(last_line.height_cm, a.height_cm) AS height_cm,
				COALESCE(defaults.unit_price, last_line.expected_unit_price) AS expected_unit_price,
				ROW_NUMBER() OVER (PARTITION BY sp.saby_id ORDER BY
					CASE WHEN pc.preferred_supplier_id = sp.supplier_id THEN 0 ELSE 1 END,
					CASE sp.availability_status WHEN 'available' THEN 0 WHEN 'unknown' THEN 1 WHEN 'check' THEN 2 ELSE 3 END,
					a.last_seen_at DESC NULLS LAST, sp.updated_at DESC, sp.supplier_id) AS preference
			FROM procurement_supplier_products sp
			JOIN procurement_suppliers supplier ON supplier.id=sp.supplier_id AND supplier.active
			LEFT JOIN procurement_product_channels pc ON pc.saby_id = sp.saby_id
			LEFT JOIN LATERAL (SELECT id, last_seen_at, raw_name, pot_diameter_cm, height_cm FROM procurement_supplier_aliases
				WHERE supplier_id = sp.supplier_id AND matched_saby_id = sp.saby_id AND match_status = 'confirmed'
				ORDER BY last_seen_at DESC NULLS LAST, id DESC LIMIT 1) a ON TRUE
			LEFT JOIN LATERAL (SELECT l.id, l.supplier_category, l.pot_diameter_cm, l.height_cm,
				COALESCE(l.unit_price, l.expected_unit_price) AS expected_unit_price FROM procurement_order_lines l
				JOIN procurement_orders o ON o.id = l.procurement_order_id
				WHERE l.saby_id = sp.saby_id AND o.supplier_id = sp.supplier_id AND o.status <> 'cancelled'
					AND l.match_status = 'confirmed' AND COALESCE(l.unit_price, l.expected_unit_price) IS NOT NULL
				ORDER BY o.created_at DESC, l.id DESC LIMIT 1) last_line ON TRUE
			LEFT JOIN procurement_product_defaults defaults ON defaults.supplier_id=sp.supplier_id
				AND defaults.saby_id=sp.saby_id
				AND defaults.currency=supplier.default_currency
				AND defaults.pot_diameter_cm=COALESCE(last_line.pot_diameter_cm,a.pot_diameter_cm,-1)
				AND defaults.height_cm=COALESCE(last_line.height_cm,a.height_cm,-1)
			UNION ALL
			-- Keep catalogue items, requests and exclusions visible without a supplier.
			SELECT 0::BIGINT, n.saby_id, 'unknown'::TEXT, 1, 1,
				0::BIGINT, COALESCE(NULLIF(pc.holland_article,''),''), ''::TEXT,
				NULL::NUMERIC, NULL::NUMERIC, NULL::NUMERIC, 1::BIGINT
			FROM saby_nomenclature n
			LEFT JOIN procurement_product_channels pc ON pc.saby_id=n.saby_id
			WHERE NOT EXISTS (
				SELECT 1 FROM procurement_supplier_products existing
				JOIN procurement_suppliers supplier ON supplier.id=existing.supplier_id AND supplier.active
				WHERE existing.saby_id=n.saby_id
			)
				AND (EXISTS (SELECT 1 FROM catalog_stock WHERE saby_id=n.saby_id)
					OR EXISTS (SELECT 1 FROM requests WHERE saby_id=n.saby_id)
					OR EXISTS (SELECT 1 FROM procurement_excluded_products WHERE saby_id=n.saby_id))
		)
			SELECT sp.alias_id, sp.supplier_id, n.saby_id, COALESCE(stock.display_name,n.name), sp.article,
				sp.dutch_name, sp.pot_diameter_cm::DOUBLE PRECISION, sp.height_cm::DOUBLE PRECISION,
				sp.expected_unit_price::DOUBLE PRECISION, sp.availability_status,
				CASE WHEN stock.variant_id IS NULL THEN n.balance ELSE COALESCE(stock.balance,0) END,
				CASE WHEN stock.variant_id IS NULL THEN n.missing_since IS NULL ELSE stock.balance IS NOT NULL END,
				CASE WHEN stock.variant_id IS NULL THEN n.seen_at ELSE stock.synced_at END, COALESCE(i.units, 0),
				COALESCE(s.site_units, 0), COALESCE(s.saby_units, 0), COALESCE(s.wb_units, 0),
				COALESCE(s.ozon_units, 0),COALESCE(s.gross_units,0),COALESCE(s.return_units,0), COALESCE(r.customer_units, 0), COALESCE(r.staff_units, 0),COALESCE(r.allocated_units,0),
				sp.minimum_order_qty, sp.order_multiple, COALESCE(s.last_sale_at, last_sale.last_sale_at), lo.last_ordered_at,
				e.saby_id IS NOT NULL, COALESCE(e.reason, ''),
				COALESCE(r.customer_waiting,0), COALESCE(r.customer_due_date,''),
				COALESCE(history.observed_days,0), COALESCE(history.in_stock_days,0)
			FROM products sp
			JOIN saby_nomenclature n ON n.saby_id = sp.saby_id
			LEFT JOIN sales s ON s.saby_id = n.saby_id
			LEFT JOIN requests r ON r.saby_id = n.saby_id
			LEFT JOIN incoming i ON i.saby_id = n.saby_id
			LEFT JOIN last_orders lo ON lo.saby_id = n.saby_id
			LEFT JOIN procurement_excluded_products e ON e.saby_id = n.saby_id
			LEFT JOIN catalog_stock stock ON stock.saby_id=n.saby_id
			LEFT JOIN stock_history history ON history.variant_id=stock.variant_id
			LEFT JOIN last_sales last_sale ON last_sale.saby_id=n.saby_id
			WHERE sp.preference = 1 AND (e.saby_id IS NOT NULL OR COALESCE(r.customer_waiting,0)>0 OR COALESCE(r.staff_units,0)>0
				OR (stock.variant_id IS NOT NULL AND stock.balance IS NOT NULL))
	`, settings.RecommendationDays)
	if err != nil {
		return nil, fmt.Errorf("query procurement recommendations: %w", err)
	}
	defer rows.Close()
	items := make([]Recommendation, 0, 200)
	for rows.Next() {
		var input recommendationInput
		if err := rows.Scan(&input.AliasID, &input.SupplierID, &input.SabyID, &input.Name, &input.SupplierArticle,
			&input.DutchName, &input.PotDiameterCM, &input.HeightCM, &input.LastUnitPrice,
			&input.AvailabilityStatus, &input.Balance, &input.BalanceKnown, &input.BalanceAsOf, &input.Incoming, &input.SiteSales, &input.SabySales,
			&input.WBSales, &input.OzonSales, &input.GrossSales, &input.Returns, &input.CustomerRequests, &input.StaffRequests, &input.AllocatedRequests,
			&input.MinimumOrderQty, &input.OrderMultiple, &input.LastSaleAt, &input.LastOrderedAt,
			&input.Excluded, &input.ExclusionReason, &input.CustomerWaiting, &input.CustomerDueDate,
			&input.ObservedStockDays, &input.InStockDays); err != nil {
			return nil, fmt.Errorf("scan procurement recommendation: %w", err)
		}
		input.BalanceStateProvided = true
		item, include := calculateRecommendation(input, settings.RecommendationDays, settings.TargetCoverDays)
		if include {
			items = append(items, item)
		}
	}
	if rows.Err() != nil {
		return nil, fmt.Errorf("read procurement recommendations: %w", rows.Err())
	}
	sort.SliceStable(items, func(left, right int) bool {
		if recommendationPriority(items[left]) != recommendationPriority(items[right]) {
			return recommendationPriority(items[left]) < recommendationPriority(items[right])
		}
		if items[left].SuggestedQty != items[right].SuggestedQty {
			return items[left].SuggestedQty > items[right].SuggestedQty
		}
		return items[left].Name < items[right].Name
	})

	return items, rows.Err()
}

func (store *PostgresStore) listSalesSync(ctx context.Context) ([]SalesSyncStatus, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT state.channel, COALESCE(sync.status,state.status),
			COALESCE(sync.last_attempt_at,state.last_attempt_at), COALESCE(sync.last_success_at,state.last_success_at),
			state.last_error, state.rows_synced, COALESCE(state.period_from::TEXT, ''),
			COALESCE(state.period_to::TEXT, ''), COALESCE(MAX(sale.sale_date)::TEXT, ''),
			COUNT(*) FILTER (WHERE sale.saby_id IS NOT NULL)::INTEGER,
			(SELECT COUNT(DISTINCT unresolved.external_product_id)::INTEGER
			 FROM sales_events unresolved
			 LEFT JOIN procurement_ignored_sales_products ignored
			   ON ignored.channel=unresolved.channel AND ignored.external_product_id=unresolved.external_product_id
			 WHERE unresolved.channel=state.channel
			   AND unresolved.channel IN ('saby','wb','ozon')
			   AND unresolved.canonical_variant_id IS NULL
			   AND unresolved.event_status='confirmed'
			   AND unresolved.reconciliation_status='unmatched'
			   AND ignored.external_product_id IS NULL
			   AND (unresolved.channel<>'saby' OR EXISTS (
			     SELECT 1 FROM LATERAL (
			       SELECT nomenclature.section_path
			       FROM saby_nomenclature nomenclature
			       WHERE nomenclature.saby_id=unresolved.external_product_id
			         OR nomenclature.code=unresolved.external_product_id
			         OR unresolved.external_product_id=ANY(nomenclature.external_ids)
			       ORDER BY (nomenclature.missing_since IS NULL) DESC,nomenclature.seen_at DESC
			       LIMIT 1
			     ) saby_card
			     WHERE EXISTS (SELECT 1 FROM UNNEST(saby_card.section_path) section_name
			       WHERE LOWER(BTRIM(section_name)) IN (LOWER('Цветы'), LOWER('Цветы маркетплейс'), LOWER('Комнатные растения')))
			   ))) AS rows_unlinked,
			sync.next_attempt_at,sync.next_deep_at,
			CASE WHEN sync.next_deep_at<=CURRENT_TIMESTAMP THEN 'deep' ELSE 'current' END,
			CASE WHEN COALESCE(sync.last_success_at,state.last_success_at) IS NULL OR MAX(sale.sale_date) IS NULL THEN 'unknown'
				WHEN MAX(sale.sale_date)<CURRENT_DATE-INTERVAL '30 days' THEN 'stale' ELSE 'fresh' END
		FROM procurement_sales_sync_state state
		LEFT JOIN procurement_sales_daily sale ON sale.channel = state.channel
		LEFT JOIN procurement_integration_sync_state sync ON sync.channel=state.channel AND sync.resource='sales'
		GROUP BY state.channel, state.status, state.last_attempt_at, state.last_success_at,
			state.last_error, state.rows_synced, state.period_from, state.period_to,
			sync.status,sync.last_attempt_at,sync.last_success_at,sync.next_attempt_at,sync.next_deep_at
		ORDER BY CASE state.channel WHEN 'saby' THEN 0 WHEN 'site' THEN 1 WHEN 'wb' THEN 2 ELSE 3 END
	`)
	if err != nil {
		return nil, fmt.Errorf("query sales synchronization state: %w", err)
	}
	defer rows.Close()
	items := make([]SalesSyncStatus, 0, 4)
	for rows.Next() {
		var item SalesSyncStatus
		if err := rows.Scan(&item.Channel, &item.Status, &item.LastAttemptAt, &item.LastSuccessAt,
			&item.LastError, &item.RowsSynced, &item.PeriodFrom, &item.PeriodTo, &item.LatestSale,
			&item.RowsLinked, &item.RowsUnlinked, &item.NextAttemptAt, &item.NextDeepAt, &item.Mode, &item.Freshness); err != nil {
			return nil, fmt.Errorf("scan sales synchronization state: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) MarkSalesSync(ctx context.Context, channel, status string, syncErr error) error {
	if !validSalesChannel(channel) || !oneOf(status, "pending", "running", "ok", "error", "disabled") {
		return ErrInvalidInput
	}
	errorMessage := ""
	if syncErr != nil {
		errorMessage = syncErr.Error()
		if len(errorMessage) > 500 {
			errorMessage = errorMessage[:500]
		}
	}
	_, err := store.pool.Exec(ctx, `
		INSERT INTO procurement_sales_sync_state (channel, status, last_attempt_at, last_error)
		VALUES ($1, $2, CASE WHEN $2 IN ('running', 'error') THEN CURRENT_TIMESTAMP ELSE NULL END, $3)
		ON CONFLICT (channel) DO UPDATE SET status = EXCLUDED.status,
			last_attempt_at = CASE WHEN EXCLUDED.status IN ('running', 'error')
				THEN CURRENT_TIMESTAMP ELSE procurement_sales_sync_state.last_attempt_at END,
			last_error = CASE WHEN EXCLUDED.status IN ('error', 'disabled') THEN EXCLUDED.last_error ELSE '' END,
			updated_at = CURRENT_TIMESTAMP
	`, channel, status, errorMessage)
	if err != nil {
		return fmt.Errorf("mark sales synchronization: %w", err)
	}
	return nil
}

func (store *PostgresStore) RefreshSiteSales(ctx context.Context, from, to time.Time) (int, error) {
	rows, err := store.pool.Query(ctx, `SELECT o.created_at,pv.saby_id,pv.saby_id,
		oi.quantity,(oi.quantity*oi.unit_price)::DOUBLE PRECISION,o.order_number,oi.id::TEXT,
		CASE WHEN o.status='cancelled' THEN 'cancellation' ELSE 'sale' END,
		CASE WHEN o.status='cancelled' THEN 'cancelled'
			WHEN o.payment_status='paid' OR o.status='completed' THEN 'confirmed' ELSE 'pending' END
		FROM orders o JOIN order_items oi ON oi.order_id=o.id
		JOIN product_variants pv ON pv.id=oi.variant_id
		WHERE (o.created_at AT TIME ZONE 'Europe/Moscow')::DATE BETWEEN $1::DATE AND $2::DATE
			AND pv.saby_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM shipment_offers so WHERE so.order_id=o.id)
		UNION ALL
		SELECT o.created_at,'__delivery__','','0',o.delivery_fee::DOUBLE PRECISION,o.order_number,'delivery',
			CASE WHEN o.status='cancelled' THEN 'cancellation' ELSE 'sale' END,
			CASE WHEN o.status='cancelled' THEN 'cancelled'
				WHEN o.payment_status='paid' OR o.status='completed' THEN 'confirmed' ELSE 'pending' END
		FROM orders o WHERE o.delivery_fee<>0 AND NOT EXISTS (SELECT 1 FROM shipment_offers so WHERE so.order_id=o.id)
			AND (o.created_at AT TIME ZONE 'Europe/Moscow')::DATE BETWEEN $1::DATE AND $2::DATE
		UNION ALL
		SELECT payment.paid_at,pv.saby_id,pv.saby_id,SUM(soi.quantity)::INTEGER,
			SUM(soi.quantity*soi.unit_price)::DOUBLE PRECISION,o.order_number,
			'offer:'||so.id::TEXT||':'||pv.saby_id,'sale','confirmed'
		FROM shipment_offers so JOIN orders o ON o.id=so.order_id
		JOIN shipment_offer_items soi ON soi.shipment_offer_id=so.id
		JOIN product_variants pv ON pv.id=soi.variant_id
		JOIN LATERAL (SELECT MIN(p.paid_at) paid_at FROM payments p WHERE p.shipment_offer_id=so.id AND p.status='paid') payment ON payment.paid_at IS NOT NULL
		WHERE (payment.paid_at AT TIME ZONE 'Europe/Moscow')::DATE BETWEEN $1::DATE AND $2::DATE
			AND pv.saby_id IS NOT NULL
		GROUP BY so.id,o.order_number,pv.saby_id,payment.paid_at
		UNION ALL
		SELECT payment.paid_at,'__delivery__','','0',so.delivery_fee::DOUBLE PRECISION,
			o.order_number,'offer:'||so.id::TEXT||':delivery','sale','confirmed'
		FROM shipment_offers so JOIN orders o ON o.id=so.order_id
		JOIN LATERAL (SELECT MIN(p.paid_at) paid_at FROM payments p WHERE p.shipment_offer_id=so.id AND p.status='paid') payment ON payment.paid_at IS NOT NULL
		WHERE so.delivery_fee<>0 AND (payment.paid_at AT TIME ZONE 'Europe/Moscow')::DATE BETWEEN $1::DATE AND $2::DATE
		UNION ALL
		SELECT refund.created_at,'__adjustment__','','0',refund.amount::DOUBLE PRECISION,
			refund.idempotence_key,'refund:'||refund.id::TEXT,'return',
			CASE WHEN refund.status='succeeded' THEN 'confirmed' ELSE 'pending' END
		FROM payment_refunds refund
		WHERE (refund.created_at AT TIME ZONE 'Europe/Moscow')::DATE BETWEEN $1::DATE AND $2::DATE`, from, to)
	if err != nil {
		return 0, fmt.Errorf("query site sales events: %w", err)
	}
	defer rows.Close()
	records := make([]SalesRecord, 0)
	for rows.Next() {
		var record SalesRecord
		if err := rows.Scan(&record.Date, &record.ExternalID, &record.SabyID, &record.Units,
			&record.GrossRUB, &record.SourceEventID, &record.SourceLineID,
			&record.EventType, &record.EventStatus); err != nil {
			return 0, err
		}
		record.SourceDocumentID = record.SourceEventID
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return store.ReplaceSales(ctx, "site", from, to, records)
}

func (store *PostgresStore) ReplaceSales(
	ctx context.Context,
	channel string,
	from, to time.Time,
	records []SalesRecord,
) (int, error) {
	if !validSalesChannel(channel) || from.After(to) {
		return 0, ErrInvalidInput
	}
	return retrySalesTransaction(ctx, func() (int, error) {
		return store.replaceSalesOnce(ctx, channel, from, to, records)
	})
}

func (store *PostgresStore) replaceSalesOnce(
	ctx context.Context, channel string, from, to time.Time, records []SalesRecord,
) (int, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin replace sales: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// Reconciliation touches every channel, so imports from different workers
	// must not acquire sales_events row locks in competing orders.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(20261010, 1)`); err != nil {
		return 0, fmt.Errorf("lock sales import: %w", err)
	}
	inserted, err := replaceSalesEvents(ctx, tx, channel, from, to, records)
	if err != nil {
		return 0, err
	}
	if err := finishSalesSync(ctx, tx, channel, from, to, inserted); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit replace sales: %w", err)
	}
	return inserted, nil
}

// PostgreSQL rolls back the whole transaction on a deadlock. Replaying this
// snapshot is safe: each event has a stable source key and the batch commits
// atomically. Retry only transaction conflicts, with a small bounded delay.
func retrySalesTransaction(ctx context.Context, run func() (int, error)) (int, error) {
	for attempt := 0; attempt < 3; attempt++ {
		count, err := run()
		if err == nil || attempt == 2 {
			return count, err
		}
		var postgresError *pgconn.PgError
		if !errors.As(err, &postgresError) ||
			(postgresError.Code != "40P01" && postgresError.Code != "40001") {
			return count, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
	panic("unreachable sales retry")
}

func finishSalesSync(ctx context.Context, tx pgx.Tx, channel string, from, to time.Time, count int) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO procurement_sales_sync_state (
			channel, status, last_attempt_at, last_success_at, last_error,
			rows_synced, period_from, period_to
		) VALUES ($1, 'ok', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, '', $2, $3, $4)
		ON CONFLICT (channel) DO UPDATE SET status = 'ok',
			last_attempt_at = CURRENT_TIMESTAMP, last_success_at = CURRENT_TIMESTAMP,
			last_error = '', rows_synced = EXCLUDED.rows_synced,
			period_from = EXCLUDED.period_from, period_to = EXCLUDED.period_to,
			updated_at = CURRENT_TIMESTAMP
	`, channel, count, from, to)
	if err != nil {
		return fmt.Errorf("finish sales synchronization: %w", err)
	}
	return nil
}

func (store *PostgresStore) SearchNomenclature(ctx context.Context, query string) ([]NomenclatureCandidate, error) {
	rows, err := store.pool.Query(ctx, `
		WITH candidates AS (
			SELECT nomenclature.saby_id,nomenclature.code,
				COALESCE(nomenclature.article,'') AS article,
				nomenclature.name,nomenclature.balance,nomenclature.price_minor
			FROM saby_nomenclature nomenclature
			WHERE nomenclature.missing_since IS NULL
				AND EXISTS (
					SELECT 1 FROM UNNEST(nomenclature.section_path) part
					WHERE LOWER(BTRIM(part)) IN (LOWER('Цветы'), LOWER('Цветы маркетплейс'))
				)
				AND (nomenclature.name ILIKE '%' || $1 || '%'
				OR nomenclature.code ILIKE '%' || $1 || '%'
				OR nomenclature.article ILIKE '%' || $1 || '%'
				OR nomenclature.saby_id ILIKE '%' || $1 || '%')
			ORDER BY CASE
				WHEN UPPER(nomenclature.code) = UPPER($1) OR UPPER(nomenclature.article) = UPPER($1) OR UPPER(nomenclature.saby_id) = UPPER($1) THEN 0
				WHEN nomenclature.name ILIKE $1 || '%' THEN 1 ELSE 2
			END, nomenclature.balance DESC, nomenclature.name
			LIMIT 30
		), linked AS (
			SELECT DISTINCT alias.matched_saby_id AS saby_id
			FROM procurement_supplier_aliases alias
			JOIN candidates candidate ON candidate.saby_id=alias.matched_saby_id
			JOIN procurement_suppliers supplier ON supplier.id=alias.supplier_id
			WHERE alias.match_status='confirmed' AND supplier.active AND supplier.kind='international'
		)
		SELECT COALESCE((SELECT directory.variant_id FROM canonical_product_directory directory
			WHERE directory.active AND directory.saby_id=candidate.saby_id ORDER BY directory.variant_id LIMIT 1),0),
			candidate.saby_id,candidate.code,candidate.article,candidate.name,
			candidate.balance,candidate.price_minor::DOUBLE PRECISION / 100,linked.saby_id IS NOT NULL
		FROM candidates candidate
		LEFT JOIN linked ON linked.saby_id=candidate.saby_id
	`, query)
	if err != nil {
		return nil, fmt.Errorf("search Saby nomenclature for procurement: %w", err)
	}
	defer rows.Close()
	items := make([]NomenclatureCandidate, 0)
	for rows.Next() {
		var item NomenclatureCandidate
		if err := rows.Scan(&item.VariantID, &item.SabyID, &item.Code, &item.Article, &item.Name,
			&item.Balance, &item.Price, &item.SupplierLinked); err != nil {
			return nil, fmt.Errorf("scan Saby nomenclature candidate: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *PostgresStore) ListNomenclatureBalances(ctx context.Context, supplierID int64, ids []string) ([]NomenclatureBalance, error) {
	rows, err := store.pool.Query(ctx, `
		SELECT saby_id, balance, seen_at
		FROM saby_nomenclature
		WHERE saby_id = ANY($1) AND missing_since IS NULL
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list Saby balances for procurement: %w", err)
	}
	defer rows.Close()
	items := make([]NomenclatureBalance, 0, len(ids))
	for rows.Next() {
		var item NomenclatureBalance
		item.Defaults = []PlanProductDefault{}
		if err := rows.Scan(&item.SabyID, &item.Balance, &item.SeenAt); err != nil {
			return nil, fmt.Errorf("scan Saby balance for procurement: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	defaults, err := store.pool.Query(ctx, `
		SELECT defaults.saby_id,
			CASE WHEN defaults.pot_diameter_cm=-1 THEN NULL ELSE defaults.pot_diameter_cm::DOUBLE PRECISION END,
			CASE WHEN defaults.height_cm=-1 THEN NULL ELSE defaults.height_cm::DOUBLE PRECISION END,
			defaults.category,defaults.supplier_article,defaults.unit_price::DOUBLE PRECISION,defaults.units_per_package
		FROM procurement_product_defaults defaults JOIN procurement_suppliers supplier ON supplier.id=defaults.supplier_id
		WHERE defaults.supplier_id=$1 AND defaults.saby_id=ANY($2) AND defaults.currency=supplier.default_currency
		ORDER BY defaults.updated_at DESC`, supplierID, ids)
	if err != nil {
		return nil, fmt.Errorf("list supplier prices for procurement: %w", err)
	}
	defer defaults.Close()
	byID := make(map[string]int, len(items))
	for index, item := range items {
		byID[item.SabyID] = index
	}
	for defaults.Next() {
		var id string
		var value PlanProductDefault
		if err := defaults.Scan(&id, &value.PotDiameterCM, &value.HeightCM, &value.Category, &value.Article, &value.UnitPrice, &value.UnitsPerPackage); err != nil {
			return nil, fmt.Errorf("scan supplier price for procurement: %w", err)
		}
		if index, ok := byID[id]; ok {
			items[index].Defaults = append(items[index].Defaults, value)
		}
	}
	return items, defaults.Err()
}

func (store *PostgresStore) ResolveAlias(
	ctx context.Context,
	actor Actor,
	aliasID int64,
	input AliasResolution,
) (AliasReview, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return AliasReview{}, fmt.Errorf("begin resolve procurement alias: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	item, err := resolveAliasTx(ctx, tx, actor, aliasID, input)
	if err != nil {
		return AliasReview{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AliasReview{}, fmt.Errorf("commit procurement alias resolution: %w", err)
	}
	return item, nil
}

func resolveAliasTx(ctx context.Context, tx pgx.Tx, actor Actor, aliasID int64, input AliasResolution) (AliasReview, error) {
	var siteOrderID, previousVariant int64
	if input.VariantID > 0 {
		err := tx.QueryRow(ctx, `SELECT o.id,COALESCE(l.canonical_variant_id,0) FROM procurement_orders o JOIN procurement_order_lines l ON o.id=l.procurement_order_id
   WHERE l.id=$1 AND l.supplier_alias_id=$2 AND l.receiving_parent_line_id IS NULL AND NOT l.invoice_excluded
    AND l.reconciliation_status NOT IN ('missing','superseded') AND l.invoiced_qty>0
    AND l.receiving_mode IN ('catalog','awaiting_catalog') AND o.status IN ('review','invoice_received','ready_to_receive')
   FOR UPDATE OF o`, input.OrderLineID, aliasID).Scan(&siteOrderID, &previousVariant)
		if errors.Is(err, pgx.ErrNoRows) {
			return AliasReview{}, ErrNotFound
		}
		if err != nil {
			return AliasReview{}, fmt.Errorf("lock procurement order for site card: %w", err)
		}
	}
	var exists bool
	var canonicalVariantID int64
	if err := tx.QueryRow(ctx, `SELECT TRUE FROM procurement_supplier_aliases WHERE id = $1 FOR UPDATE`, aliasID).Scan(&exists); errors.Is(err, pgx.ErrNoRows) {
		return AliasReview{}, ErrNotFound
	} else if err != nil {
		return AliasReview{}, fmt.Errorf("lock procurement alias: %w", err)
	}
	editable, err := editableAliasOrders(ctx, tx, aliasID)
	if err != nil {
		return AliasReview{}, err
	}
	frozen := siteOrderID != 0 && !slices.Contains(editable, siteOrderID)
	if input.VariantID > 0 {
		err := tx.QueryRow(ctx, `SELECT d.variant_id, COALESCE(n.saby_id,'') FROM canonical_product_directory d
   LEFT JOIN saby_nomenclature n ON n.saby_id=d.saby_id AND n.missing_since IS NULL
   WHERE d.active AND d.product_status <> 'archived' AND d.variant_id=$1`, input.VariantID).Scan(&canonicalVariantID, &input.SabyID)
		if errors.Is(err, pgx.ErrNoRows) {
			return AliasReview{}, ErrNotFound
		}
		if err != nil {
			return AliasReview{}, fmt.Errorf("resolve exact site variant: %w", err)
		}
		if err := guardAliasDestinationChange(ctx, tx, aliasID, input.SabyID, canonicalVariantID, editable); err != nil {
			return AliasReview{}, err
		}
	} else if input.MatchStatus == "confirmed" {
		var candidateExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM saby_nomenclature WHERE saby_id=$1 AND missing_since IS NULL)`, input.SabyID).Scan(&candidateExists); err != nil {
			return AliasReview{}, fmt.Errorf("validate Saby nomenclature candidate: %w", err)
		}
		if !candidateExists {
			return AliasReview{}, ErrNotFound
		}
		if err := tx.QueryRow(ctx, `SELECT variant_id FROM canonical_product_directory
			WHERE active AND saby_id=$1 ORDER BY variant_id LIMIT 1`, input.SabyID).Scan(&canonicalVariantID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return AliasReview{}, fmt.Errorf("resolve canonical Saby candidate: %w", err)
		}
	}

	if frozen {
		// The mix receipt can be posted first. An awaiting regular plant already
		// has a calculated cost and price; attach its destination without
		// changing quantities or recalculating the posted mix.
		tag, err := tx.Exec(ctx, `UPDATE procurement_order_lines l SET canonical_variant_id=$2,
			saby_id=NULLIF($3,''),match_status='confirmed',receiving_mode='catalog',
			baseline_site_price_minor=(SELECT base_price_minor FROM product_variants WHERE id=$2),updated_at=now()
			WHERE l.id=$1 AND l.receiving_mode='awaiting_catalog' AND l.canonical_variant_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id
				WHERE b.procurement_order_id=l.procurement_order_id AND i.channel='saby_receipt'
				AND COALESCE(i.payload->>'receiptScope','')<>'mixes'
				AND `+dispatchedReceiptItemSQL+`)`,
			input.OrderLineID, canonicalVariantID, input.SabyID)
		if err != nil {
			return AliasReview{}, err
		}
		if tag.RowsAffected() == 0 {
			return AliasReview{}, &UserFacingError{Message: "По этой закупке уже отправлялось поступление. Можно выбрать карточку только для ещё не принятой позиции без карточки."}
		}
	}

	confidence := 0.0
	if input.MatchStatus == "confirmed" {
		confidence = 1
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_supplier_aliases SET
			matched_saby_id = NULLIF($2, ''), match_status = $3,
			canonical_variant_id = CASE WHEN $3='confirmed' THEN NULLIF($5,0) ELSE NULL END,
			confidence = $4, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, aliasID, input.SabyID, input.MatchStatus, confidence, canonicalVariantID); err != nil {
		return AliasReview{}, fmt.Errorf("resolve procurement alias: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_order_lines SET
			saby_id = NULLIF($2, ''), match_status = $3,
 receiving_mode=CASE WHEN receiving_mode='awaiting_catalog' AND $3='confirmed' THEN 'catalog' ELSE receiving_mode END,
			canonical_variant_id = CASE WHEN $3='confirmed' THEN NULLIF($4,0) ELSE NULL END,
            baseline_site_price_minor = CASE WHEN canonical_variant_id IS NOT DISTINCT FROM NULLIF($4,0) THEN baseline_site_price_minor END,
            retail_override_rub = CASE WHEN canonical_variant_id IS NULL OR canonical_variant_id IS NOT DISTINCT FROM NULLIF($4,0) THEN retail_override_rub END,
            channel_prices = CASE WHEN canonical_variant_id IS NULL OR canonical_variant_id IS NOT DISTINCT FROM NULLIF($4,0) THEN channel_prices ELSE '{}'::jsonb END,
            dimensions_reviewed = dimensions_reviewed AND canonical_variant_id IS NOT DISTINCT FROM NULLIF($4,0),
			purchase_unit_rub = NULL,additional_purchase_unit_rub=NULL, trolley_delivery_unit_rub = NULL,
			ryazan_delivery_unit_rub = NULL, unit_cost_rub = NULL,
			proposed_retail_rub = NULL, proposed_marketplace_rub = NULL,
			proposed_marketplace_strike_rub = NULL,channel_quotes='{}'::JSONB, updated_at = CURRENT_TIMESTAMP
		WHERE supplier_alias_id = $1 AND (receiving_mode='catalog' OR (receiving_mode='awaiting_catalog' AND $3='confirmed')) AND procurement_order_id=ANY($5)
	`, aliasID, input.SabyID, input.MatchStatus, canonicalVariantID, editable); err != nil {
		return AliasReview{}, fmt.Errorf("resolve procurement order lines: %w", err)
	}
	if input.MatchStatus == "confirmed" {
		var orderIDs []int64
		if err := confirmOriginalPlanAliases(ctx, tx, actor.CustomerID, aliasID, input.SabyID, canonicalVariantID, input.OrderLineID, previousVariant, editable); err != nil {
			return AliasReview{}, err
		}
		if siteOrderID > 0 && !frozen {
			if err := pairSelectedSiteVariant(ctx, tx, actor.CustomerID, siteOrderID, input.OrderLineID); err != nil {
				return AliasReview{}, err
			}
		}
		if input.SabyID != "" {
			var err error
			if input.VariantID == 0 {
				orderIDs, err = reconcileLateAliasMatches(ctx, tx, aliasID, input.SabyID, editable)
			}
			if err != nil {
				return AliasReview{}, fmt.Errorf("reconcile procurement lines after late alias match: %w", err)
			}
		}
		affected, err := tx.Query(ctx, `SELECT DISTINCT l.procurement_order_id FROM procurement_order_lines l JOIN procurement_orders o ON o.id=l.procurement_order_id WHERE l.supplier_alias_id=$1 AND l.receiving_mode IN ('catalog','awaiting_catalog') AND o.id=ANY($2)`, aliasID, editable)
		if err != nil {
			return AliasReview{}, err
		}
		for affected.Next() {
			var id int64
			if err := affected.Scan(&id); err != nil {
				affected.Close()
				return AliasReview{}, err
			}
			orderIDs = append(orderIDs, id)
		}
		err = affected.Err()
		affected.Close()
		if err != nil {
			return AliasReview{}, err
		}
		for _, orderID := range orderIDs {
			if err := reconcileConfirmedInvoiceGroups(ctx, tx, actor.CustomerID, orderID); err != nil {
				return AliasReview{}, err
			}
			if err := releaseOrderAllocations(ctx, tx, orderID, "late_alias_reconcile"); err != nil {
				return AliasReview{}, fmt.Errorf("release allocations after late alias match: %w", err)
			}
			if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
				return AliasReview{}, fmt.Errorf("rebalance allocations after late alias match: %w", err)
			}
		}
	}

	if siteOrderID > 0 {
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET comparison_accepted=TRUE,
   comparison_note='Связано с карточкой сайта',updated_at=CURRENT_TIMESTAMP
   WHERE id=$1 AND procurement_order_id=$2 AND reconciliation_status='added' AND NOT comparison_accepted`, input.OrderLineID, siteOrderID); err != nil {
			return AliasReview{}, err
		}
	}

	// A prepared document contains a snapshot of the old Saby IDs and balances.
	// After an alias is moved to another card that snapshot must not be reused.
	// Cancel only batches which have not produced a successful external action;
	// an already completed Saby document remains immutable and visible in history.
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches batch SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP
		WHERE batch.procurement_order_id IN (
			SELECT DISTINCT procurement_order_id FROM procurement_order_lines WHERE supplier_alias_id = $1 AND receiving_mode IN ('catalog','awaiting_catalog')
		) AND batch.procurement_order_id=ANY($2) AND batch.status IN ('draft', 'partially_completed')
		AND NOT EXISTS (
			SELECT 1 FROM procurement_action_items item
			WHERE item.batch_id = batch.id AND item.status = 'completed'
		)
	`, aliasID, editable); err != nil {
		return AliasReview{}, fmt.Errorf("cancel stale procurement batches after rematch: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_orders SET status = 'review', calculated_at = NULL,
			calculation_settings = NULL, calculation_version = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id=ANY($2) AND id IN (
			SELECT DISTINCT procurement_order_id FROM procurement_order_lines WHERE supplier_alias_id = $1 AND receiving_mode IN ('catalog','awaiting_catalog')
		)
	`, aliasID, editable); err != nil {
		return AliasReview{}, fmt.Errorf("invalidate procurement calculation after rematch: %w", err)
	}
	if input.MatchStatus == "confirmed" && input.SabyID != "" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement_supplier_products (supplier_id, saby_id, canonical_variant_id, supplier_article, availability_status, updated_by)
			SELECT supplier_id, $2, NULLIF($4,0), supplier_article, availability_status, NULLIF($3,0)
			FROM procurement_supplier_aliases WHERE id = $1
			ON CONFLICT (supplier_id, saby_id) DO UPDATE SET
				supplier_article = CASE WHEN EXCLUDED.supplier_article <> '' THEN EXCLUDED.supplier_article ELSE procurement_supplier_products.supplier_article END,
				updated_by = EXCLUDED.updated_by, updated_at = CURRENT_TIMESTAMP
		`, aliasID, input.SabyID, actor.CustomerID, canonicalVariantID); err != nil {
			return AliasReview{}, fmt.Errorf("upsert procurement supplier product: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_documents d SET
			parse_status = CASE WHEN d.arithmetic_status <> 'ok' OR EXISTS (
				SELECT 1 FROM procurement_order_lines l
				WHERE l.procurement_document_id = d.id AND l.match_status IN ('unmatched', 'suggested', 'new_product')
			) THEN 'review' ELSE 'parsed' END,
			updated_at = CURRENT_TIMESTAMP
		WHERE EXISTS (
			SELECT 1 FROM procurement_order_lines affected
			WHERE affected.procurement_document_id = d.id AND affected.supplier_alias_id = $1 AND affected.receiving_mode IN ('catalog','awaiting_catalog')
		)
	`, aliasID); err != nil {
		return AliasReview{}, fmt.Errorf("refresh procurement document review status: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_orders o SET
			status = CASE WHEN EXISTS (
				SELECT 1 FROM procurement_order_lines l
				WHERE l.procurement_order_id = o.id AND l.match_status IN ('unmatched', 'suggested', 'new_product')
			) OR EXISTS (
				SELECT 1 FROM procurement_documents d
				WHERE d.procurement_order_id = o.id AND d.arithmetic_status <> 'ok'
			) THEN 'review' ELSE 'invoice_received' END,
			updated_at = CURRENT_TIMESTAMP
		WHERE o.id=ANY($2) AND EXISTS (
			SELECT 1 FROM procurement_order_lines affected
			WHERE affected.procurement_order_id = o.id AND affected.supplier_alias_id = $1 AND affected.receiving_mode IN ('catalog','awaiting_catalog')
		)
	`, aliasID, editable); err != nil {
		return AliasReview{}, fmt.Errorf("refresh procurement order review status: %w", err)
	}

	item, err := loadAliasReview(ctx, tx, aliasID)
	if err != nil {
		return AliasReview{}, err
	}
	if err := audit(ctx, tx, actor, "procurement.alias.resolve", "procurement_supplier_alias", aliasID, item); err != nil {
		return AliasReview{}, err
	}
	return item, nil
}

func reconcileLateAliasMatches(ctx context.Context, tx pgx.Tx, aliasID int64, sabyID string, editable []int64) ([]int64, error) {
	type lateAliasPair struct {
		orderID    int64
		addedID    int64
		plannedID  int64
		documentID int64
		sourceLine int
	}
	rows, err := tx.Query(ctx, `
		WITH unique_added AS (
			SELECT line.procurement_order_id,line.saby_id,MIN(line.id) AS added_id
			FROM procurement_order_lines line
			JOIN procurement_supplier_aliases alias ON alias.id=line.supplier_alias_id
			WHERE line.supplier_alias_id=$1 AND line.saby_id=$2
				AND alias.match_status='confirmed' AND alias.matched_saby_id=line.saby_id
				AND line.procurement_document_id IS NOT NULL AND line.source_line IS NOT NULL
				AND line.reconciliation_status='added' AND line.match_status='confirmed'
				AND NOT line.invoice_excluded
			GROUP BY line.procurement_order_id,line.saby_id
			HAVING COUNT(*)=1
		), unique_missing AS (
			SELECT procurement_order_id,saby_id,MIN(id) AS planned_id
			FROM procurement_order_lines
			WHERE saby_id=$2 AND procurement_document_id IS NULL
				AND ordered_qty>0 AND reconciliation_status='missing'
			GROUP BY procurement_order_id,saby_id
			HAVING COUNT(*)=1
		)
		SELECT added.procurement_order_id,added.added_id,missing.planned_id,
			invoice.procurement_document_id,invoice.source_line
		FROM unique_added added
		JOIN unique_missing missing USING(procurement_order_id,saby_id)
		JOIN procurement_orders orders ON orders.id=added.procurement_order_id
		JOIN procurement_order_lines invoice ON invoice.id=added.added_id
		WHERE orders.id=ANY($3)
	`, aliasID, sabyID, editable)
	if err != nil {
		return nil, err
	}
	pairs := make([]lateAliasPair, 0)
	for rows.Next() {
		var pair lateAliasPair
		if err := rows.Scan(&pair.orderID, &pair.addedID, &pair.plannedID, &pair.documentID, &pair.sourceLine); err != nil {
			rows.Close()
			return nil, err
		}
		pairs = append(pairs, pair)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	seen := map[int64]struct{}{}
	orderIDs := make([]int64, 0, len(pairs))
	for _, pair := range pairs {
		// Free the document/source-line unique key before moving invoice provenance
		// onto the buyer's original planned row. The superseded row keeps all
		// parsed invoice facts, while the active row becomes the single source of truth.
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET
			procurement_document_id=NULL,reconciliation_status='superseded',updated_at=CURRENT_TIMESTAMP
			WHERE id=$1`, pair.addedID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines planned SET
			procurement_document_id=$3,supplier_alias_id=invoice.supplier_alias_id,
			canonical_variant_id=COALESCE(invoice.canonical_variant_id,planned.canonical_variant_id),
			invoice_raw_name=invoice.invoice_raw_name,invoice_supplier_article=invoice.invoice_supplier_article,dimensions_reviewed=FALSE,
			invoiced_qty=invoice.invoiced_qty,unit_price=invoice.unit_price,line_total=invoice.line_total,load_unit=invoice.load_unit,
			match_status=invoice.match_status,source_page=invoice.source_page,source_line=$4,
			comparison_accepted=FALSE,comparison_note='',
			reconciliation_status=CASE WHEN planned.ordered_qty IS DISTINCT FROM invoice.invoiced_qty
				OR planned.expected_unit_price IS NULL OR invoice.unit_price IS NULL
				OR ABS(planned.expected_unit_price-invoice.unit_price)>.005
				THEN 'changed' ELSE 'matched' END,
			updated_at=CURRENT_TIMESTAMP
			FROM procurement_order_lines invoice WHERE planned.id=$1 AND invoice.id=$2`,
			pair.plannedID, pair.addedID, pair.documentID, pair.sourceLine); err != nil {
			return nil, err
		}
		if _, ok := seen[pair.orderID]; !ok {
			seen[pair.orderID] = struct{}{}
			orderIDs = append(orderIDs, pair.orderID)
		}
	}
	return orderIDs, nil
}

func pairInvoiceLineWithPlan(ctx context.Context, tx pgx.Tx, actorID, orderID, plannedID, invoiceID int64) error {
	var plannedSaby string
	var plannedCanonical int64
	var aliasID, documentID int64
	var sourceLine int
	var accepted bool
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(planned.saby_id,''),COALESCE(planned.canonical_variant_id,
			(SELECT variant_id FROM canonical_product_directory WHERE active AND saby_id=planned.saby_id ORDER BY variant_id LIMIT 1),0),
			invoice.supplier_alias_id,invoice.procurement_document_id,invoice.source_line,invoice.comparison_accepted
		FROM procurement_order_lines planned
		JOIN procurement_order_lines invoice ON invoice.procurement_order_id=planned.procurement_order_id
		WHERE planned.id=$1 AND planned.procurement_order_id=$2
			AND planned.ordered_qty>0 AND planned.procurement_document_id IS NULL
			AND planned.reconciliation_status='missing' AND NOT planned.invoice_excluded
			AND invoice.id=$3 AND invoice.ordered_qty=0 AND invoice.procurement_document_id IS NOT NULL
			AND invoice.source_line IS NOT NULL AND invoice.supplier_alias_id IS NOT NULL
			AND invoice.reconciliation_status='added' AND NOT invoice.invoice_excluded AND invoice.receiving_mode='catalog' AND invoice.receiving_parent_line_id IS NULL
		FOR UPDATE OF planned,invoice
	`, plannedID, orderID, invoiceID).Scan(&plannedSaby, &plannedCanonical, &aliasID, &documentID, &sourceLine, &accepted)
	if errors.Is(err, pgx.ErrNoRows) {
		return swapInvoiceAssignmentsBetweenPlans(ctx, tx, actorID, orderID, plannedID, invoiceID)
	}
	if err != nil {
		return fmt.Errorf("lock manual procurement reconciliation pair: %w", err)
	}
	if accepted {
		return appendInvoiceLinesToPlan(ctx, tx, actorID, orderID, plannedID, []int64{invoiceID})
	}
	if plannedSaby != "" || plannedCanonical > 0 {
		var planAliasID int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(supplier_alias_id,0) FROM procurement_order_lines WHERE id=$1`, plannedID).Scan(&planAliasID); err != nil {
			return err
		}
		if planAliasID > 0 {
			if err := remapProcurementAlias(ctx, tx, actorID, planAliasID, plannedSaby, plannedCanonical); err != nil {
				return err
			}
		}
		if err := remapProcurementAlias(ctx, tx, actorID, aliasID, plannedSaby, plannedCanonical); err != nil {
			return err
		}
	}
	// Release the document/source-line unique key before transferring invoice
	// provenance to the buyer's original planned row.
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET procurement_document_id=NULL,
		reconciliation_status='superseded',updated_at=CURRENT_TIMESTAMP WHERE id=$1`, invoiceID); err != nil {
		return fmt.Errorf("supersede manually matched supplier line: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines planned SET
		procurement_document_id=$3,supplier_alias_id=invoice.supplier_alias_id,
		canonical_variant_id=CASE WHEN $5>0 THEN $5 ELSE COALESCE(invoice.canonical_variant_id,planned.canonical_variant_id) END,
		invoice_raw_name=invoice.invoice_raw_name,invoice_supplier_article=invoice.invoice_supplier_article,dimensions_reviewed=FALSE,
		invoiced_qty=invoice.invoiced_qty,unit_price=invoice.unit_price,line_total=invoice.line_total,load_unit=invoice.load_unit,
		match_status=CASE WHEN $6<>'' OR $5>0 THEN 'confirmed' ELSE invoice.match_status END,
		source_page=invoice.source_page,source_line=$4,comparison_accepted=FALSE,comparison_note='',
		reconciliation_status=CASE WHEN planned.ordered_qty IS DISTINCT FROM invoice.invoiced_qty
			OR planned.expected_unit_price IS NULL OR invoice.unit_price IS NULL
			OR ABS(planned.expected_unit_price-invoice.unit_price)>.005 THEN 'changed' ELSE 'matched' END,
		updated_at=CURRENT_TIMESTAMP
		FROM procurement_order_lines invoice WHERE planned.id=$1 AND invoice.id=$2`,
		plannedID, invoiceID, documentID, sourceLine, plannedCanonical, plannedSaby); err != nil {
		return fmt.Errorf("merge supplier invoice row into procurement plan: %w", err)
	}
	return nil
}

type procurementInvoiceAssignment struct {
	components json.RawMessage
	loadUnit   string
	aliasID    int64
	documentID int64
	rawName    string
	article    string
	quantity   int
	unitPrice  float64
	lineTotal  float64
	sourcePage int
	sourceLine int
}

type procurementPlanIdentity struct {
	id        int64
	sabyID    string
	canonical int64
	invoice   procurementInvoiceAssignment
}

func swapInvoiceAssignmentsBetweenPlans(ctx context.Context, tx pgx.Tx, actorID, orderID, firstID, secondID int64) error {
	if firstID == secondID {
		return &UserFacingError{Message: "Выберите другую строку инвойса"}
	}
	rows, err := tx.Query(ctx, `
		SELECT line.id,COALESCE(line.saby_id,''),COALESCE(line.canonical_variant_id,
			(SELECT variant_id FROM canonical_product_directory WHERE active AND saby_id=line.saby_id ORDER BY variant_id LIMIT 1),0),
			line.supplier_alias_id,line.procurement_document_id,line.invoice_raw_name,line.invoice_supplier_article,
			COALESCE(line.invoiced_qty,0),COALESCE(line.unit_price,0)::DOUBLE PRECISION,COALESCE(line.line_total,0)::DOUBLE PRECISION,
			COALESCE(line.source_page,0),line.source_line,line.invoice_components,line.load_unit
		FROM procurement_order_lines line
		WHERE line.procurement_order_id=$1 AND line.id IN($2,$3)
			AND line.receiving_mode='catalog' AND line.ordered_qty>0 AND line.procurement_document_id IS NOT NULL
			AND line.supplier_alias_id IS NOT NULL AND line.source_line IS NOT NULL
			AND line.reconciliation_status IN('matched','changed') AND NOT line.invoice_excluded
		ORDER BY line.id FOR UPDATE
	`, orderID, firstID, secondID)
	if err != nil {
		return fmt.Errorf("query invoice assignments for swap: %w", err)
	}
	defer rows.Close()
	plans := make(map[int64]procurementPlanIdentity, 2)
	for rows.Next() {
		var plan procurementPlanIdentity
		if err := rows.Scan(&plan.id, &plan.sabyID, &plan.canonical, &plan.invoice.aliasID, &plan.invoice.documentID,
			&plan.invoice.rawName, &plan.invoice.article, &plan.invoice.quantity, &plan.invoice.unitPrice,
			&plan.invoice.lineTotal, &plan.invoice.sourcePage, &plan.invoice.sourceLine, &plan.invoice.components, &plan.invoice.loadUnit); err != nil {
			return fmt.Errorf("scan invoice assignment for swap: %w", err)
		}
		plans[plan.id] = plan
	}
	if err := rows.Err(); err != nil {
		return err
	}
	first, firstOK := plans[firstID]
	second, secondOK := plans[secondID]
	if !firstOK || !secondOK || (first.sabyID == "" && first.canonical == 0) || (second.sabyID == "" && second.canonical == 0) {
		return &UserFacingError{Message: "Эти строки нельзя поменять местами. Обновите закупку и выберите две сопоставленные позиции"}
	}
	if first.invoice.aliasID == second.invoice.aliasID && (first.sabyID != second.sabyID || first.canonical != second.canonical) {
		return &UserFacingError{Message: "У этих строк один ключ поставщика. Сначала уточните размеры, чтобы разделить варианты товара"}
	}
	aliasPlans := map[int64]procurementPlanIdentity{}
	for _, pair := range []struct {
		invoice procurementInvoiceAssignment
		plan    procurementPlanIdentity
	}{{second.invoice, first}, {first.invoice, second}} {
		var parts []struct {
			AliasID int64 `json:"aliasId"`
		}
		if err := json.Unmarshal(pair.invoice.components, &parts); err != nil {
			return err
		}
		parts = append(parts, struct {
			AliasID int64 `json:"aliasId"`
		}{pair.invoice.aliasID})
		for _, part := range parts {
			if part.AliasID <= 0 {
				continue
			}
			if previous, ok := aliasPlans[part.AliasID]; ok && (previous.sabyID != pair.plan.sabyID || previous.canonical != pair.plan.canonical) {
				return &UserFacingError{Message: "Один ключ поставщика встретился у разных товаров. Сначала уточните размеры."}
			}
			aliasPlans[part.AliasID] = pair.plan
		}
	}
	aliasIDs := make([]int64, 0, len(aliasPlans))
	for id := range aliasPlans {
		aliasIDs = append(aliasIDs, id)
	}
	sort.Slice(aliasIDs, func(i, j int) bool { return aliasIDs[i] < aliasIDs[j] })
	for _, id := range aliasIDs {
		plan := aliasPlans[id]
		if err := remapProcurementAlias(ctx, tx, actorID, id, plan.sabyID, plan.canonical); err != nil {
			return err
		}
	}

	// Free one unique (document, source_line) slot, then rotate the two invoice
	// assignments. Planned Saby cards, planned prices, dimensions and packaging
	// remain on their original rows.
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET procurement_document_id=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, firstID); err != nil {
		return fmt.Errorf("release invoice assignment for swap: %w", err)
	}
	if err := applyProcurementInvoiceAssignment(ctx, tx, secondID, second, first.invoice); err != nil {
		return err
	}
	if err := applyProcurementInvoiceAssignment(ctx, tx, firstID, first, second.invoice); err != nil {
		return err
	}
	return nil
}

func remapProcurementAlias(ctx context.Context, tx pgx.Tx, actorID, aliasID int64, sabyID string, canonical int64) error {
	if err := propagateProcurementAlias(ctx, tx, aliasID, sabyID, canonical); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_supplier_aliases SET
		matched_saby_id=NULLIF($2,''),canonical_variant_id=NULLIF($3,0),match_status='confirmed',confidence=1,updated_at=CURRENT_TIMESTAMP
		WHERE id=$1`, aliasID, sabyID, canonical); err != nil {
		return fmt.Errorf("confirm supplier alias from manual invoice match: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO procurement_supplier_products(
		supplier_id,saby_id,canonical_variant_id,supplier_article,availability_status,updated_by)
		SELECT supplier_id,$2,NULLIF($3,0),supplier_article,'available',NULLIF($4,0)
		FROM procurement_supplier_aliases WHERE id=$1 AND $2<>''
		ON CONFLICT (supplier_id,saby_id) DO UPDATE SET
			canonical_variant_id=COALESCE(EXCLUDED.canonical_variant_id,procurement_supplier_products.canonical_variant_id),
			supplier_article=CASE WHEN EXCLUDED.supplier_article<>'' THEN EXCLUDED.supplier_article ELSE procurement_supplier_products.supplier_article END,
			availability_status='available',updated_by=EXCLUDED.updated_by,updated_at=CURRENT_TIMESTAMP`,
		aliasID, sabyID, canonical, actorID); err != nil {
		return fmt.Errorf("remember supplier product from manual invoice match: %w", err)
	}
	return nil
}

func applyProcurementInvoiceAssignment(ctx context.Context, tx pgx.Tx, lineID int64, plan procurementPlanIdentity, invoice procurementInvoiceAssignment) error {
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET
		procurement_document_id=$2,supplier_alias_id=$3,dimensions_reviewed=FALSE,invoice_raw_name=$4,invoice_supplier_article=$5,
		invoiced_qty=$6,unit_price=$7,line_total=$8,source_page=NULLIF($9,0),source_line=$10,invoice_components=$12::JSONB,load_unit=$13,saby_id=NULLIF($14,''),
		match_status='confirmed',canonical_variant_id=NULLIF($11,0),comparison_accepted=FALSE,comparison_note='',
		reconciliation_status=CASE WHEN ordered_qty IS DISTINCT FROM $6::INTEGER
			OR expected_unit_price IS NULL OR ABS(expected_unit_price-$7::NUMERIC)>.005
 OR EXISTS(SELECT 1 FROM jsonb_array_elements($12::JSONB) v WHERE ABS(expected_unit_price-(v->>'unitPrice')::NUMERIC)>.005) THEN 'changed' ELSE 'matched' END,
		purchase_unit_rub=NULL,additional_purchase_unit_rub=NULL,trolley_delivery_unit_rub=NULL,ryazan_delivery_unit_rub=NULL,unit_cost_rub=NULL,
		proposed_retail_rub=NULL,proposed_marketplace_rub=NULL,proposed_marketplace_strike_rub=NULL,channel_quotes='{}'::JSONB,updated_at=CURRENT_TIMESTAMP
		WHERE id=$1`, lineID, invoice.documentID, invoice.aliasID, invoice.rawName, invoice.article,
		invoice.quantity, invoice.unitPrice, invoice.lineTotal, invoice.sourcePage, invoice.sourceLine, plan.canonical, string(invoice.components), invoice.loadUnit, plan.sabyID); err != nil {
		return fmt.Errorf("apply swapped invoice assignment: %w", err)
	}
	return nil
}

func (store *PostgresStore) UpdateOrderLine(ctx context.Context, actor Actor, lineID int64, input OrderLineUpdate) (OrderDetail, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("begin update procurement line: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var orderID int64
	var orderStatus string
	err = tx.QueryRow(ctx, `
		SELECT l.procurement_order_id,o.status FROM procurement_order_lines l
		JOIN procurement_orders o ON o.id = l.procurement_order_id
		WHERE l.id = $1 AND l.receiving_parent_line_id IS NULL AND o.status NOT IN ('received', 'cancelled') FOR UPDATE OF l, o
	`, lineID).Scan(&orderID, &orderStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderDetail{}, ErrNotFound
	}
	if err != nil {
		return OrderDetail{}, fmt.Errorf("lock procurement line: %w", err)
	}
	if input.SiteVariantID != nil {
		if err := linkProcurementSiteLine(ctx, tx, actor, lineID, *input.SiteVariantID); err != nil {
			return OrderDetail{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderDetail{}, fmt.Errorf("commit procurement site card: %w", err)
		}
		return store.OrderDetail(ctx, orderID)
	}
	if input.DeliveryEstimate != nil || input.ChannelCosts != nil || input.ChannelPrices != nil || input.RetailOverrideRUB != nil || input.PotDiameterCM != nil || input.HeightCM != nil || input.LoadUnit != nil {
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id WHERE b.procurement_order_id=$1 AND (b.status NOT IN('draft','cancelled','completed') OR (b.status<>'cancelled' AND i.channel='saby_receipt' AND i.status NOT IN('draft','skipped','not_configured'))))`, orderID).Scan(&busy); err != nil {
			return OrderDetail{}, err
		}
		if busy {
			return OrderDetail{}, &UserFacingError{Message: "По закупке уже отправлялись цены или поступление. Сначала сверьте фактические документы."}
		}
	}
	if orderStatus == "ordered" || (orderStatus != "draft" && input.ExpectedUnitPrice != nil) {
		return OrderDetail{}, ErrInvalidInput
	}
	if input.ReceivingMode != nil || input.ReceivingAllocations != nil {
		if err := updateReceivingLine(ctx, tx, actor, lineID, orderID, input); err != nil {
			return OrderDetail{}, err
		}
		if err := audit(ctx, tx, actor, "procurement.receiving.update", "procurement_order_line", lineID, input); err != nil {
			return OrderDetail{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderDetail{}, err
		}
		return store.OrderDetail(ctx, orderID)
	}
	if err := guardSplitReceiptChanges(ctx, tx, orderID); err != nil {
		return OrderDetail{}, err
	}
	if input.InvoiceLineIDs != nil || input.InvoiceLineID != nil || input.InvoiceExcluded != nil {
		var classified bool
		if err := tx.QueryRow(ctx, `SELECT receiving_mode<>'catalog' FROM procurement_order_lines WHERE id=$1`, lineID).Scan(&classified); err != nil {
			return OrderDetail{}, err
		}
		if classified {
			return OrderDetail{}, &UserFacingError{Message: "Сначала верните строку к обычной приёмке, затем измените состав инвойса."}
		}
		var immutable bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procurement_action_batches b WHERE b.procurement_order_id=$1
        AND (b.status='processing' OR EXISTS(SELECT 1 FROM procurement_action_items i WHERE i.batch_id=b.id AND i.channel='saby_receipt' AND i.status='completed')))`, orderID).Scan(&immutable); err != nil {
			return OrderDetail{}, err
		}
		if immutable {
			return OrderDetail{}, &UserFacingError{Message: "Поступление уже отправляется или создано. Сначала сверьте фактический документ СБИС."}
		}
	}
	if input.ChannelPrices != nil {
		data, err := json.Marshal(input.ChannelPrices)
		if err != nil {
			return OrderDetail{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET channel_prices=$2::JSONB WHERE id=$1`, lineID, string(data)); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.RetailOverrideRUB != nil {
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET retail_override_rub=NULLIF($2,0) WHERE id=$1`, lineID, *input.RetailOverrideRUB); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.ChannelCosts != nil {
		var tax float64
		if err := tx.QueryRow(ctx, `SELECT tax_rate::DOUBLE PRECISION FROM procurement_pricing_settings WHERE id=1`).Scan(&tax); err != nil {
			return OrderDetail{}, err
		}
		for _, costs := range input.ChannelCosts {
			if !validateChannelCosts(costs, tax) {
				return OrderDetail{}, ErrInvalidInput
			}
		}
		data, err := json.Marshal(input.ChannelCosts)
		if err != nil {
			return OrderDetail{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE procurement_order_lines SET channel_costs=$2::JSONB WHERE id=$1`, lineID, string(data)); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.ConfirmSuggestedPair {
		if len(input.InvoiceLineIDs) != 1 {
			return OrderDetail{}, ErrInvalidInput
		}
		var eligible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procurement_order_lines p JOIN procurement_order_lines i ON i.procurement_order_id=p.procurement_order_id
        WHERE p.id=$1 AND i.id=$2 AND p.reconciliation_status='missing' AND i.reconciliation_status='added'
        AND NOT i.comparison_accepted AND i.receiving_mode='catalog' AND p.ordered_qty=i.invoiced_qty AND p.expected_unit_price=i.unit_price
        AND (p.canonical_variant_id IS NULL OR i.canonical_variant_id IS NULL OR p.canonical_variant_id=i.canonical_variant_id)
        AND (p.saby_id IS NULL OR i.saby_id IS NULL OR p.saby_id=i.saby_id))`, lineID, input.InvoiceLineIDs[0]).Scan(&eligible); err != nil {
			return OrderDetail{}, err
		}
		if !eligible {
			return OrderDetail{}, &UserFacingError{Message: "Предложение изменилось. Обновите список и проверьте пару."}
		}
	}
	if e := input.DeliveryEstimate; e != nil {
		tag, err := tx.Exec(ctx, `INSERT INTO procurement_delivery_estimates AS prior(order_line_id,document_id,source_page,source_line,pot_diameter_cm,height_cm)
  SELECT l.id,l.procurement_document_id,l.source_page,l.source_line,$3::numeric,$4::numeric
  FROM procurement_order_lines l JOIN procurement_invoice_dimensions i ON i.line_id=l.id
  WHERE l.id=$1 AND l.procurement_document_id=$2 AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded'
  AND ($3::numeric IS NULL OR COALESCE(i.pot_diameter_cm,variant_numeric_attribute(l.canonical_variant_id,'pot_diameter_cm'),0)=0)
  AND ($4::numeric IS NULL OR COALESCE(i.height_cm,variant_numeric_attribute(l.canonical_variant_id,'height_cm'),0)=0)
  ON CONFLICT(order_line_id) DO UPDATE SET document_id=EXCLUDED.document_id,source_page=EXCLUDED.source_page,source_line=EXCLUDED.source_line,
  pot_diameter_cm=COALESCE(EXCLUDED.pot_diameter_cm,CASE WHEN (prior.document_id,prior.source_page,prior.source_line) IS NOT DISTINCT FROM (EXCLUDED.document_id,EXCLUDED.source_page,EXCLUDED.source_line) THEN prior.pot_diameter_cm END),
  height_cm=COALESCE(EXCLUDED.height_cm,CASE WHEN (prior.document_id,prior.source_page,prior.source_line) IS NOT DISTINCT FROM (EXCLUDED.document_id,EXCLUDED.source_page,EXCLUDED.source_line) THEN prior.height_cm END)`, lineID, e.DocumentID, e.PotDiameterCM, e.HeightCM)
		if err != nil {
			return OrderDetail{}, err
		}
		if tag.RowsAffected() != 1 {
			return OrderDetail{}, &UserFacingError{Message: "Данные строки изменились. Откройте закупку заново и проверьте размеры."}
		}
	}
	if input.PotDiameterCM != nil || input.HeightCM != nil {
		if _, err = tx.Exec(ctx, `INSERT INTO procurement_invoice_size_corrections AS c(order_line_id,document_id,source_line,source_page,pot_diameter_cm,height_cm)
            SELECT l.id,l.procurement_document_id,l.source_line,l.source_page,COALESCE($2::numeric,sz.pot_diameter_cm),COALESCE($3::numeric,sz.height_cm)
            FROM procurement_order_lines l JOIN procurement_invoice_dimensions sz ON sz.line_id=l.id
            WHERE l.id=$1 AND l.procurement_document_id IS NOT NULL
            ON CONFLICT(order_line_id) DO UPDATE SET document_id=EXCLUDED.document_id,source_line=EXCLUDED.source_line,source_page=EXCLUDED.source_page,
            pot_diameter_cm=EXCLUDED.pot_diameter_cm,height_cm=EXCLUDED.height_cm`, lineID, input.PotDiameterCM, input.HeightCM); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.InvoiceLineIDs != nil {
		if err := appendInvoiceLinesToPlan(ctx, tx, actor.CustomerID, orderID, lineID, input.InvoiceLineIDs); err != nil {
			return OrderDetail{}, err
		}
		if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
			return OrderDetail{}, err
		}
	} else if input.InvoiceLineID != nil {
		if err := pairInvoiceLineWithPlan(ctx, tx, actor.CustomerID, orderID, lineID, *input.InvoiceLineID); err != nil {
			return OrderDetail{}, err
		}
		if err := reconcileConfirmedInvoiceGroups(ctx, tx, actor.CustomerID, orderID); err != nil {
			return OrderDetail{}, err
		}
		if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
			return OrderDetail{}, fmt.Errorf("rebalance requests after manual invoice match: %w", err)
		}
	} else {
		_, err = tx.Exec(ctx, `
		UPDATE procurement_order_lines SET
			expected_unit_price = CASE WHEN $2 THEN $3 ELSE expected_unit_price END,
			pot_diameter_cm = CASE WHEN $4 THEN $5 ELSE pot_diameter_cm END,
			height_cm = CASE WHEN $6 THEN $7 ELSE height_cm END,
            dimensions_reviewed = CASE WHEN $4 OR $6 THEN FALSE ELSE dimensions_reviewed END,
			load_unit = CASE WHEN $8 THEN $9 ELSE load_unit END,
			comparison_accepted = CASE WHEN $10 THEN $11 ELSE comparison_accepted END,
			comparison_note = CASE WHEN $12 THEN $13 ELSE comparison_note END,
			invoice_excluded = CASE WHEN $14 THEN $15 ELSE invoice_excluded END,
			invoice_exclusion_reason = CASE WHEN $14 THEN CASE WHEN $15 THEN $16 ELSE '' END ELSE invoice_exclusion_reason END,
			invoice_excluded_at = CASE WHEN $14 THEN CASE WHEN $15 THEN CURRENT_TIMESTAMP ELSE NULL END ELSE invoice_excluded_at END,
			invoice_excluded_by = CASE WHEN $14 THEN CASE WHEN $15 THEN $17::BIGINT ELSE NULL END ELSE invoice_excluded_by END,
			reconciliation_status = CASE WHEN $14 THEN CASE WHEN $15 THEN 'excluded'
				WHEN procurement_document_id IS NULL THEN 'missing'
				WHEN ordered_qty=0 THEN 'added'
				WHEN invoiced_qty IS DISTINCT FROM ordered_qty OR expected_unit_price IS NULL OR unit_price IS NULL
					OR ABS(expected_unit_price-unit_price)>.005 THEN 'changed'
				ELSE 'matched' END ELSE reconciliation_status END,
			purchase_unit_rub = NULL,additional_purchase_unit_rub=NULL, trolley_delivery_unit_rub = NULL,
			ryazan_delivery_unit_rub = NULL, unit_cost_rub = NULL,
			proposed_retail_rub = NULL, proposed_marketplace_rub = NULL,
			proposed_marketplace_strike_rub = NULL,channel_quotes='{}'::JSONB, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, lineID,
			input.ExpectedUnitPrice != nil, input.ExpectedUnitPrice,
			input.PotDiameterCM != nil, input.PotDiameterCM,
			input.HeightCM != nil, input.HeightCM,
			input.LoadUnit != nil, input.LoadUnit,
			input.AcceptComparison != nil, input.AcceptComparison,
			input.ComparisonNote != nil, input.ComparisonNote,
			input.InvoiceExcluded != nil, input.InvoiceExcluded, input.ExclusionReason, actor.CustomerID)
		if err != nil {
			return OrderDetail{}, fmt.Errorf("update procurement line: %w", err)
		}
	}
	if input.InvoiceLineID == nil && input.InvoiceExcluded != nil {
		if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
			return OrderDetail{}, fmt.Errorf("rebalance excluded procurement line: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_action_batches SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP
		WHERE procurement_order_id = $1 AND status = 'draft'
	`, orderID); err != nil {
		return OrderDetail{}, fmt.Errorf("cancel stale procurement batches: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_orders SET status = 'review', calculated_at = NULL,
			calculation_settings = NULL, calculation_version = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, orderID); err != nil {
		return OrderDetail{}, fmt.Errorf("invalidate procurement calculation: %w", err)
	}
	if err := audit(ctx, tx, actor, "procurement.line.update", "procurement_order_line", lineID, input); err != nil {
		return OrderDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderDetail{}, fmt.Errorf("commit procurement line update: %w", err)
	}
	return store.OrderDetail(ctx, orderID)
}

func (store *PostgresStore) UpdateOrderStatus(ctx context.Context, actor Actor, orderID int64, input OrderStatusUpdate) (OrderDetail, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return OrderDetail{}, fmt.Errorf("begin update procurement status: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM procurement_orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return OrderDetail{}, ErrNotFound
	} else if err != nil {
		return OrderDetail{}, fmt.Errorf("lock procurement order status: %w", err)
	}
	if input.ExpectedArrivalDate != nil {
		if current == "received" || current == "cancelled" {
			return OrderDetail{}, &UserFacingError{Message: "Дату поступления можно изменить в активной закупке"}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement_orders SET expected_arrival_date=NULLIF($2,'')::DATE, updated_at=CURRENT_TIMESTAMP WHERE id=$1
		`, orderID, *input.ExpectedArrivalDate); err != nil {
			return OrderDetail{}, fmt.Errorf("update procurement arrival date: %w", err)
		}
		if err := audit(ctx, tx, actor, "procurement.arrival_date.update", "procurement_order", orderID, input); err != nil {
			return OrderDetail{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderDetail{}, err
		}
		return store.OrderDetail(ctx, orderID)
	}
	restoring := input.Status == "review" && current == "cancelled"
	allowed := input.Status == "cancelled" && current != "received" && current != "cancelled" ||
		input.Status == "review" && (current == "ready_to_receive" || current == "cancelled") ||
		input.Status == "received" && current == "ready_to_receive"
	if !allowed {
		return OrderDetail{}, ErrInvalidInput
	}
	if input.Status == "review" || input.Status == "cancelled" {
		if err := guardSplitReceiptChanges(ctx, tx, orderID); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.Status == "received" {
		if err := checkReceivingComplete(ctx, tx, orderID, ""); err != nil {
			return OrderDetail{}, err
		}
	}
	if input.Status == "received" && !input.Force {
		prepared, err := canCompleteReceipt(ctx, tx, orderID)
		if err != nil {
			return OrderDetail{}, err
		}
		if !prepared {
			return OrderDetail{}, &UserFacingError{Message: "Сначала проведите поступление в СБИС и дождитесь проверки строк и количества в CRM либо используйте ручное завершение"}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement_orders SET status = $2,
			received_at = CASE WHEN $2 = 'received' THEN CURRENT_TIMESTAMP ELSE received_at END,
			cancelled_at = CASE WHEN $2 = 'cancelled' THEN CURRENT_TIMESTAMP WHEN $2 = 'review' THEN NULL ELSE cancelled_at END,
			notes = CASE WHEN $3 = '' THEN notes ELSE CONCAT_WS(E'\n', NULLIF(notes, ''), $3) END,
			updated_at = CURRENT_TIMESTAMP WHERE id = $1
	`, orderID, input.Status, input.Note); err != nil {
		return OrderDetail{}, fmt.Errorf("update procurement order status: %w", err)
	}
	if input.Status == "cancelled" {
		if err := releaseOrderAllocations(ctx, tx, orderID, "order_cancelled"); err != nil {
			return OrderDetail{}, err
		}
		_, _ = tx.Exec(ctx, `UPDATE procurement_action_batches SET status = 'cancelled', updated_at = CURRENT_TIMESTAMP WHERE procurement_order_id = $1 AND status = 'draft'`, orderID)
	}
	if input.Status == "received" {
		if err := finalizeProcurementReceipt(ctx, tx, orderID); err != nil {
			return OrderDetail{}, err
		}
	}
	if restoring {
		if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
			return OrderDetail{}, fmt.Errorf("restore procurement request allocations: %w", err)
		}
	}
	if input.Status == "review" {
		// Returning a procurement to review is also the operator escape hatch for
		// an external action that is already queued/processing. Invalidate the
		// worker lease before cancelling the batch so a stale finisher cannot
		// revive it after the user has corrected the procurement. Completed
		// external actions remain immutable history.
		if _, err := tx.Exec(ctx, `
			UPDATE procurement_action_items item SET
				status='skipped', error_message='Отменено: закупка возвращена на проверку',
				locked_until=NULL, lock_owner='', lock_token=lock_token+1, updated_at=CURRENT_TIMESTAMP
			FROM procurement_action_batches batch
			WHERE batch.id=item.batch_id AND batch.procurement_order_id=$1
				AND batch.status NOT IN ('completed','cancelled') AND item.status<>'completed'
		`, orderID); err != nil {
			return OrderDetail{}, fmt.Errorf("stop procurement actions before review: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement_action_batches SET status='cancelled',updated_at=CURRENT_TIMESTAMP
			WHERE procurement_order_id=$1 AND status NOT IN ('completed','cancelled')
		`, orderID); err != nil {
			return OrderDetail{}, fmt.Errorf("cancel procurement batches before review: %w", err)
		}
	}
	if err := audit(ctx, tx, actor, "procurement.order.status", "procurement_order", orderID, input); err != nil {
		return OrderDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderDetail{}, fmt.Errorf("commit procurement status: %w", err)
	}
	return store.OrderDetail(ctx, orderID)
}

// DeleteOrder permanently removes only an already-cancelled purchase. The
// source document is removed in the same transaction so its SHA-256 no longer
// blocks a deliberate re-import of the same PDF.
func (store *PostgresStore) DeleteOrder(ctx context.Context, actor Actor, orderID int64) error {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete procurement order: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM procurement_orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("lock procurement order for deletion: %w", err)
	}
	if status != "cancelled" {
		return ErrOrderNotCancelled
	}
	if err := audit(ctx, tx, actor, "procurement.order.delete", "procurement_order", orderID, map[string]any{"status": status}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM procurement_documents WHERE procurement_order_id = $1`, orderID); err != nil {
		return fmt.Errorf("delete procurement documents: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM procurement_orders WHERE id = $1`, orderID); err != nil {
		return fmt.Errorf("delete procurement order: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete procurement order: %w", err)
	}
	return nil
}

func (store *PostgresStore) CreateRequest(ctx context.Context, actor Actor, input RequestCreate) (Request, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return Request{}, fmt.Errorf("begin create procurement request: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var item Request
	err = tx.QueryRow(ctx, `
		INSERT INTO procurement_requests (kind,saby_id,canonical_variant_id,requested_name,quantity,notes,created_by,customer_order_id,source,due_date,assignee)
		SELECT $1,NULLIF($2,''),(SELECT variant_id FROM canonical_product_directory WHERE saby_id=$2 ORDER BY variant_id LIMIT 1),$3,$4,$5,$6,$7,$8,NULLIF($9,'')::DATE,$10
		WHERE $7::BIGINT IS NULL OR EXISTS(SELECT 1 FROM orders WHERE id=$7)
		RETURNING id,kind,COALESCE(saby_id,''),requested_name,quantity,status,notes,created_at,customer_order_id,source
	`, input.Kind, input.SabyID, input.RequestedName, input.Quantity, input.Notes, actor.CustomerID, input.CustomerOrderID, input.Source, input.DueDate, input.Assignee).Scan(
		&item.ID, &item.Kind, &item.SabyID, &item.RequestedName, &item.Quantity,
		&item.Status, &item.Notes, &item.CreatedAt, &item.CustomerOrderID, &item.Source,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		if uniqueViolation(err) {
			return Request{}, ErrInvalidInput
		}
		return Request{}, fmt.Errorf("insert procurement request: %w", err)
	}
	item.DueDate = input.DueDate
	item.Assignee = input.Assignee
	if err := audit(ctx, tx, actor, "procurement.request.create", "procurement_request", item.ID, item); err != nil {
		return Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, fmt.Errorf("commit procurement request: %w", err)
	}
	return item, nil
}

func (store *PostgresStore) UpdateRequest(ctx context.Context, actor Actor, requestID int64, input RequestUpdate) (Request, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return Request{}, fmt.Errorf("begin update procurement request: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var oldSaby string
	if err := tx.QueryRow(ctx, "SELECT COALESCE(saby_id,'') FROM procurement_requests WHERE id=$1 FOR UPDATE", requestID).Scan(&oldSaby); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Request{}, ErrNotFound
		}
		return Request{}, err
	}
	var allocated int
	if err := tx.QueryRow(ctx, "SELECT COALESCE(SUM(active_quantity),0)::INTEGER FROM procurement_request_allocations WHERE request_id=$1 AND status='active'", requestID).Scan(&allocated); err != nil {
		return Request{}, err
	}
	if allocated > 0 && (input.Quantity < allocated || input.SabyID != oldSaby) {
		return Request{}, &UserFacingError{Message: "Часть запроса уже распределена. Нельзя менять товар или уменьшать количество ниже распределённого."}
	}
	var item Request
	err = tx.QueryRow(ctx, `
		UPDATE procurement_requests SET saby_id = NULLIF($2, ''),
			canonical_variant_id=(SELECT variant_id FROM canonical_product_directory WHERE saby_id=$2 ORDER BY variant_id LIMIT 1), requested_name = $3,
			quantity = $4, status = $5, notes = $6, due_date=CASE WHEN $7::TEXT IS NULL THEN due_date ELSE NULLIF($7,'')::DATE END, assignee=COALESCE($8::TEXT,assignee), updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
		RETURNING id, kind, COALESCE(saby_id, ''), requested_name, quantity, status, notes, created_at,COALESCE(due_date::TEXT,''),assignee
	`, requestID, input.SabyID, input.RequestedName, input.Quantity, input.Status, input.Notes, input.DueDate, input.Assignee).Scan(
		&item.ID, &item.Kind, &item.SabyID, &item.RequestedName, &item.Quantity,
		&item.Status, &item.Notes, &item.CreatedAt, &item.DueDate, &item.Assignee,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("update procurement request: %w", err)
	}
	if input.Status == "cancelled" {
		if _, err := tx.Exec(ctx, `UPDATE procurement_request_allocations SET active_quantity=0,status='released',release_reason='request_cancelled',updated_at=CURRENT_TIMESTAMP WHERE request_id=$1 AND status='active'`, requestID); err != nil {
			return Request{}, fmt.Errorf("release cancelled request: %w", err)
		}
	}
	if input.Status == "fulfilled" {
		if _, err := tx.Exec(ctx, `UPDATE procurement_request_allocations SET status='fulfilled',updated_at=CURRENT_TIMESTAMP WHERE request_id=$1 AND status='active'`, requestID); err != nil {
			return Request{}, fmt.Errorf("fulfil request allocations: %w", err)
		}
	}
	if err := audit(ctx, tx, actor, "procurement.request.update", "procurement_request", requestID, item); err != nil {
		return Request{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Request{}, fmt.Errorf("commit procurement request update: %w", err)
	}
	return item, nil
}
