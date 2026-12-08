package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

// CartProducts resolves exact SKUs, including non-default variants. Archived
// or unpublished rows are returned with Available=false so the cart can tell
// the customer what changed instead of silently pretending that it is empty.
func (repository *PostgresRepository) CartProducts(ctx context.Context, skus []string) ([]CartProduct, error) {
	if len(skus) == 0 {
		return []CartProduct{}, nil
	}
	rows, err := repository.pool.Query(ctx, `
		SELECT product.product_code::TEXT, variant.sku, product.name, variant.label,
			variant.base_price_minor,
			COALESCE((
				SELECT COALESCE(mirror.card_url, mirror.large_url, media.object_key)
				FROM product_media media
				LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
				WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id=product.id AND (media.variant_id=variant.id OR (media.variant_id IS NULL AND (media.is_primary<>0 OR NOT variant.site_gallery_explicit)))
				ORDER BY (media.variant_id IS NULL AND media.is_primary<>0) DESC, (media.variant_id=variant.id) DESC NULLS LAST, media.is_primary DESC, media.sort_order, media.id
				LIMIT 1
			), '/assets/product-photo-pending-graphite-v1.svg'),
			COALESCE((
				SELECT SUM(GREATEST(item.available_qty-item.reserved_qty,0))
				FROM order_sale_inventory item
				JOIN warehouses warehouse ON warehouse.id=item.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
				JOIN saby_nomenclature source ON source.saby_id=variant.saby_id AND source.missing_since IS NULL
				WHERE item.variant_id=variant.id AND 'stock'=ANY(product.saby_fields)
					AND item.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'
			),0)::INTEGER,
			(product.status='published' AND variant.is_active=1 AND variant.archived_at IS NULL
                AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id))
		FROM product_variants variant
		JOIN products product ON product.id=variant.product_id
		WHERE variant.sku=ANY($1)
		UNION ALL
		SELECT cart_key, cart_key, product_name, CONCAT_WS(' · ',NULLIF(label,''),article), discounted_price_minor, image, 1, TRUE
		FROM available_discount_plants
		WHERE cart_key=ANY($1)
		ORDER BY 1, 2
	`, skus)
	if err != nil {
		return nil, fmt.Errorf("query cart products: %w", err)
	}
	defer rows.Close()
	products := make([]CartProduct, 0, len(skus))
	for rows.Next() {
		var product CartProduct
		var priceMinor int64
		if err := rows.Scan(&product.ID, &product.SKU, &product.Name, &product.VariantLabel,
			&priceMinor, &product.Image, &product.Stock, &product.Available); err != nil {
			return nil, fmt.Errorf("scan cart product: %w", err)
		}
		product.Price = float64(priceMinor) / 100
		products = append(products, product)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read cart products: %w", err)
	}
	return products, nil
}

// DetailBySlug keeps the old method name only to avoid widening the repository
// interface during this release. The argument is now the numeric Ficusin
// product code; old name/Saby slugs are removed by migration 055.
func (repository *PostgresRepository) DetailBySlug(ctx context.Context, code string) (ProductDetail, error) {
	resolvedCode, err := repository.resolveLegacyCode(ctx, code)
	if err != nil {
		return ProductDetail{}, err
	}
	code = resolvedCode
	var detail ProductDetail
	var productID int64
	err = repository.pool.QueryRow(ctx, `
		SELECT id, product_code::TEXT, name, latin_name, short_description, description, care_instructions,
			catalog_section, COALESCE(plant_kind, ''), COALESCE(light_level, ''),
			COALESCE(watering, ''), COALESCE(height_class, ''), COALESCE(care_level, ''),
			COALESCE(placement, ''), COALESCE(pet_safety, ''), COALESCE(growth_habit, ''), category_id,
			plant_passport, important_warnings,
			COALESCE((SELECT AVG(rating)::float8 FROM product_reviews WHERE product_id = products.id AND status = 'published'), 0),
			(SELECT COUNT(*) FROM product_reviews WHERE product_id = products.id AND status = 'published')
		FROM products WHERE product_code::TEXT = $1 AND status = 'published' LIMIT 1
	`, code).Scan(&productID, &detail.ID, &detail.Name, &detail.Latin,
		&detail.ShortDescription, &detail.Description, &detail.CareInstructions,
		&detail.CatalogSection, &detail.PlantKind, &detail.LightLevel,
		&detail.Watering, &detail.HeightClass, &detail.CareLevel,
		&detail.Placement, &detail.PetSafety, &detail.GrowthHabit, &detail.CategoryID,
		&detail.Passport, &detail.ImportantWarnings, &detail.Rating, &detail.ReviewsCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProductDetail{}, ErrNotFound
	}
	if err != nil {
		return ProductDetail{}, fmt.Errorf("query product detail: %w", err)
	}

	mediaRows, err := repository.pool.Query(ctx, `
		SELECT COALESCE(mirror.large_url, media.object_key), media.is_primary<>0
		FROM product_media media
		LEFT JOIN media_mirror mirror ON mirror.source_url = media.object_key
		WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id = $1 AND media.variant_id IS NULL
      AND (media.is_primary<>0 OR NOT EXISTS (SELECT 1 FROM product_variants v WHERE v.product_id=$1 AND v.site_gallery_explicit)
           OR EXISTS (SELECT 1 FROM product_variants v WHERE v.product_id=$1 AND NOT v.site_gallery_explicit AND v.is_active=1 AND v.archived_at IS NULL
                      AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)))
		ORDER BY media.is_primary DESC, media.sort_order, media.id
	`, productID)
	if err != nil {
		return ProductDetail{}, fmt.Errorf("query product media: %w", err)
	}
	detail.Images = []string{}
	for mediaRows.Next() {
		var image string
		var primary bool
		if err := mediaRows.Scan(&image, &primary); err != nil {
			mediaRows.Close()
			return ProductDetail{}, err
		}
		if primary && detail.Cover == "" {
			detail.Cover = image
		}
		detail.Images = append(detail.Images, image)
	}
	if err := mediaRows.Err(); err != nil {
		mediaRows.Close()
		return ProductDetail{}, fmt.Errorf("read product media: %w", err)
	}
	mediaRows.Close()
	// During the transition existing photos can still be attached without a
	// variant marker. If the common gallery is empty, include all product media.
	if len(detail.Images) == 0 {
		rows, mediaErr := repository.pool.Query(ctx, `
			SELECT COALESCE(mirror.large_url, media.object_key)
			FROM product_media media
			LEFT JOIN media_mirror mirror ON mirror.source_url = media.object_key
			WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id = $1 AND media.variant_id IS NOT NULL
            AND EXISTS (SELECT 1 FROM product_variants v WHERE v.id=media.variant_id AND v.is_active=1 AND v.archived_at IS NULL
                        AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id))
			ORDER BY media.sort_order, media.id
		`, productID)
		if mediaErr == nil {
			for rows.Next() {
				var image string
				if rows.Scan(&image) == nil {
					detail.Images = append(detail.Images, image)
				}
			}
			rows.Close()
		}
	}
	if len(detail.Images) == 0 {
		detail.Images = append(detail.Images, "/assets/product-photo-pending-graphite-v1.svg")
	}

	variantRows, err := repository.pool.Query(ctx, `
		SELECT pv.id, pv.sku, pv.label, pv.base_price_minor,
			COALESCE((SELECT SUM(GREATEST(i.available_qty-i.reserved_qty,0)) FROM order_sale_inventory i
				JOIN warehouses warehouse ON warehouse.id=i.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
				JOIN saby_nomenclature source ON source.saby_id=pv.saby_id AND source.missing_since IS NULL
				WHERE i.variant_id=pv.id AND 'stock'=ANY(product.saby_fields)
					AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)::INTEGER,
			variant_numeric_attribute(pv.id, 'height_cm')::INTEGER,
			variant_numeric_attribute(pv.id, 'pot_diameter_cm')::INTEGER, pv.wholesale_min_qty,
			COALESCE((SELECT jsonb_agg(COALESCE(mirror.large_url,media.object_key) ORDER BY media.sort_order,media.id)
				FROM product_media media LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
				WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.variant_id=pv.id),CASE WHEN pv.site_gallery_explicit THEN '["/assets/product-photo-pending-graphite-v1.svg"]'::jsonb ELSE '[]'::jsonb END),
			COALESCE((
				WITH RECURSIVE ancestors AS (
					SELECT id,parent_id,0 depth FROM categories WHERE id=$2
					UNION ALL SELECT c.id,c.parent_id,a.depth+1 FROM categories c JOIN ancestors a ON a.parent_id=c.id
				), effective AS (
					SELECT DISTINCT ON (d.id) d.id,d.code,d.name,d.unit,d.audience,d.value_scope,
						ca.is_badge,ca.is_filterable,ca.show_in_summary,ca.summary_position,
						ca.show_in_characteristics,ca.is_excluded,ca.sort_order,a.depth
					FROM ancestors a JOIN category_attributes ca ON ca.category_id=a.id
					JOIN attribute_definitions d ON d.id=ca.attribute_id AND d.is_active
					ORDER BY d.id,a.depth
				)
				SELECT jsonb_agg(jsonb_build_object(
					'code',e.code,'name',e.name,'unit',e.unit,'value',v.value,
					'options',COALESCE((SELECT jsonb_agg(o.code ORDER BY o.sort_order,o.id) FROM attribute_options o WHERE o.attribute_id=e.id AND o.is_active),'[]'::jsonb),
					'optionLabels',COALESCE((SELECT jsonb_object_agg(o.code,o.label) FROM attribute_options o WHERE o.attribute_id=e.id AND o.is_active),'{}'::jsonb),
					'badge',e.is_badge,'filterable',e.is_filterable,
					'summaryPosition',e.summary_position,
					'showInCharacteristics',e.show_in_characteristics
				) ORDER BY e.sort_order,e.code)
				FROM effective e
				JOIN LATERAL (
                    SELECT av.value FROM variant_attribute_values av WHERE e.value_scope='variant' AND av.attribute_id=e.id AND av.variant_id=pv.id
                    UNION ALL SELECT pv.content_overrides->'attributes'->e.code WHERE e.value_scope='product' AND (pv.content_overrides->'attributes') ? e.code
                ) v ON TRUE
                WHERE e.audience='customer'  AND NOT e.is_excluded
				  AND (e.show_in_summary OR e.show_in_characteristics OR e.is_badge OR e.is_filterable)
			), '[]'::jsonb), arrival.variant_id IS NOT NULL, COALESCE(arrival.arrival_date::TEXT,''), COALESCE((SELECT jsonb_object_agg(k,val) FROM jsonb_each(pv.content_overrides) AS override(k,val)
             WHERE k IN ('name','latinName','description','shortDescription','careInstructions','passport','importantWarnings','plantKind','lightLevel','watering','heightClass','careLevel','placement','petSafety','growthHabit')), '{}'::jsonb)
		FROM product_variants pv
		JOIN products product ON product.id=pv.product_id
		LEFT JOIN procurement_catalog_arrivals arrival ON arrival.variant_id=pv.id
		WHERE pv.product_id = $1 AND pv.is_active = 1 AND pv.archived_at IS NULL
          AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=pv.id)
		ORDER BY pv.id
	`, productID, detail.CategoryID)
	if err != nil {
		return ProductDetail{}, fmt.Errorf("query product variants: %w", err)
	}
	detail.Variants = []Variant{}
	for variantRows.Next() {
		var variant Variant
		var priceMinor int64
		var attributes, images []byte
		if err := variantRows.Scan(&variant.ID, &variant.SKU, &variant.Label, &priceMinor,
			&variant.Stock, &variant.HeightCM, &variant.PotDiameterCM,
			&variant.WholesaleMinQty, &images, &attributes, &variant.HasIncomingStock, &variant.ExpectedArrivalDate, &variant.ContentOverrides); err != nil {
			variantRows.Close()
			return ProductDetail{}, err
		}
		variant.Price = float64(priceMinor) / 100
		if variant.Stock > 0 {
			variant.HasIncomingStock = false
			variant.ExpectedArrivalDate = ""
		}
		if err := json.Unmarshal(images, &variant.Images); err != nil {
			variantRows.Close()
			return ProductDetail{}, fmt.Errorf("decode variant images: %w", err)
		}
		if err := json.Unmarshal(attributes, &variant.Attributes); err != nil {
			variantRows.Close()
			return ProductDetail{}, fmt.Errorf("decode variant attributes: %w", err)
		}
		for index := range variant.Attributes {
			localizeAttributeValue(&variant.Attributes[index])
		}
		detail.Variants = append(detail.Variants, variant)
	}
	if err := variantRows.Err(); err != nil {
		variantRows.Close()
		return ProductDetail{}, fmt.Errorf("read product variants: %w", err)
	}
	variantRows.Close()

	attributeRows, err := repository.pool.Query(ctx, `
		WITH RECURSIVE ancestors AS (
			SELECT id,parent_id,0 depth FROM categories WHERE id=$2
			UNION ALL SELECT c.id,c.parent_id,a.depth+1 FROM categories c JOIN ancestors a ON a.parent_id=c.id
		), effective AS (
			SELECT DISTINCT ON (d.id) d.id,d.code,d.name,d.unit,d.data_type,d.audience,d.value_scope,
				ca.is_badge,ca.is_filterable,ca.show_in_summary,ca.summary_position,
				ca.show_in_characteristics,ca.is_excluded,ca.sort_order,a.depth
			FROM ancestors a JOIN category_attributes ca ON ca.category_id=a.id
			JOIN attribute_definitions d ON d.id=ca.attribute_id AND d.is_active
			ORDER BY d.id,a.depth
		)
		SELECT e.code,e.name,e.unit,v.value,e.data_type,
			COALESCE((SELECT ARRAY_AGG(o.code ORDER BY o.sort_order,o.id) FROM attribute_options o WHERE o.attribute_id=e.id AND o.is_active),ARRAY[]::TEXT[]),
			COALESCE((SELECT jsonb_object_agg(o.code,o.label) FROM attribute_options o WHERE o.attribute_id=e.id AND o.is_active),'{}'::jsonb),
			e.is_badge,e.is_filterable,
			e.summary_position,e.show_in_characteristics
		FROM effective e
		JOIN product_attribute_values v ON v.attribute_id=e.id AND v.product_id=$1
		WHERE e.audience='customer' AND e.value_scope='product' AND NOT e.is_excluded
		  AND (e.show_in_summary OR e.show_in_characteristics OR e.is_badge OR e.is_filterable)
		ORDER BY e.sort_order,e.code
	`, productID, detail.CategoryID)
	if err != nil {
		return ProductDetail{}, fmt.Errorf("query product attributes: %w", err)
	}
	detail.Attributes = []ProductAttribute{}
	for attributeRows.Next() {
		var item ProductAttribute
		var optionLabels []byte
		if err := attributeRows.Scan(&item.Code, &item.Name, &item.Unit, &item.Value, &item.DataType, &item.Options, &optionLabels, &item.Badge,
			&item.Filterable, &item.SummaryPosition, &item.ShowInCharacteristics); err != nil {
			attributeRows.Close()
			return ProductDetail{}, err
		}
		if err := json.Unmarshal(optionLabels, &item.OptionLabels); err != nil {
			attributeRows.Close()
			return ProductDetail{}, fmt.Errorf("decode product attribute labels: %w", err)
		}
		localizeAttributeValue(&item)
		detail.Attributes = append(detail.Attributes, item)
	}
	if err := attributeRows.Err(); err != nil {
		attributeRows.Close()
		return ProductDetail{}, fmt.Errorf("read product attributes: %w", err)
	}
	attributeRows.Close()

	reviewRows, err := repository.pool.Query(ctx, `
		SELECT r.id, r.rating, r.body, COALESCE(NULLIF(c.full_name, ''), 'Покупатель'),
			to_char(r.created_at, 'YYYY-MM-DD'), true,
			COALESCE(jsonb_agg(jsonb_build_object(
				'url','/api/v1/review-photos/' || photo.id,
				'contentType',photo.content_type
			) ORDER BY photo.sort_order,photo.id) FILTER (WHERE photo.id IS NOT NULL),'[]'::jsonb)
		FROM product_reviews r
		JOIN customers c ON c.id = r.customer_id
		LEFT JOIN product_review_photos photo ON photo.review_id=r.id
		WHERE r.product_id = $1 AND r.status = 'published'
		GROUP BY r.id,c.id ORDER BY r.created_at DESC LIMIT 30`, productID)
	if err != nil {
		return ProductDetail{}, fmt.Errorf("query reviews: %w", err)
	}
	detail.Reviews = []Review{}
	for reviewRows.Next() {
		var review Review
		var media []byte
		if err := reviewRows.Scan(&review.ID, &review.Rating, &review.Text, &review.Author, &review.Date, &review.VerifiedPurchase, &media); err != nil {
			reviewRows.Close()
			return ProductDetail{}, err
		}
		if err := json.Unmarshal(media, &review.Media); err != nil {
			reviewRows.Close()
			return ProductDetail{}, fmt.Errorf("decode review media: %w", err)
		}
		for _, item := range review.Media {
			if strings.HasPrefix(item.ContentType, "image/") {
				review.Photos = append(review.Photos, item.URL)
			}
		}
		detail.Reviews = append(detail.Reviews, review)
	}
	reviewRows.Close()

	detail.Recommendations, err = repository.listRecommendations(ctx, productID, detail)
	if err != nil {
		return ProductDetail{}, err
	}
	return detail, nil
}

// resolveLegacyCode preserves old product URLs. Explicit aliases also cover
// numeric codes of published cards consolidated into a surviving product.
// Unmapped Saby identifiers resolve only when they identify one product.
func (repository *PostgresRepository) resolveLegacyCode(ctx context.Context, code string) (string, error) {
	const prefix = "saby-"
	var resolved string
	err := repository.pool.QueryRow(ctx, `
		SELECT product.product_code::TEXT
		FROM product_url_aliases alias
		JOIN products product ON product.id=alias.product_id
		WHERE alias.alias=LOWER(BTRIM($1))
	`, code).Scan(&resolved)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("resolve product URL alias: %w", err)
	}
	if !strings.HasPrefix(strings.ToLower(code), prefix) {
		return code, nil
	}
	externalID := strings.TrimSpace(code[len(prefix):])
	if externalID == "" {
		return code, nil
	}
	err = repository.pool.QueryRow(ctx, `
		SELECT MIN(product_code)
		FROM (
			SELECT DISTINCT product.product_code::TEXT AS product_code
			FROM product_external_ids external
			JOIN products product ON product.id=external.product_id
			WHERE external.provider='saby'
				AND LOWER(BTRIM(external.external_id))=LOWER($1)
				AND product.status='published'
		) candidates
		HAVING COUNT(*)=1
	`, externalID).Scan(&resolved)
	if errors.Is(err, pgx.ErrNoRows) {
		return code, nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve legacy product code: %w", err)
	}
	return resolved, nil
}

const recommendationsQuery = `
	SELECT product.product_code::TEXT, chosen.sku, product.name, product.latin_name,
		COALESCE(category.name,'Без категории'), chosen.base_price_minor,
		COALESCE((
			SELECT COALESCE(mirror.card_url,media.object_key)
			FROM product_media media LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
			WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id=product.id AND (media.variant_id=chosen.id OR (media.variant_id IS NULL AND (media.is_primary<>0 OR NOT chosen.site_gallery_explicit)))
			ORDER BY (media.variant_id IS NULL AND media.is_primary<>0) DESC, (media.variant_id=chosen.id) DESC NULLS LAST,media.is_primary DESC,media.sort_order,media.id LIMIT 1
		),'/assets/product-photo-pending-graphite-v1.svg'),
		chosen.label, chosen.stock, product.catalog_section,
		COALESCE(product.plant_kind,''),COALESCE(product.light_level,''),COALESCE(product.watering,''),
		COALESCE(product.height_class,''),COALESCE(product.care_level,''),COALESCE(product.placement,''),
		COALESCE(product.pet_safety,''),COALESCE(product.growth_habit,''),product.category_id
	FROM products product
	JOIN LATERAL (
		SELECT variant.id,variant.sku,variant.label,variant.base_price_minor,variant.site_gallery_explicit,
			COALESCE((SELECT SUM(GREATEST(inventory.available_qty-inventory.reserved_qty,0))
				FROM order_sale_inventory inventory
				JOIN warehouses warehouse ON warehouse.id=inventory.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
				JOIN saby_nomenclature source ON source.saby_id=variant.saby_id AND source.missing_since IS NULL
				WHERE inventory.variant_id=variant.id AND 'stock'=ANY(product.saby_fields)
					AND inventory.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)::INTEGER AS stock
		FROM product_variants variant
		WHERE variant.product_id=product.id AND variant.is_active=1 AND variant.archived_at IS NULL
          AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id)
		ORDER BY (COALESCE((SELECT SUM(GREATEST(inventory.available_qty-inventory.reserved_qty,0))
			FROM order_sale_inventory inventory
			JOIN warehouses warehouse ON warehouse.id=inventory.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
			JOIN saby_nomenclature source ON source.saby_id=variant.saby_id AND source.missing_since IS NULL
			WHERE inventory.variant_id=variant.id AND 'stock'=ANY(product.saby_fields)
				AND inventory.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)>0) DESC,variant.id LIMIT 1
	) chosen ON TRUE
	LEFT JOIN categories category ON category.id=product.category_id
	WHERE product.status='published' AND product.id<>$1
	ORDER BY (
		CASE WHEN product.category_id=$2 THEN 8 ELSE 0 END +
		CASE WHEN product.catalog_section=$3 THEN 6 ELSE 0 END +
		CASE WHEN $4<>'' AND product.plant_kind=$4 THEN 4 ELSE 0 END +
		CASE WHEN $5<>'' AND product.light_level=$5 THEN 2 ELSE 0 END +
		CASE WHEN $6<>'' AND product.watering=$6 THEN 2 ELSE 0 END +
		CASE WHEN $7<>'' AND product.height_class=$7 THEN 2 ELSE 0 END +
		CASE WHEN $8<>'' AND product.care_level=$8 THEN 2 ELSE 0 END +
		CASE WHEN $9<>'' AND product.placement=$9 THEN 2 ELSE 0 END +
		CASE WHEN $10<>'' AND product.pet_safety=$10 THEN 2 ELSE 0 END +
		CASE WHEN $11<>'' AND product.growth_habit=$11 THEN 2 ELSE 0 END
	) DESC, chosen.stock>0 DESC, product.is_featured DESC, product.name
	LIMIT 8
`

func (repository *PostgresRepository) listRecommendations(ctx context.Context, productID int64, detail ProductDetail) ([]Product, error) {
	rows, err := repository.pool.Query(ctx, recommendationsQuery, productID, detail.CategoryID,
		detail.CatalogSection, detail.PlantKind, detail.LightLevel, detail.Watering,
		detail.HeightClass, detail.CareLevel, detail.Placement, detail.PetSafety, detail.GrowthHabit)
	if err != nil {
		return nil, fmt.Errorf("query product recommendations: %w", err)
	}
	defer rows.Close()
	result := make([]Product, 0, 8)
	for rows.Next() {
		var product Product
		var priceMinor int64
		if err := rows.Scan(&product.ID, &product.SKU, &product.Name, &product.Latin, &product.Category, &priceMinor,
			&product.Image, &product.Size, &product.Stock, &product.CatalogSection, &product.PlantKind, &product.LightLevel,
			&product.Watering, &product.HeightClass, &product.CareLevel, &product.Placement, &product.PetSafety, &product.GrowthHabit,
			&product.CategoryID); err != nil {
			return nil, fmt.Errorf("scan product recommendation: %w", err)
		}
		product.Price = float64(priceMinor) / 100
		product.Light = "Уточните у консультанта"
		product.Collections = []string{}
		product.FilterAttributes = []ProductAttribute{}
		result = append(result, product)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read product recommendations: %w", err)
	}
	return result, nil
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (repository *PostgresRepository) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := repository.pool.Query(ctx, `
		WITH RECURSIVE occupied(id) AS (
			SELECT DISTINCT product.category_id
			FROM products product
			WHERE product.status='published' AND product.category_id IS NOT NULL
			  AND EXISTS(SELECT 1 FROM product_variants variant
			    WHERE variant.product_id=product.id AND variant.is_active=1
			      AND variant.archived_at IS NULL AND variant.base_price_minor>0
                AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id))
			UNION
			SELECT category.parent_id FROM categories category
			JOIN occupied ON occupied.id=category.id
			WHERE category.parent_id IS NOT NULL
		)
		SELECT category.id,category.parent_id,category.name,category.slug,category.sort_order,category.icon
		FROM categories category
		WHERE category.active=1 AND category.id IN (SELECT id FROM occupied)
		ORDER BY category.sort_order,category.name
	`)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	defer rows.Close()
	result := make([]Category, 0)
	for rows.Next() {
		var item Category
		if err := rows.Scan(&item.ID, &item.ParentID, &item.Name, &item.Slug, &item.SortOrder, &item.Icon); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

const catalogListQuery = `
	WITH requested_collection AS (
		SELECT * FROM collections WHERE slug=$1 AND is_active=1
	), popularity AS (
		SELECT variant.product_id, SUM(oi.quantity * CASE
			WHEN o.created_at >= CURRENT_TIMESTAMP - INTERVAL '30 days' THEN 1.0
			WHEN o.created_at >= CURRENT_TIMESTAMP - INTERVAL '90 days' THEN 0.5
			WHEN o.created_at >= CURRENT_TIMESTAMP - INTERVAL '365 days' THEN 0.2
			ELSE 0.05 END)::DOUBLE PRECISION AS score
		FROM order_items oi
		JOIN product_variants variant ON variant.id=oi.variant_id
		JOIN orders o ON o.id=oi.order_id
		WHERE o.status <> 'cancelled' AND (o.status = 'completed' OR o.payment_status = 'paid')
		GROUP BY variant.product_id
	), default_variants AS (
		SELECT product.id AS product_id, chosen.id, chosen.site_gallery_explicit, chosen.sku, chosen.label, chosen.base_price_minor, chosen.stock, chosen.has_incoming_stock, chosen.arrival_date
		FROM products product
		JOIN LATERAL (
			SELECT * FROM (
			SELECT variant.id,variant.sku,variant.label,variant.base_price_minor,variant.site_gallery_explicit,
				COALESCE((SELECT SUM(GREATEST(inventory.available_qty-inventory.reserved_qty,0)) FROM order_sale_inventory inventory
					JOIN warehouses warehouse ON warehouse.id=inventory.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
					JOIN saby_nomenclature source ON source.saby_id=variant.saby_id AND source.missing_since IS NULL
					WHERE inventory.variant_id=variant.id AND 'stock'=ANY(product.saby_fields)
						AND inventory.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)::INTEGER AS stock, arrival.variant_id IS NOT NULL AS has_incoming_stock, arrival.arrival_date
			FROM product_variants variant
			LEFT JOIN procurement_catalog_arrivals arrival ON arrival.variant_id=variant.id
			WHERE variant.product_id=product.id AND variant.is_active=1 AND variant.archived_at IS NULL
          AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id)
			AND ($1='' OR EXISTS (SELECT 1 FROM requested_collection collection
			 WHERE (collection.mode='manual' AND EXISTS (SELECT 1 FROM collection_products member
			   WHERE member.collection_id=collection.id AND member.product_id=product.id))
			 OR (collection.mode='dynamic' AND collection_rules_match_variant(product.id,variant.id,collection.rules))))
			) candidate
			ORDER BY (candidate.stock > 0) DESC,
				(CASE WHEN candidate.stock=0 THEN candidate.arrival_date END) NULLS LAST,
				(candidate.stock=0 AND candidate.has_incoming_stock) DESC, candidate.id
			LIMIT 1
		) chosen ON TRUE
	)
	SELECT
		product.product_code::TEXT, default_variant.sku, product.name, product.latin_name, COALESCE(root_category.name,'Без категории'),
		default_variant.base_price_minor,
		COALESCE((
			SELECT COALESCE(mirror.card_url,media.object_key)
			FROM product_media media LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
			WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id=product.id AND (media.variant_id=default_variant.id OR (media.variant_id IS NULL AND (media.is_primary<>0 OR NOT default_variant.site_gallery_explicit)))
			ORDER BY (media.variant_id IS NULL AND media.is_primary<>0) DESC, (media.variant_id=default_variant.id) DESC NULLS LAST,media.is_primary DESC,media.sort_order,media.id LIMIT 1
		),'/assets/product-photo-pending-graphite-v1.svg'),
		default_variant.label, default_variant.stock,
		(default_variant.stock=0 AND default_variant.has_incoming_stock),
		CASE WHEN default_variant.stock=0 THEN COALESCE(default_variant.arrival_date::TEXT,'') ELSE '' END,
		NULLIF(GREATEST(variant_numeric_attribute(default_variant.id,'height_cm'),0),0)::double precision,
		product.catalog_section,COALESCE(product.plant_kind,''),COALESCE(NULLIF(pim.light_level,''),product.light_level,''),
		COALESCE(NULLIF(pim.watering,''),product.watering,''),COALESCE(NULLIF(pim.height_class,''),product.height_class,''),COALESCE(NULLIF(pim.care_level,''),product.care_level,''),
		COALESCE(NULLIF(pim.placement,''),product.placement,''),COALESCE(NULLIF(pim.pet_safety,''),product.pet_safety,''),COALESCE(NULLIF(pim.growth_habit,''),product.growth_habit,''),product.category_id,
		COALESCE(popularity.score,0),
		COALESCE((SELECT ARRAY_AGG(collection.slug ORDER BY collection.sort_order,collection.id)
			FROM collections collection
			WHERE collection.is_active=1 AND ((collection.mode='manual' AND EXISTS(SELECT 1 FROM collection_products member WHERE member.collection_id=collection.id AND member.product_id=product.id))
				OR (collection.mode='dynamic' AND collection_rules_match_product(product.id,collection.rules)))),ARRAY[]::TEXT[]),
		COALESCE((SELECT AVG(rating)::float8 FROM product_reviews review WHERE review.product_id=product.id AND review.status='published'),0),
		(SELECT COUNT(*) FROM product_reviews review WHERE review.product_id=product.id AND review.status='published'),
		COALESCE((
			WITH RECURSIVE ancestors AS (
				SELECT id,parent_id,0 depth FROM categories WHERE id=product.category_id
				UNION ALL SELECT category.id,category.parent_id,ancestor.depth+1 FROM categories category JOIN ancestors ancestor ON ancestor.parent_id=category.id
			), effective AS (
				SELECT DISTINCT ON (definition.id) definition.id,definition.code,definition.name,definition.unit,
					definition.value_scope,assignment.sort_order,assignment.is_filterable,assignment.is_badge,
					assignment.is_excluded,ancestor.depth
				FROM ancestors ancestor JOIN category_attributes assignment ON assignment.category_id=ancestor.id
				JOIN attribute_definitions definition ON definition.id=assignment.attribute_id AND definition.audience='customer' AND definition.is_active
				ORDER BY definition.id,ancestor.depth
			), values AS (
				SELECT effective.code,
					COALESCE((SELECT filter.title FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)) ORDER BY filter.category_id NULLS LAST,filter.sort_order,filter.id LIMIT 1),effective.name) AS name,
					effective.unit,
					COALESCE((SELECT filter.display_mode FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)) ORDER BY filter.category_id NULLS LAST,filter.sort_order,filter.id LIMIT 1),'select') AS display_mode,
					effective.sort_order,effective.is_filterable,effective.is_badge,value.value
				FROM effective JOIN product_attribute_values value ON value.attribute_id=effective.id AND value.product_id=product.id
				WHERE effective.value_scope='product' AND NOT effective.is_excluded AND (effective.is_badge OR (effective.is_filterable AND EXISTS(SELECT 1 FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)))))
				UNION ALL
				SELECT effective.code,
					COALESCE((SELECT filter.title FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)) ORDER BY filter.category_id NULLS LAST,filter.sort_order,filter.id LIMIT 1),effective.name) AS name,
					effective.unit,
					COALESCE((SELECT filter.display_mode FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)) ORDER BY filter.category_id NULLS LAST,filter.sort_order,filter.id LIMIT 1),'select') AS display_mode,
					effective.sort_order,effective.is_filterable,effective.is_badge,value.value
				FROM effective JOIN variant_attribute_values value ON value.attribute_id=effective.id
				JOIN product_variants variant ON variant.id=value.variant_id AND variant.product_id=product.id AND variant.is_active=1
                  AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id)
				  AND (effective.code<>'height_cm' OR variant.id=default_variant.id)
				WHERE effective.value_scope='variant' AND NOT effective.is_excluded AND (effective.is_badge OR (effective.is_filterable AND EXISTS(SELECT 1 FROM catalog_filters filter WHERE filter.attribute_id=effective.id AND filter.is_active AND (filter.category_id IS NULL OR EXISTS(SELECT 1 FROM ancestors ancestor WHERE ancestor.id=filter.category_id)))))
			)
			SELECT jsonb_agg(jsonb_build_object('code',value.code,'name',value.name,'unit',value.unit,'value',value.value,
				'options',COALESCE((SELECT jsonb_agg(option.code ORDER BY option.sort_order,option.id) FROM attribute_definitions definition JOIN attribute_options option ON option.attribute_id=definition.id AND option.is_active WHERE definition.code=value.code),'[]'::jsonb),
				'optionLabels',COALESCE((SELECT jsonb_object_agg(option.code,option.label) FROM attribute_definitions definition JOIN attribute_options option ON option.attribute_id=definition.id AND option.is_active WHERE definition.code=value.code),'{}'::jsonb),
				'displayMode',value.display_mode,
				'badge',value.is_badge,'filterable',value.is_filterable,'showInCharacteristics',true)
				ORDER BY value.sort_order,value.code)
			FROM values value
		), '[]'::jsonb)
	FROM products product
	JOIN default_variants default_variant ON default_variant.product_id=product.id
	LEFT JOIN LATERAL (
		WITH RECURSIVE ancestors AS (
			SELECT id,parent_id,name FROM categories WHERE id=product.category_id
			UNION ALL
			SELECT category.id,category.parent_id,category.name
			FROM categories category JOIN ancestors ancestor ON ancestor.parent_id=category.id
		)
		SELECT name FROM ancestors WHERE parent_id IS NULL LIMIT 1
	) root_category ON TRUE
	LEFT JOIN popularity ON popularity.product_id=product.id
	LEFT JOIN LATERAL (
		SELECT
			MAX(CASE WHEN jsonb_typeof(value.value)='array' THEN value.value->>0 ELSE value.value#>>'{}' END) FILTER (WHERE definition.code='light_level') AS light_level,
			MAX(value.value #>> '{}') FILTER (WHERE definition.code='watering') AS watering,
			MAX(value.value #>> '{}') FILTER (WHERE definition.code='height_class') AS height_class,
			MAX(value.value #>> '{}') FILTER (WHERE definition.code='care_level') AS care_level,
			MAX(CASE WHEN jsonb_typeof(value.value)='array' THEN value.value->>0 ELSE value.value #>> '{}' END) FILTER (WHERE definition.code='placement') AS placement,
			MAX(value.value #>> '{}') FILTER (WHERE definition.code='pet_safety') AS pet_safety,
			MAX(CASE WHEN jsonb_typeof(value.value)='array' THEN value.value->>0 ELSE value.value#>>'{}' END) FILTER (WHERE definition.code='growth_habit') AS growth_habit
		FROM product_attribute_values value
		JOIN attribute_definitions definition ON definition.id=value.attribute_id
		WHERE value.product_id=product.id AND definition.code IN ('light_level','watering','height_class','care_level','placement','pet_safety','growth_habit')
	) pim ON TRUE
	WHERE product.status='published'
	ORDER BY default_variant.stock>0 DESC,product.is_featured DESC,product.name ASC
	LIMIT 1000
`

func (repository *PostgresRepository) ListAvailable(ctx context.Context) ([]Product, error) {
	return repository.listAvailable(ctx, "")
}

// ListForCollection chooses a qualifying sale variant, preserving its price,
// height, image and SKU. A small default sibling must not represent a tall tree.
func (repository *PostgresRepository) ListForCollection(ctx context.Context, slug string) ([]Product, error) {
	var exists bool
	if err := repository.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collections WHERE slug=$1 AND is_active=1)`, slug).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	return repository.listAvailable(ctx, slug)
}

func (repository *PostgresRepository) listAvailable(ctx context.Context, collectionSlug string) ([]Product, error) {
	rows, err := repository.pool.Query(ctx, catalogListQuery, collectionSlug)
	if err != nil {
		return nil, fmt.Errorf("query catalog: %w", err)
	}
	defer rows.Close()
	products := make([]Product, 0)
	for rows.Next() {
		var product Product
		var priceMinor int64
		var filterAttributes []byte
		if err := rows.Scan(&product.ID, &product.SKU, &product.Name, &product.Latin, &product.Category, &priceMinor,
			&product.Image, &product.Size, &product.Stock, &product.HasIncomingStock, &product.ExpectedArrivalDate, &product.HeightCm, &product.CatalogSection, &product.PlantKind, &product.LightLevel,
			&product.Watering, &product.HeightClass, &product.CareLevel, &product.Placement, &product.PetSafety, &product.GrowthHabit,
			&product.CategoryID, &product.PopularityScore, &product.Collections, &product.Rating, &product.ReviewsCount, &filterAttributes); err != nil {
			return nil, fmt.Errorf("scan catalog product: %w", err)
		}
		product.Price = float64(priceMinor) / 100
		product.Light = "Уточните у консультанта"
		if err := json.Unmarshal(filterAttributes, &product.FilterAttributes); err != nil {
			return nil, fmt.Errorf("decode filter attributes: %w", err)
		}
		for index := range product.FilterAttributes {
			localizeAttributeValue(&product.FilterAttributes[index])
		}
		products = append(products, product)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read catalog rows: %w", err)
	}
	return products, nil
}

func (repository *PostgresRepository) ListFeedOffers(ctx context.Context) ([]FeedOffer, error) {
	rows, err := repository.pool.Query(ctx, `
		WITH RECURSIVE category_paths AS (
			SELECT id,parent_id,name,name::TEXT AS path FROM categories WHERE parent_id IS NULL
			UNION ALL
			SELECT child.id,child.parent_id,child.name,(parent.path || ' > ' || child.name)::TEXT
			FROM categories child JOIN category_paths parent ON parent.id=child.parent_id
		)
		SELECT product.product_code::TEXT,variant.sku,product.name,variant.label,
			COALESCE(NULLIF(product.description,''),''),
			variant.base_price_minor,
			COALESCE((SELECT SUM(GREATEST(item.available_qty-item.reserved_qty,0)) FROM order_sale_inventory item
				JOIN warehouses warehouse ON warehouse.id=item.warehouse_id AND warehouse.saby_id='saby-ryazan-main' AND warehouse.is_active=1
				JOIN saby_nomenclature source ON source.saby_id=variant.saby_id AND source.missing_since IS NULL
				WHERE item.variant_id=variant.id AND 'stock'=ANY(product.saby_fields)
					AND item.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)::INTEGER,
			COALESCE((
				SELECT COALESCE(mirror.large_url,mirror.card_url,media.object_key)
				FROM product_media media LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
				WHERE NOT EXISTS (SELECT 1 FROM catalog_supplementary_media supplementary WHERE supplementary.product_id=media.product_id AND supplementary.object_key=media.object_key) AND media.product_id=product.id AND (media.variant_id=variant.id OR (media.variant_id IS NULL AND (media.is_primary<>0 OR NOT variant.site_gallery_explicit)))
				ORDER BY (media.variant_id IS NULL AND media.is_primary<>0) DESC, (media.variant_id=variant.id) DESC NULLS LAST,media.is_primary DESC,media.sort_order,media.id LIMIT 1
			),''),
			COALESCE(product.category_id,0),COALESCE(category.path,'Каталог'),
			COUNT(*) OVER (PARTITION BY product.id)::INTEGER
		FROM products product
		JOIN product_variants variant ON variant.product_id=product.id AND variant.is_active=1 AND variant.archived_at IS NULL
          AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id)
		LEFT JOIN category_paths category ON category.id=product.category_id
		WHERE product.status='published'
		ORDER BY product.product_code,variant.id
	`)
	if err != nil {
		return nil, fmt.Errorf("query feed offers: %w", err)
	}
	defer rows.Close()
	offers := make([]FeedOffer, 0)
	for rows.Next() {
		var offer FeedOffer
		var priceMinor int64
		if err := rows.Scan(&offer.ProductCode, &offer.SKU, &offer.Name, &offer.Label, &offer.Description,
			&priceMinor, &offer.Stock, &offer.Image, &offer.CategoryID, &offer.Category, &offer.VariantCount); err != nil {
			return nil, fmt.Errorf("scan feed offer: %w", err)
		}
		offer.Price = float64(priceMinor) / 100
		offers = append(offers, offer)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read feed offers: %w", err)
	}
	return offers, nil
}

type PackageSize struct {
	PriceMinor  int64
	LengthCM    int
	WidthCM     int
	HeightCM    int
	WeightGrams int
}

// PackageSizes is SKU-based. Delivery must price the exact sellable variant,
// never the first size that happens to share a product card.
//
// Sizes come from PIM, not from the legacy product_variants columns: since
// migration 061 variant_attribute_values is the single source, so a parcel
// edited by an operator changes the delivery price immediately.
func (repository *PostgresRepository) PackageSizes(ctx context.Context, skus []string) (map[string]PackageSize, error) {
	sizes := make(map[string]PackageSize, len(skus))
	if len(skus) == 0 {
		return sizes, nil
	}
	rows, err := repository.pool.Query(ctx, `
		SELECT variant.sku,
			COALESCE(shipping_package_dimension(variant.id, 'package_length_cm'),0)::INTEGER,
			COALESCE(shipping_package_dimension(variant.id, 'package_width_cm'),0)::INTEGER,
			COALESCE(shipping_package_dimension(variant.id, 'package_height_cm'),0)::INTEGER,
			COALESCE(variant_numeric_attribute(variant.id,'package_weight_grams'),0)::INTEGER,
			variant.base_price_minor
		FROM product_variants variant
		JOIN products product ON product.id=variant.product_id AND product.status='published'
		WHERE variant.sku=ANY($1) AND variant.is_active=1
          AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id)
	`, skus)
	if err != nil {
		return nil, fmt.Errorf("load package sizes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sku string
		var size PackageSize
		if err := rows.Scan(&sku, &size.LengthCM, &size.WidthCM, &size.HeightCM, &size.WeightGrams, &size.PriceMinor); err != nil {
			return nil, fmt.Errorf("scan package size: %w", err)
		}
		sizes[sku] = size
	}
	return sizes, rows.Err()
}

func (repository *PostgresRepository) ListCollections(ctx context.Context) ([]Collection, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT collection.slug,collection.title,collection.note,collection.cover_url,collection.cover_position,collection.show_on_home,
		 EXISTS(SELECT 1 FROM jsonb_array_elements(collection.rules) rule
		   JOIN attribute_definitions definition ON definition.code=rule->>'attribute'
		   WHERE definition.value_scope='variant' AND definition.is_active),COUNT(product.id)::INTEGER
		FROM collections collection
		JOIN products product ON product.status='published' AND ((collection.mode='manual' AND EXISTS(SELECT 1 FROM collection_products member WHERE member.collection_id=collection.id AND member.product_id=product.id))
			OR (collection.mode='dynamic' AND collection_rules_match_product(product.id,collection.rules)))
		WHERE collection.is_active=1
		 AND EXISTS (SELECT 1 FROM product_variants variant WHERE variant.product_id=product.id
		   AND variant.is_active=1 AND variant.archived_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants hidden WHERE hidden.variant_id=variant.id))
		GROUP BY collection.id HAVING COUNT(product.id)>0
		ORDER BY collection.sort_order,collection.id
	`)
	if err != nil {
		return nil, fmt.Errorf("query collections: %w", err)
	}
	defer rows.Close()
	collections := make([]Collection, 0)
	for rows.Next() {
		var item Collection
		if err := rows.Scan(&item.Slug, &item.Title, &item.Note, &item.CoverURL, &item.CoverPosition, &item.ShowOnHome, &item.SelectsVariant, &item.Count); err != nil {
			return nil, fmt.Errorf("scan collection: %w", err)
		}
		collections = append(collections, item)
	}
	return collections, rows.Err()
}
