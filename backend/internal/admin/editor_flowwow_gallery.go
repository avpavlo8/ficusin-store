package admin

import (
	"context"

	"github.com/jackc/pgx/v5"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// The storefront shows the selected size's gallery in sort_order, falling
// back to the product gallery only when that size has no visible media.
func editorFlowwowGallery(ctx context.Context, tx pgx.Tx, productID, variantID int64) ([]string, error) {
	images, cover, err := editorSitePhotosWithCover(ctx, tx, productID, variantID, "", 0)
	visible := withoutSiteCover(images, cover)
	return visible[:min(len(visible), ce.FlowwowGalleryLimit)], err
}

// A size with an explicitly empty gallery has no photos to inherit.
func editorSitePhotos(ctx context.Context, tx pgx.Tx, productID, variantID int64, siteURL string, limit int) ([]string, error) {
	photos, _, err := editorSitePhotosWithCover(ctx, tx, productID, variantID, siteURL, limit)
	return photos, err
}

func editorSitePhotosWithCover(ctx context.Context, tx pgx.Tx, productID, variantID int64, siteURL string, limit int) ([]string, []string, error) {
	rows, err := tx.Query(ctx, `WITH visible AS (
 SELECT (m.variant_id IS NULL AND m.is_primary<>0) AS shared_cover, m.variant_id, m.sort_order, m.id, selected.site_gallery_explicit, COALESCE(NULLIF(mirror.large_url,''),m.object_key) AS image, m.object_key, COALESCE(mirror.card_url,'') AS card_url
 FROM product_media m JOIN product_variants selected ON selected.id=$2 AND selected.product_id=m.product_id AND selected.archived_at IS NULL
 LEFT JOIN media_mirror mirror ON mirror.source_url=m.object_key
 WHERE m.product_id=$1 AND (m.variant_id=$2 OR m.variant_id IS NULL)
 AND NOT EXISTS (SELECT 1 FROM catalog_supplementary_media s WHERE s.product_id=m.product_id AND s.object_key=m.object_key)
)
SELECT image, object_key, card_url, shared_cover FROM visible WHERE shared_cover OR variant_id=$2 OR (variant_id IS NULL AND NOT site_gallery_explicit AND NOT EXISTS(SELECT 1 FROM visible WHERE variant_id=$2))
ORDER BY shared_cover DESC,sort_order,id`, productID, variantID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	images := []string{}
	var cover []string
	seen := make(map[string]bool)
	for rows.Next() {
		var image, source, card string
		var sharedCover bool
		if err := rows.Scan(&image, &source, &card, &sharedCover); err != nil {
			return nil, nil, err
		}
		image = editorPhotoAlias(siteURL, image)
		if editorVideoURL(image) || seen[image] {
			continue
		}
		if sharedCover && len(images) == 0 {
			cover = []string{image, editorPhotoAlias(siteURL, source)}
			if card != "" {
				cover = append(cover, editorPhotoAlias(siteURL, card))
			}
		}
		seen[image] = true
		images = append(images, image)
		if limit > 0 && len(images) == limit {
			break
		}
	}
	return images, cover, rows.Err()
}
