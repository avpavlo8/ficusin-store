package admin

import (
	"context"
	"fmt"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

// Recalculate the current automatic target under the same row locks as
// the gallery check. Never revive the old price from a content receipt.
func wbReadbackPrice(ctx context.Context, tx pgx.Tx, variant int64, mode string, ids ce.RemoteIDs) (*ce.WBInitialPrice, error) {
	var auto bool
	var barcode string
	f := frozenSellerPrice{EditorPriceLine: EditorPriceLine{VariantID: variant, Channel: "wb"}, Automatic: true}
	err := tx.QueryRow(ctx, `SELECT v.base_price_minor, marketplace_price_auto_enabled(v.id,'wb'),l.barcode
 FROM product_variants v JOIN catalog_editor_remote_links l ON l.variant_id=v.id
 WHERE v.id=$1 AND l.channel='wb' AND l.execution_mode=$2 AND l.remote_id=$3 AND l.offer_id=$4`, variant, mode, ids.ProductID, ids.OfferID).Scan(&f.Retail, &auto, &barcode)
	if err != nil {
		return nil, err
	}
	if barcode == "" || barcode != ids.Barcode {
		return nil, fmt.Errorf("%w: проверьте штрихкод связанной карточки Wildberries", ErrInvalidInput)
	}
	if !auto {
		return nil, nil
	}
	if err = fillSellerCalculation(ctx, tx, &f, nil); err != nil {
		return nil, err
	}
	base, discount := procurement.WildberriesPriceFields(f.Amount, f.Compare)
	if f.NextMinor <= 0 || base <= 0 || discount < 0 || discount >= 100 {
		return nil, ErrInvalidInput
	}
	return &ce.WBInitialPrice{BaseRubles: base, Discount: discount}, nil
}
