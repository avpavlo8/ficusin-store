package admin

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

func editorFlowwowGallery(ctx context.Context, tx pgx.Tx, productID, variantID int64) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT COALESCE(m.large_url, p.object_key), p.variant_id IS NOT NULL
		FROM product_media p LEFT JOIN media_mirror m ON m.source_url=p.object_key
		WHERE p.product_id=$1 AND (p.variant_id IS NULL OR p.variant_id=$2)
		AND NOT EXISTS (
			SELECT 1 FROM catalog_supplementary_media s
			WHERE s.product_id=p.product_id AND s.object_key=p.object_key
		)
		ORDER BY p.is_primary DESC, p.sort_order, p.id
	`, productID, variantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var common, variant []string
	for rows.Next() {
		var image string
		var hasVariant bool
		if err := rows.Scan(&image, &hasVariant); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(image, "https://") || editorVideoURL(image) {
			continue
		}
		if hasVariant {
			variant = append(variant, image)
		} else {
			common = append(common, image)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return flowwowEditorGalleryOrder(common, variant), nil
}

// Keep the editor's shared cover and use the selected size's gallery.
// Variants without their own photos inherit the shared gallery.
func flowwowEditorGalleryOrder(common, variant []string) []string {
	visible := variant
	if len(visible) == 0 {
		visible = common
	}
	images := make([]string, 0, len(visible)+1)
	if len(common) != 0 {
		images = append(images, common[0])
	}
	for _, image := range visible {
		if !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	return images
}
