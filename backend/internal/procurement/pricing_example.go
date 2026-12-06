package procurement

import (
	"context"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
)

type PricingVersion struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
}
type PricingExample struct {
	Before  PlanPreviewLine  `json:"before"`
	After   PlanPreviewLine  `json:"after"`
	History []PricingVersion `json:"history"`
}

type UnitPriceInput struct {
	Mode       string          `json:"mode"`
	MarkupRate *float64        `json:"markupRate,omitempty"`
	CostRUB    float64         `json:"costRub"`
	RetailRUB  float64         `json:"retailRub"`
	Package    *PricingPackage `json:"package,omitempty"`
}

type UnitPricePreview struct {
	RetailRUB float64                 `json:"retailRub"`
	Quotes    map[string]ChannelQuote `json:"quotes"`
}

func (service *Service) PreviewUnitPrice(ctx context.Context, input UnitPriceInput) (UnitPricePreview, error) {
	if err := validateUnitPriceInput(input); err != nil {
		return UnitPricePreview{}, err
	}
	return service.store.PreviewUnitPrice(ctx, input)
}

func (store *PostgresStore) PreviewUnitPrice(ctx context.Context, input UnitPriceInput) (UnitPricePreview, error) {
	settings, err := store.loadSettings(ctx)
	if err != nil {
		return UnitPricePreview{}, err
	}
	return previewUnitPrice(settings, input)
}

// The editor, periodic reconciliation and pre-send guard share one target.
func EditorRetailMarketplacePrice(ctx context.Context, db pricingReader, variantID int64, channel string, retailMinor int64) (int64, int64, bool, error) {
	return EditorRetailPriceWithPackage(ctx, db, variantID, channel, retailMinor, nil)
}
func EditorRetailPriceWithPackage(ctx context.Context, db pricingReader, variantID int64, channel string, retailMinor int64, patch map[string]any) (int64, int64, bool, error) {
	settings, err := loadPricingSettings(ctx, db)
	if err != nil {
		return 0, 0, false, err
	}
	var box PricingPackage
	if err = db.QueryRow(ctx, `WITH active AS (SELECT CASE WHEN (SELECT value FROM settings WHERE key='cdek.packaging_season')='winter' THEN 'package_winter_' ELSE 'package_' END prefix),
 dimensions AS (SELECT suffix,CASE WHEN $2::jsonb ? (prefix||suffix) THEN NULLIF($2::jsonb->>(prefix||suffix),'')::numeric ELSE variant_numeric_attribute($1,prefix||suffix) END val FROM active CROSS JOIN unnest(ARRAY['length_cm','width_cm','height_cm']) suffix)
 SELECT COALESCE(max(val) FILTER(WHERE suffix='length_cm'),0)::float8,COALESCE(max(val) FILTER(WHERE suffix='width_cm'),0)::float8,COALESCE(max(val) FILTER(WHERE suffix='height_cm'),0)::float8 FROM dimensions`, variantID, patch).Scan(&box.LengthCM, &box.WidthCM, &box.HeightCM); err != nil {
		return 0, 0, false, err
	}
	if !box.valid() || retailMinor <= 0 {
		return 0, 0, false, nil
	}
	// Reuse the approved procurement quote while its site price, formula
	// version and parcel still apply. Reversing a rounded retail price can
	// produce a different target, and procurement sends no strike price.
	if settings.Economics.Unified != nil && settings.Economics.Unified.Enabled {
		var amount int64
		err := db.QueryRow(ctx, `WITH latest AS (
			SELECT b.calculation_version, b.calculated_at, b.procurement_order_id,
				l.channel_quotes, l.proposed_retail_rub, i.new_value
			FROM procurement_order_lines l
			JOIN procurement_action_items i ON i.procurement_order_line_id=l.id
			JOIN procurement_action_batches b ON b.id=i.batch_id
			WHERE l.canonical_variant_id=$1 AND i.channel='site' AND i.status='completed'
				AND b.approved_at IS NOT NULL AND b.status<>'cancelled'
			ORDER BY b.approved_at DESC,b.id DESC LIMIT 1
		)
		SELECT (q->>'priceRub')::bigint FROM latest s
		JOIN procurement_orders o ON o.id=s.procurement_order_id
		CROSS JOIN LATERAL (SELECT s.channel_quotes->$2::text AS q) quote
		WHERE s.calculation_version=$3 AND o.calculation_version=s.calculation_version AND o.calculated_at=s.calculated_at
			AND s.new_value*100=$4 AND s.proposed_retail_rub=s.new_value
			AND (s.channel_quotes#>>'{site,priceRub}')::numeric=s.new_value
			AND q->>'model'='unified' AND (q->>'priceRub')::bigint>0
			AND (q#>>'{package,lengthCm}')::numeric=$5 AND (q#>>'{package,widthCm}')::numeric=$6
			AND (q#>>'{package,heightCm}')::numeric=$7`,
			variantID, channel, settings.Version, retailMinor, box.LengthCM, box.WidthCM, box.HeightCM).Scan(&amount)
		if err == nil {
			return amount * 100, 0, true, nil
		}
		if err != pgx.ErrNoRows {
			return 0, 0, false, err
		}
	}
	preview, err := previewUnitPrice(settings, UnitPriceInput{Mode: "retail", RetailRUB: float64(retailMinor) / 100, Package: &box})
	if err != nil {
		return 0, 0, false, err
	}
	quote := preview.Quotes[channel]
	if quote.PriceRUB == nil || len(quote.Missing) != 0 {
		return 0, 0, false, nil
	}
	return *quote.PriceRUB * 100, CompareAtPrice(*quote.PriceRUB, settings.MarketplaceStrikeMarkup) * 100, true, nil
}

func validateUnitPriceInput(input UnitPriceInput) error {
	if input.Mode != "cost" && input.Mode != "retail" {
		return ErrInvalidInput
	}
	if !finiteNonnegative(input.CostRUB) || input.CostRUB > 1e9 || !finiteNonnegative(input.RetailRUB) || input.RetailRUB > 1e9 {
		return ErrInvalidInput
	}
	if input.Mode == "retail" {
		if input.RetailRUB <= 0 {
			return ErrInvalidInput
		}
	} else if input.CostRUB <= 0 {
		return ErrInvalidInput
	}
	if input.MarkupRate != nil && (!finiteNonnegative(*input.MarkupRate) || *input.MarkupRate > 10) {
		return ErrInvalidInput
	}
	if input.Package != nil && !input.Package.valid() {
		return ErrInvalidInput
	}
	return nil
}

// Pure preview: never persists prices or modifies the shared pricing settings.
func previewUnitPrice(settings PricingSettings, input UnitPriceInput) (UnitPricePreview, error) {
	if err := validateUnitPriceInput(input); err != nil {
		return UnitPricePreview{}, err
	}
	unified := settings.Economics.Unified != nil && settings.Economics.Unified.Enabled
	if input.Mode == "retail" {
		// Cost cancels when equating the net receipts of site and marketplace sales.
		// Use the shared parcel tariffs, without estimating an unknown purchase cost.
		quotes := map[string]ChannelQuote{}
		if unified {
			quotes = unifiedChannelQuotesTarget(settings, 1, input.Package, 0)
		}
		site := settings.Economics.Channels["site"]
		if len(site.missing()) != 0 || !validateChannelCosts(site, settings.TaxRate) {
			return UnitPricePreview{}, ErrInvalidInput
		}
		net := contributionDecimal(input.RetailRUB, 0, settings.TaxRate, site)
		for _, ch := range []string{"wb", "ozon"} {
			q := quotes[ch]
			if unified && len(q.Missing) != 0 {
				continue
			}
			costs := settings.Economics.Channels[ch]
			if unified {
				costs = *q.Costs
			}
			q = ChannelQuote{Costs: &costs, Package: input.Package, Notes: q.Notes, Missing: costs.missing()}
			if !validateChannelCosts(costs, settings.TaxRate) {
				q.Missing = append(q.Missing, "проверьте расходы продажи")
			}
			if len(q.Missing) == 0 {
				priceExact := new(big.Rat).Quo(new(big.Rat).Add(net, decimalSum(*costs.PackagingRUB, *costs.LogisticsRUB, *costs.LossRUB)), retainedDecimal(settings.TaxRate, costs))
				price := decimalFloat(priceExact)
				if price <= 0 || price > 1e12 {
					q.Missing = []string{"проверьте цену магазина и расходы продажи"}
				} else {
					p := decimalCeil(priceExact)
					q.PriceRUB = &p
				}
			}
			quotes[ch] = q
		}
		delete(quotes, "site")
		return UnitPricePreview{RetailRUB: input.RetailRUB, Quotes: quotes}, nil
	}
	markup := settings.RetailMarkupMultiplier - 1
	if unified {
		markup = settings.Economics.Unified.MarkupRate
	}
	if input.MarkupRate != nil {
		markup = *input.MarkupRate
	}
	retailInput := decimalProduct(input.CostRUB, decimalFloat(decimalSum(1, markup)))
	retail := roundRetail(retailInput, settings.RoundPrices)
	if unified {
		quotes := unifiedChannelQuotesTarget(settings, input.CostRUB, input.Package, markup)
		if quotes["site"].PriceRUB != nil {
			retail = *quotes["site"].PriceRUB
		}
		return UnitPricePreview{RetailRUB: float64(retail), Quotes: quotes}, nil
	}
	return UnitPricePreview{RetailRUB: float64(retail), Quotes: calculateChannelQuotes(settings, input.CostRUB, retail, nil)}, nil
}

// Use the production pricing calculation for both sides; this endpoint only reads.
func (service *Service) PricingExample(ctx context.Context, input PricingSettings) (PricingExample, error) {
	var err error
	input, err = validatePricingSettings(input)
	if err != nil {
		return PricingExample{}, err
	}
	return service.store.PricingExample(ctx, input)
}
func (store *PostgresStore) PricingExample(ctx context.Context, input PricingSettings) (PricingExample, error) {
	current, err := store.loadSettings(ctx)
	if err != nil {
		return PricingExample{}, err
	}
	pot, height := 14.0, 40.0
	example := PlanCreate{Costs: &CalculationInput{ExchangeRate: 120, DeliveryToMoscowRUB: 1200}, Items: []PlanItem{{RawName: "Пример", Quantity: 12, ExpectedUnitPrice: 4.85, PotDiameterCM: &pot, HeightCM: &height, LoadUnit: "shelf"}}}
	_, before, err := calculatePlan(current, KindInternational, example)
	if err != nil {
		return PricingExample{}, err
	}
	_, after, err := calculatePlan(input, KindInternational, example)
	if err != nil {
		return PricingExample{}, err
	}
	versions := []PricingVersion{}
	rows, err := store.pool.Query(ctx, `SELECT COALESCE((after_data->>'version')::INTEGER,0),created_at FROM admin_audit_log WHERE entity_type='procurement_settings' AND action='procurement.settings.update' ORDER BY created_at DESC LIMIT 10`)
	if err != nil {
		return PricingExample{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var v PricingVersion
		if err := rows.Scan(&v.Version, &v.At); err != nil {
			return PricingExample{}, err
		}
		versions = append(versions, v)
	}
	return PricingExample{Before: before.Lines[0], After: after.Lines[0], History: versions}, rows.Err()
}
