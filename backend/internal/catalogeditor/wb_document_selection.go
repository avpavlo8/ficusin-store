package catalogeditor

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// A successful write consumes the editor's choice. Keep the receipt and
// published request intact, and preserve a draft edited for another target.
func consumeWBDocumentSelection(ctx context.Context, tx pgx.Tx, product, variant int64, request Request, ids RemoteIDs) error {
	if ids.ProductID == "" || ids.OfferID == "" || ids.OfferID != request.SellerArticle("wb") {
		return nil
	}
	_, err := tx.Exec(ctx, `WITH choice AS (
		SELECT (n-1)::text AS index FROM catalog_editor_plans p,
			jsonb_array_elements(p.config->'variants') WITH ORDINALITY AS rows(v,n)
		WHERE p.product_id=$1 AND (v->>'variantId')::bigint=$2
			AND v#>'{marketplace,wb,excludeDocuments}' = to_jsonb($3::boolean)
			AND COALESCE(v#>>'{marketplace,wb,article}',v#>>'{marketplace,article}','')=$4
			AND COALESCE(NULLIF(v#>>'{marketplace,wb,existingId}',''),$5) IN ($4,$5)
			AND COALESCE(v#>>'{marketplace,wb,publicationPaused}','false') <> 'true'
	)
	UPDATE catalog_editor_plans p SET config=p.config #- ARRAY['variants',choice.index,'marketplace','wb','excludeDocuments']
	FROM choice WHERE p.product_id=$1`, product, variant, *request.Channel.ExcludeDocuments, ids.OfferID, ids.ProductID)
	return err
}
