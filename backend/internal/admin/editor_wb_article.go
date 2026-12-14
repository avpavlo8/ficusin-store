package admin

import (
	"context"
	"github.com/jackc/pgx/v5"
	"strconv"
	"strings"
)

// A legacy create form defaulted the vendor code to the site SKU even on
// linked updates. Never change a selected replacement or a real seller code.
func wbDefaultArticle(ch EditorChannel, sku, id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && sku != "" && ch.Mode == "create" && ch.Article != nil && strings.TrimSpace(*ch.Article) == sku && !ch.ReplaceLink && ch.StaleLinkID == "" && ch.ConfirmedNewArticle == "" && (ch.ExistingID == "" || ch.ExistingID == id)
}

func wbUpdateArticle(ctx context.Context, tx pgx.Tx, v int64, mode string, links map[string]string, ch EditorChannel, sku string, failedLookup bool) (string, error) {
	if !wbDefaultArticle(ch, sku, links["wb"]) {
		return "", nil
	}
	article, err := editorLinkedArticle(ctx, tx, v, "wb", mode)
	if err != nil || article != "" || !failedLookup {
		return article, err
	}
	// A shared article is only a lookup candidate. The publisher requires
	// both the original numeric WB ID and exact live vendorCode before writing.
	var count int
	if err = tx.QueryRow(ctx, "SELECT COALESCE(cardinality(wb_articles),0) FROM canonical_product_directory WHERE variant_id=$1", v).Scan(&count); err != nil {
		return "", err
	}
	candidate := links["ozon"]
	if count == 0 && candidate != "" && candidate != "!ambiguous" && candidate != links["wb"] && candidate == strings.TrimSpace(candidate) {
		return candidate, nil
	}
	return "", nil
}
