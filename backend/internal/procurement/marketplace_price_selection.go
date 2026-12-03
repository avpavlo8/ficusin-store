package procurement

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

type PriceOmission struct {
	LineID    int64  `json:"lineId"`
	VariantID int64  `json:"variantId,omitempty"`
	Channel   string `json:"channel"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
}

type marketplacePriceCard struct {
	Active bool
	Scope  string
	WB     string
	Ozon   string
}

func (c marketplacePriceCard) article(ch string) string {
	if ch == "wb" {
		return c.WB
	}
	return c.Ozon
}

func loadMarketplacePriceCards(ctx context.Context, db pricingReader, ids []int64) (map[int64]marketplacePriceCard, error) {
	cards := make(map[int64]marketplacePriceCard, len(ids))
	if len(ids) == 0 {
		return cards, nil
	}
	rows, err := db.Query(ctx, `SELECT d.variant_id,d.active,v.marketplace_scope,COALESCE(d.wb_nm_ids[1],''),COALESCE(d.ozon_articles[1],'')
	FROM canonical_product_directory d JOIN product_variants v ON v.id=d.variant_id WHERE d.variant_id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var c marketplacePriceCard
		if err := rows.Scan(&id, &c.Active, &c.Scope, &c.WB, &c.Ozon); err != nil {
			return nil, err
		}
		cards[id] = c
	}
	return cards, rows.Err()
}

func marketplacePriceReason(line UnifiedPriceLine, ch string) string {
	if line.VariantID == 0 {
		return "Нет связи с вариантом каталога"
	}
	if !line.card.Active {
		return "Размер отключён или находится в архиве"
	}
	if line.card.Scope == "site_only" {
		return "Маркетплейсы отключены для этого размера"
	}
	if line.card.article(ch) == "" {
		return "Нет связи с карточкой площадки"
	}
	quote := line.Quotes[ch]
	if len(quote.Missing) > 0 {
		return strings.Join(quote.Missing, ", ")
	}
	if quote.PriceRUB == nil || *quote.PriceRUB <= 0 || quote.ContributionRUB == nil || *quote.ContributionRUB <= 0 {
		return "Требуется расчёт цены площадки"
	}
	return ""
}

// Prices are published once per variant and channel. If one of several invoice
// rows for that variant has an invalid quote, its price cannot be chosen safely.
func marketplacePriceOmissions(lines []UnifiedPriceLine, ch string) []PriceOmission {
	owners := map[string]int64{}
	duplicates := map[string]bool{}
	for _, line := range lines {
		article := line.card.article(ch)
		if article == "" || !line.card.Active || line.card.Scope == "site_only" {
			continue
		}
		if owner, ok := owners[article]; ok && owner != line.VariantID {
			duplicates[article] = true
		}
		owners[article] = line.VariantID
	}
	var skipped []PriceOmission
	seen := map[int64]bool{}
	for _, line := range lines {
		if line.VariantID != 0 && seen[line.VariantID] {
			continue
		}
		reason := marketplacePriceReason(line, ch)
		if duplicates[line.card.article(ch)] {
			reason = "Одна карточка площадки связана с несколькими размерами"
		}
		if reason == "" {
			continue
		}
		skipped = append(skipped, PriceOmission{LineID: line.SourceLineID, VariantID: line.VariantID, Channel: ch, Name: line.Name, Reason: reason})
		seen[line.VariantID] = true
	}
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].LineID < skipped[j].LineID })
	return skipped
}

func noMarketplacePricesMessage(omissions []PriceOmission) error {
	if len(omissions) == 0 {
		return &UserFacingError{Message: "В закупке нет позиций для выгрузки цен."}
	}
	// Group repeated causes so an entire catalogue of unlinked variants
	// does not hide the one linked plant whose tariff needs attention.
	counts := map[string]int{}
	var examples []PriceOmission
	for _, omission := range omissions {
		if counts[omission.Reason] == 0 {
			examples = append(examples, omission)
		}
		counts[omission.Reason]++
	}
	details := make([]string, 0, len(examples))
	for _, e := range examples {
		message := fmt.Sprintf("%s — %s", e.Name, e.Reason)
		if counts[e.Reason] > 1 {
			message += fmt.Sprintf(" (всего %d)", counts[e.Reason])
		}
		details = append(details, message)
	}
	return &UserFacingError{Message: "Нет готовых цен для выгрузки. " + strings.Join(details, ". ") + "."}
}

func savedMarketplacePriceOmissions(ctx context.Context, db pricingReader, orderID int64, channels []string) ([]PriceOmission, error) {
	var markets []string
	for _, ch := range channels {
		if oneOf(ch, "wb", "ozon") {
			markets = append(markets, ch)
		}
	}
	if len(markets) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `SELECT COALESCE(l.canonical_variant_id,0),l.id,COALESCE(NULLIF(d.name,''),l.raw_name),
		l.channel_quotes,COALESCE(d.active,false),COALESCE(v.marketplace_scope,''),COALESCE(d.wb_nm_ids[1],''),COALESCE(d.ozon_articles[1],'')
	FROM procurement_order_lines l LEFT JOIN canonical_product_directory d ON d.variant_id=l.canonical_variant_id
	LEFT JOIN product_variants v ON v.id=l.canonical_variant_id
	WHERE l.procurement_order_id=$1 AND l.match_status='confirmed' AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded'
	AND (l.reconciliation_status<>'added' OR l.comparison_accepted) AND COALESCE(l.invoiced_qty,l.ordered_qty)>0 ORDER BY l.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []UnifiedPriceLine
	variants := map[int64]bool{}
	for rows.Next() {
		var line UnifiedPriceLine
		if err := rows.Scan(&line.VariantID, &line.SourceLineID, &line.Name, &line.Quotes, &line.card.Active, &line.card.Scope, &line.card.WB, &line.card.Ozon); err != nil {
			return nil, err
		}
		if line.VariantID != 0 {
			variants[line.VariantID] = true
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var skipped []PriceOmission
	anyEligible := len(markets) != len(channels)
	for _, ch := range markets {
		missing := marketplacePriceOmissions(lines, ch)
		nSkipped := 0
		for _, row := range missing {
			if row.VariantID != 0 {
				nSkipped++
			}
		}
		if len(variants) > nSkipped {
			anyEligible = true
		}
		skipped = append(skipped, missing...)
	}
	if !anyEligible {
		return nil, noMarketplacePricesMessage(skipped)
	}
	return skipped, nil
}
