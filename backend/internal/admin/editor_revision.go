package admin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

var ErrEditorConflict = errors.New("карточка уже изменилась")

type EditorRevision struct {
	Expected  int64
	Next      int64
	productID int64
}

// A checked write and its revision commit together. Separate requests in the
// existing editor save chain carry forward only the revision they received.
func checkEditorRevision(ctx context.Context, tx pgx.Tx, revision *EditorRevision, id int64, variant bool) error {
	if revision == nil {
		return nil
	}
	selector := "$1"
	if variant {
		selector = "(SELECT product_id FROM product_variants WHERE id=$1)"
	}
	err := tx.QueryRow(ctx, "SELECT id,editor_revision FROM products WHERE id="+selector+" AND editor_revision=$2 FOR UPDATE", id, revision.Expected).Scan(&revision.productID, &revision.Next)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrEditorConflict
	}
	return err
}

func commitEditorRevision(ctx context.Context, tx pgx.Tx, revision *EditorRevision) error {
	if revision != nil {
		if err := tx.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1", revision.productID).Scan(&revision.Next); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
