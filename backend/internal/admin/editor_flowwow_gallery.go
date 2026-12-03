package admin

import (
	"context"
	"net/url"

	"github.com/jackc/pgx/v5"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// The storefront shows the selected size's gallery in sort_order, falling
// back to the product gallery only when that size has no visible media.
func editorFlowwowGallery(ctx context.Context, tx pgx.Tx, productID, variantID int64) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH visible AS (
 SELECT m.variant_id, m.sort_order, m.id, COALESCE(mirror.large_url,m.object_key) AS image
 FROM product_media m JOIN product_variants selected ON selected.id=$2 AND selected.product_id=m.product_id AND selected.archived_at IS NULL
 LEFT JOIN media_mirror mirror ON mirror.source_url=m.object_key
 WHERE m.product_id=$1 AND (m.variant_id=$2 OR m.variant_id IS NULL)
 AND NOT EXISTS (SELECT 1 FROM catalog_supplementary_media s WHERE s.product_id=m.product_id AND s.object_key=m.object_key)
)
SELECT image FROM visible WHERE variant_id=$2 OR (variant_id IS NULL AND NOT EXISTS(SELECT 1 FROM visible WHERE variant_id=$2))
ORDER BY sort_order,id`, productID, variantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := make([]string, 0, ce.FlowwowGalleryLimit)
	for rows.Next() {
		var image string
		if err := rows.Scan(&image); err != nil {
			return nil, err
		}
		u, err := url.Parse(image)
		if err == nil && editorVideoURL(u.Path) {
			continue
		}
		images = append(images, image)
		if len(images) == ce.FlowwowGalleryLimit {
			break
		}
	}
	return images, rows.Err()
}
