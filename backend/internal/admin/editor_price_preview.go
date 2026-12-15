package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

type sellerPriceReader interface {
	ReadSellerPrice(context.Context, string, string, string) (ce.SellerPrice, error)
}

func (r *PostgresRepository) WithEditorPriceReader(reader sellerPriceReader) {
	r.editorPriceReader = reader
}

type WBPriceRecovery struct {
	PreviousID string `json:"previousId"`
	Article    string `json:"article"`
	TargetID   string `json:"targetId,omitempty"`
}

type RetailPriceChange struct {
	WBRecovery       *WBPriceRecovery `json:"wbRecovery,omitempty"`
	CheckWBPrice     bool             `json:"checkWBPrice,omitempty"`
	WBPriceMinor     *int64           `json:"wbPriceMinor,omitempty"`
	ExcludedChannels []string         `json:"excludedChannels,omitempty"`
	Attributes       map[string]any   `json:"attributes,omitempty"`
	VariantID        int64            `json:"variantId"`
	SitePriceMinor   int64            `json:"sitePriceMinor"`
}
type EditorPriceLine struct {
	VariantID     int64  `json:"variantId"`
	Channel       string `json:"channel"`
	PreviousMinor int64  `json:"previousMinor"`
	NextMinor     int64  `json:"nextMinor"`
}
type EditorPricePreview struct {
	Fingerprint string            `json:"fingerprint"`
	Prices      []EditorPriceLine `json:"prices"`
	Warnings    []string          `json:"warnings,omitempty"`
}
type frozenSellerPrice struct {
	SellerFieldsChanged bool `json:",omitempty"`
	SellerProtection    bool
	EditorPriceLine
	Automatic                 bool
	OptionalWB, UnavailableWB bool
	DeferredRead              bool `json:",omitempty"`
	WBRecovery                *WBPriceRecovery
	ManualWBMinor             *int64
	Retail                    int64
	Target, Offer             string
	Amount, Compare           int64
	Shop                      string
	Category                  int64
}

func retailTargets(ctx context.Context, tx pgx.Tx, pid int64, changes []RetailPriceChange, mode string) ([]frozenSellerPrice, error) {
	rows := []frozenSellerPrice{}
	if len(changes) == 0 {
		return rows, nil
	}
	var saved EditorPlan
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT config FROM catalog_editor_plans WHERE product_id=$1),'{}'::jsonb)`, pid).Scan(&saved); err != nil {
		return nil, err
	}
	plans := map[int64]EditorVariantPlan{}
	for _, variant := range saved.Variants {
		plans[variant.VariantID] = variant
	}
	seen := map[int64]bool{}
	for _, v := range changes {
		if v.VariantID <= 0 {
			return nil, ErrInvalidInput
		}
		var archived bool
		var site int64
		var scope string
		err := tx.QueryRow(ctx, "SELECT base_price_minor,marketplace_scope,archived_at IS NOT NULL FROM product_variants WHERE product_id=$1 AND id=$2", pid, v.VariantID).Scan(&site, &scope, &archived)
		if err != nil {
			return nil, err
		}
		if archived {
			continue
		}
		if v.SitePriceMinor < 0 || v.SitePriceMinor > 100000000000 || seen[v.VariantID] {
			return nil, ErrInvalidInput
		}
		for key, val := range v.Attributes {
			switch key {
			case "package_length_cm", "package_width_cm", "package_height_cm", "package_winter_length_cm", "package_winter_width_cm", "package_winter_height_cm":
				if val != nil && val != "" {
					if err := validatePackageMeasurement(key, val); err != nil {
						return nil, err
					}
				}
			default:
				return nil, ErrInvalidInput
			}
		}
		seen[v.VariantID] = true
		if v.WBRecovery == nil && site == v.SitePriceMinor && !v.CheckWBPrice && (v.WBPriceMinor == nil || sameManualWBPrice(plans[v.VariantID], *v.WBPriceMinor)) {
			continue
		}
		links, err := editorLinkedChannels(ctx, tx, v.VariantID, mode)
		if err != nil {
			return nil, err
		}
		for _, channel := range []string{"wb", "ozon", "flowwow"} {
			if site == v.SitePriceMinor && channel != "wb" {
				continue
			}
			target := links[channel]
			plan := plans[v.VariantID]
			manualWB := channel == "wb" && v.WBPriceMinor != nil
			excludedAuto := plan.PriceMode != "manual" && !manualWB && slices.Contains(plan.PriceSyncExcluded, channel)
			skip := plan.PublicationPaused(channel) || excludedAuto || plan.PriceMode == "manual" && channel != "wb"
			if v.ExcludedChannels != nil {
				skip = slices.Contains(v.ExcludedChannels, channel)
			}
			if channel == "wb" && v.WBRecovery != nil {
				known, err := editorLinkedArticle(ctx, tx, v.VariantID, channel, mode)
				if err != nil {
					return nil, err
				}
				intent := v.WBRecovery
				oldID, err := strconv.ParseInt(intent.PreviousID, 10, 64)
				if err != nil || oldID <= 0 || intent.PreviousID != target || intent.Article == "" || known != intent.Article || scope == "site_only" {
					return nil, fmt.Errorf("%w: исходная связь WB изменилась, заново проверьте артикул", ErrInvalidInput)
				}
				if intent.TargetID != "" {
					id, err := strconv.ParseInt(intent.TargetID, 10, 64)
					if err != nil || id <= 0 || id == oldID {
						return nil, ErrInvalidInput
					}
				}
				skip = false
			}
			if skip || target == "!ambiguous" || target == "" || scope == "site_only" && channel != "flowwow" {
				continue
			}
			f := frozenSellerPrice{EditorPriceLine: EditorPriceLine{VariantID: v.VariantID, Channel: channel}, Retail: v.SitePriceMinor, Target: target}
			if channel == "wb" {
				f.WBRecovery = v.WBRecovery
				if f.WBRecovery != nil {
					f.Offer = f.WBRecovery.Article
					f.Target = f.WBRecovery.TargetID
				}
				f.OptionalWB = site == v.SitePriceMinor && f.WBRecovery == nil
				if v.WBPriceMinor != nil {
					if *v.WBPriceMinor <= 0 || *v.WBPriceMinor > 100000000000 {
						return nil, ErrInvalidInput
					}
					f.ManualWBMinor = v.WBPriceMinor
					saved := plans[v.VariantID]
					f.OptionalWB = f.OptionalWB && sameManualWBPrice(saved, *v.WBPriceMinor)
				}
			}
			if v.SitePriceMinor == 0 && !f.OptionalWB {
				return nil, fmt.Errorf("%w: для связанной площадки %s цена должна быть положительной", ErrInvalidInput, channel)
			}
			if channel == "flowwow" {
				f.Offer = target
				if err = tx.QueryRow(ctx, "SELECT remote_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2", v.VariantID, mode).Scan(&f.Target); err != nil {
					return nil, err
				}
			}
			rows = append(rows, f)
		}
	}
	return rows, nil
}
func sameManualWBPrice(plan EditorVariantPlan, minor int64) bool {
	price, err := strconv.ParseFloat(plan.WBPrice, 64)
	if err != nil || plan.PriceMode != "manual" {
		return false
	}
	saved, err := money.Minor(price)
	return err == nil && saved == minor
}

func (f *frozenSellerPrice) compareProtection(remote ce.SellerPrice) {
	if f.ManualWBMinor != nil || f.WBRecovery != nil {
		return
	}
	f.SellerFieldsChanged = remote.SellerFieldsDiffer(f.Channel, f.Amount, f.Compare)
	f.SellerProtection = remote.Minor == f.NextMinor && remote.NeedsProtection(f.Channel, f.NextMinor)
}

func fillSellerCalculation(ctx context.Context, q ce.PriceQuery, f *frozenSellerPrice, attributes map[string]any) error {
	if f.Channel == "flowwow" {
		a, e := ce.FlowwowRetailPrice(ctx, q, f.Shop, f.Category, f.Retail)
		f.Amount = a
		f.NextMinor = a
		return e
	}
	var amount, compare int64
	if f.Channel == "wb" && f.ManualWBMinor != nil {
		var markup float64
		if err := q.QueryRow(ctx, "SELECT marketplace_strike_markup::float8 FROM procurement_pricing_settings WHERE id=1").Scan(&markup); err != nil {
			return err
		}
		amount = *f.ManualWBMinor
		compare = procurement.CompareAtPrice(int64(math.Ceil(float64(amount)/100)), markup) * 100
	} else {
		var ok bool
		var err error
		amount, compare, ok, err = procurement.EditorRetailPriceWithPackage(ctx, q, f.VariantID, f.Channel, f.Retail, attributes)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: нет данных для расчёта цены %s", ErrInvalidInput, f.Channel)
		}
	}
	f.Amount, f.Compare, f.NextMinor = amount, compare, amount
	if f.Channel == "wb" {
		base, discount := procurement.WildberriesPriceFields(amount, compare)
		if base <= 0 || discount < 0 || discount > 99 {
			return fmt.Errorf("%w: цена или скидка Wildberries не поддерживается площадкой", ErrInvalidInput)
		}
		f.NextMinor = base * (100 - discount)
	}
	return nil
}
func (r *PostgresRepository) PreviewEditorPrices(ctx context.Context, actor Actor, pid int64, changes []RetailPriceChange) (EditorPricePreview, error) {
	out := EditorPricePreview{Prices: []EditorPriceLine{}}
	if !Can(actor.Role, PermissionProductsManage) {
		return out, ErrForbidden
	}
	if len(changes) == 0 || len(changes) > 100 {
		return out, ErrInvalidInput
	}
	tx, e := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	var rev int64
	if e = tx.QueryRow(ctx, "SELECT editor_revision FROM products WHERE id=$1 AND status<>'archived'", pid).Scan(&rev); e != nil {
		return out, e
	}
	rows, e := retailTargets(ctx, tx, pid, changes, r.editorPublicationMode)
	if e != nil {
		return out, e
	}
	if e = tx.Commit(ctx); e != nil {
		return out, e
	}
	if r.editorPublicationMode != "mock" && r.editorPublicationMode != "live" {
		return out, nil
	}
	dimensions := map[int64]map[string]any{}
	for _, v := range changes {
		dimensions[v.VariantID] = v.Attributes
	}
	optionalCtx, cancelOptional := context.WithTimeout(ctx, 3*time.Second)
	defer cancelOptional()
	if err := r.compareSellerPrices(ctx, optionalCtx, rows, dimensions, &out); err != nil {
		return out, err
	}
	if len(rows) == 0 {
		return out, nil
	}
	if _, e = r.pool.Exec(ctx, "DELETE FROM catalog_editor_price_previews WHERE created_at<now()-interval '30 minutes'"); e != nil {
		return out, e
	}
	e = r.pool.QueryRow(ctx, "INSERT INTO catalog_editor_price_previews(product_id,actor_id,mode,revision,variants,prices) VALUES($1,$2,$3,$4,$5,$6) RETURNING token::text", pid, actor.CustomerID, r.editorPublicationMode, rev, changes, rows).Scan(&out.Fingerprint)
	return out, e
}

// Optional drift checks share one time budget across all sizes in this save.
// A failed optional check records a warning and cannot produce a price job.
func (r *PostgresRepository) compareSellerPrices(ctx, optionalCtx context.Context, rows []frozenSellerPrice, dimensions map[int64]map[string]any, out *EditorPricePreview) error {
	// Leave time for the rest of the preview within the editor's 30-second request.
	automaticCtx, cancelAutomatic := context.WithTimeout(ctx, 22*time.Second)
	defer cancelAutomatic()
	addWarning := func(message string) {
		if !slices.Contains(out.Warnings, message) {
			out.Warnings = append(out.Warnings, message)
		}
	}
	for i := range rows {
		f := &rows[i]
		readParent := ctx
		if f.OptionalWB {
			readParent = optionalCtx
			if f.Retail == 0 {
				f.UnavailableWB = true
				addWarning("Не удалось рассчитать цену Wildberries. Цена на площадке не отправлена.")
				continue
			}
			if optionalCtx.Err() != nil || r.editorPriceReader == nil {
				f.UnavailableWB = true
				addWarning("Не удалось проверить цену Wildberries. Цена на площадке не отправлена.")
				continue
			}
		}
		if r.editorPriceReader == nil {
			return ErrPriceChannelUnavailable
		}
		deferAutomatic := !f.OptionalWB && f.ManualWBMinor == nil && f.WBRecovery == nil
		calcParent := readParent
		if deferAutomatic {
			readParent = automaticCtx
		}
		readCtx, cancel := context.WithTimeout(readParent, 10*time.Second)
		var remote ce.SellerPrice
		var err error
		if f.WBRecovery != nil {
			verifier, ok := r.editorPriceReader.(interface {
				VerifyWBRecovery(context.Context, string, string, string) error
			})
			if !ok {
				cancel()
				return ErrPriceChannelUnavailable
			}
			err = verifier.VerifyWBRecovery(readCtx, f.WBRecovery.PreviousID, f.Offer, f.Target)
			if err != nil {
				cancel()
				return fmt.Errorf("%w: не удалось подтвердить связь Wildberries: %s", ErrInvalidInput, err)
			}
		}
		if f.WBRecovery != nil && f.Target == "" {
			remote.Unset = true
		} else {
			remote, err = r.editorPriceReader.ReadSellerPrice(readCtx, f.Channel, f.Target, f.Offer)
		}
		cancel()
		if err != nil || (remote.Minor <= 0 && !(f.Channel == "wb" && remote.Unset && remote.Minor == 0)) {
			if f.OptionalWB {
				f.UnavailableWB = true
				addWarning("Не удалось проверить цену Wildberries. Цена на площадке не отправлена.")
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if deferAutomatic {
				// The hourly checker is woken by CommitEditor. It must confirm the
				// live seller price before it can enqueue a write for this channel.
				f.DeferredRead = true
				addWarning(fmt.Sprintf("%s: %s. Сверка цены продолжится после сохранения.", sellerPriceChannelName(f.Channel), sellerPriceReadReason(err)))
				continue
			}
			return fmt.Errorf("%w: не удалось проверить текущую цену %s", ErrInvalidInput, f.Channel)
		}
		f.PreviousMinor, f.Shop, f.Category = remote.Minor, remote.Shop, remote.Category
		if e := fillSellerCalculation(calcParent, r.pool, f, dimensions[f.VariantID]); e != nil {
			if f.OptionalWB {
				f.UnavailableWB = true
				addWarning("Не удалось рассчитать цену Wildberries. Цена на площадке не отправлена.")
				continue
			}
			return e
		}
		if f.Amount == 0 {
			addWarning("Для категории Flowwow нет подтверждённого тарифа магазина. Цена на Flowwow останется прежней.")
			continue
		}
		f.compareProtection(remote)
		if f.PreviousMinor != f.NextMinor {
			out.Prices = append(out.Prices, f.EditorPriceLine)
		}
	}
	return nil
}
func sellerPriceChannelName(channel string) string {
	switch channel {
	case "wb":
		return "Wildberries"
	case "ozon":
		return "Ozon"
	default:
		return "Flowwow"
	}
}

func sellerPriceReadReason(err error) string {
	var limit interface{ RateLimitCause() string }
	if errors.As(err, &limit) {
		if reason := limit.RateLimitCause(); reason != "" {
			return reason
		}
	}
	var remote interface{ HTTPStatus() int }
	if errors.As(err, &remote) {
		return fmt.Sprintf("API ответил HTTP %d", remote.HTTPStatus())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "истекло время ожидания ответа API"
	}
	return "не удалось подтвердить текущую цену продавца"
}

func (r *PostgresRepository) confirmedEditorPrices(ctx context.Context, tx pgx.Tx, actor Actor, pid, rev int64, in EditorCommit) ([]frozenSellerPrice, error) {
	if r.editorPublicationMode != "live" && r.editorPublicationMode != "mock" {
		return nil, nil
	}
	var frozen []frozenSellerPrice
	var quoted []RetailPriceChange
	if in.PriceApproval != "" {
		e := tx.QueryRow(ctx, "SELECT prices,variants FROM catalog_editor_price_previews WHERE token::text=$1 AND product_id=$2 AND actor_id=$3 AND revision=$4 AND mode=$5 AND created_at>=now()-interval '30 minutes'", in.PriceApproval, pid, actor.CustomerID, rev, r.editorPublicationMode).Scan(&frozen, &quoted)
		if e == pgx.ErrNoRows {
			return nil, fmt.Errorf("%w: повторите расчёт и подтвердите цены площадок", ErrInvalidInput)
		}
		if e != nil {
			return nil, e
		}
	}
	changes := map[int64]RetailPriceChange{}
	for _, q := range quoted {
		if q.CheckWBPrice || q.WBRecovery != nil {
			var current int64
			if e := tx.QueryRow(ctx, "SELECT base_price_minor FROM product_variants WHERE id=$1 AND product_id=$2", q.VariantID, pid).Scan(&current); e != nil {
				return nil, e
			}
			changes[q.VariantID] = RetailPriceChange{VariantID: q.VariantID, SitePriceMinor: current, CheckWBPrice: true}
		}
	}
	for _, v := range in.Product.Variants {
		if v.Remove {
			delete(changes, v.ID)
			continue
		}
		if v.ID > 0 && v.PriceMinor != nil {
			change := changes[v.ID]
			change.VariantID = v.ID
			change.SitePriceMinor = *v.PriceMinor
			changes[v.ID] = change
		}
	}
	if in.Config != nil {
		for _, row := range in.Config.Variants {
			change, checked := changes[row.VariantID]
			if !checked {
				if row.Marketplace.WB.StaleLinkID == "" && (row.PriceMode != "manual" || row.Marketplace.WB.PublicationPaused || row.Marketplace.WB.ReplaceLink) {
					continue
				}
				if e := tx.QueryRow(ctx, "SELECT base_price_minor FROM product_variants WHERE id=$1 AND product_id=$2", row.VariantID, pid).Scan(&change.SitePriceMinor); e != nil {
					return nil, e
				}
				change.VariantID = row.VariantID
			}
			change.ExcludedChannels = []string{}
			for ch, config := range map[string]EditorChannel{"wb": row.Marketplace.WB, "ozon": row.Marketplace.Ozon, "flowwow": row.Flowwow} {
				excluded := slices.Contains(row.PriceSyncExcluded, ch)
				if row.PriceMode == "manual" {
					excluded = ch != "wb" || slices.Contains(in.PreserveManualWB, row.VariantID)
				}
				if config.PublicationPaused || config.ReplaceLink || excluded {
					change.ExcludedChannels = append(change.ExcludedChannels, ch)
				}
			}
			wb := row.Marketplace.WB
			if wb.StaleLinkID != "" {
				if wb.PublicationPaused || !wb.ReplaceLink || wb.Article == nil || *wb.Article == "" {
					return nil, ErrInvalidInput
				}
				change.WBRecovery = &WBPriceRecovery{PreviousID: wb.StaleLinkID, Article: *wb.Article, TargetID: wb.ExistingID}
				change.CheckWBPrice = true
			}
			if row.PriceMode == "manual" && (change.WBRecovery != nil || !slices.Contains(change.ExcludedChannels, "wb")) {
				n, e := strconv.ParseFloat(row.WBPrice, 64)
				if e == nil && n > 0 {
					amt, e := money.Minor(n)
					if e != nil {
						return nil, e
					}
					change.WBPriceMinor = &amt
				}
			}
			changes[row.VariantID] = change
		}
	}
	items := make([]RetailPriceChange, 0, len(changes))
	for _, change := range changes {
		items = append(items, change)
	}
	actual, e := retailTargets(ctx, tx, pid, items, r.editorPublicationMode)
	if e != nil {
		return nil, e
	}
	if len(actual) == 0 && in.PriceApproval == "" {
		return nil, nil
	}
	if len(frozen) != len(actual) {
		return nil, fmt.Errorf("%w: повторите расчёт и подтвердите цены площадок", ErrInvalidInput)
	}
	for _, a := range actual {
		if !slices.ContainsFunc(frozen, func(f frozenSellerPrice) bool {
			sameRecovery := f.WBRecovery == nil && a.WBRecovery == nil || f.WBRecovery != nil && a.WBRecovery != nil && *f.WBRecovery == *a.WBRecovery
			return sameRecovery && f.VariantID == a.VariantID && f.Channel == a.Channel && f.Target == a.Target && f.Offer == a.Offer && f.Retail == a.Retail && (f.ManualWBMinor == nil && a.ManualWBMinor == nil || f.ManualWBMinor != nil && a.ManualWBMinor != nil && *f.ManualWBMinor == *a.ManualWBMinor)
		}) {
			return nil, fmt.Errorf("%w: вариант или связь с площадкой изменились", ErrInvalidInput)
		}
	}
	for i := range frozen {
		f := &frozen[i]
		if f.WBRecovery == nil && f.ManualWBMinor == nil {
			f.Automatic = true
		}
	}
	return frozen, nil
}
func (r *PostgresRepository) queueEditorPrices(ctx context.Context, tx pgx.Tx, actor Actor, pid int64, rows []frozenSellerPrice) error {
	for _, f := range rows {
		if f.UnavailableWB || f.DeferredRead {
			continue
		}
		now := f
		if err := fillSellerCalculation(ctx, tx, &now, nil); err != nil {
			return err
		}
		if now.Amount != f.Amount || now.Compare != f.Compare || now.NextMinor != f.NextMinor {
			return fmt.Errorf("%w: расчёт изменился, повторите проверку цен", ErrInvalidInput)
		}
		if f.Channel == "flowwow" {
			if _, e := tx.Exec(ctx, "UPDATE catalog_editor_remote_links SET editor_managed_price=true WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2 AND remote_id=$3 AND offer_id=$4", f.VariantID, r.editorPublicationMode, f.Target, f.Offer); e != nil {
				return e
			}
		}
		if f.Amount == 0 || (f.NextMinor == f.PreviousMinor && !(f.Automatic && (f.SellerProtection || f.SellerFieldsChanged))) || f.WBRecovery != nil && f.Target == "" {
			continue
		}
		req := ce.Request{Action: "price", ProductID: pid, VariantID: f.VariantID, PriceMinor: f.Retail, ExistingID: f.Offer, Price: &ce.PriceRequest{SellerProtection: f.SellerProtection && f.Automatic, Automatic: f.Automatic, AfterContent: true, TargetID: f.Target, PriceMinor: f.Amount, PreviousMinor: &f.PreviousMinor, FlowwowShop: f.Shop, FlowwowCategory: f.Category}}
		if f.Channel != "flowwow" {
			req.Price.CompareAtMinor = &f.Compare
		}
		origin := "formula"
		if f.ManualWBMinor != nil {
			origin = "explicit"
		}
		var reason string
		var err error
		if f.WBRecovery != nil {
			req.Price.WBPreviousLinkID = f.WBRecovery.PreviousID
			// The confirmed target is verified again after the content worker binds it.
		} else {
			reason, err = ce.PriceSnapshotCurrent(ctx, tx, req, f.Channel, r.editorPublicationMode, origin)
		}
		if err != nil {
			return err
		}
		if reason != "" {
			return fmt.Errorf("%w: %s", ErrInvalidInput, reason)
		}
		if _, err = queueConfirmedMarketplacePrice(ctx, tx, actor, req, f.Channel, r.editorPublicationMode, origin); err != nil {
			return err
		}
	}
	return nil
}
func queueConfirmedMarketplacePrice(ctx context.Context, tx pgx.Tx, actor Actor, req ce.Request, channel, mode, origin string) (int64, error) {
	var id int64
	target := req.Price.TargetID
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", mode+":"+channel+":"+target); err != nil {
		return 0, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return 0, err
	}
	// Only an independently recalculated automatic command may replace an
	// exhausted price comparison. Never replay a lost reply or a promotion operation.
	if req.Price.Automatic && (channel == "wb" || channel == "ozon") && origin == "formula" {
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now(),
 message='После повторного чтения площадки заменено текущим расчётом сайта'
 WHERE execution_mode=$1 AND channel=$2 AND target_id=$3 AND variant_id=$4 AND product_id=$5
 AND price_origin='formula' AND status='needs_attention' AND approved_at IS NOT NULL
 AND updated_at < now()-interval '1 hour' AND progress->>'stage'='price-verify'
 AND COALESCE(progress->>'ambiguous','false')='false' AND (progress->>'checks')::int >= 90
 AND COALESCE(payload#>>'{price,sellerProtection}','false')='false'
 AND message LIKE 'Площадка продолжает возвращать другую цену или скидку после отправки.%'`, mode, channel, target, req.VariantID, req.ProductID); err != nil {
			return 0, err
		}
	}
	// A fresh card save can replace an automatic command that has never been sent.
	if actor.CustomerID != 0 {
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now(),message='Заменено сохранением карточки'
 WHERE execution_mode=$1 AND channel=$2 AND target_id=$3 AND variant_id=$4 AND status='queued'
 AND progress='{}' AND attempts=0 AND payload#>>'{price,automatic}'='true' AND payload<>$5::jsonb`, mode, channel, target, req.VariantID, raw); err != nil {
			return 0, err
		}
	}
	var identical bool
	err = tx.QueryRow(ctx, `SELECT id, payload=$4::jsonb AND price_origin=$5
		FROM catalog_editor_price_publications WHERE execution_mode=$1 AND channel=$2 AND target_id=$3
			AND status IN ('queued','processing','needs_attention')`, mode, channel, target, raw, origin).Scan(&id, &identical)
	if err == nil {
		if identical {
			return id, nil
		}
		return 0, fmt.Errorf("%w: предыдущая цена %s ещё проверяется", ErrInvalidInput, channel)
	}
	if err != pgx.ErrNoRows {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',message='Заменено подтверждённой ценой',updated_at=NOW()
		WHERE variant_id=$1 AND channel=$2 AND target_id=$3 AND status='draft'`, req.VariantID, channel, target); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO catalog_editor_price_publications
		(product_id,variant_id,channel,target_id,expected_site_price_minor,price_minor,compare_at_minor,payload,fingerprint,price_origin,
		 created_by,status,execution_mode,approved_by,approved_at,next_attempt_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,encode(sha256(convert_to($8::jsonb::text,'UTF8')),'hex'),$9,NULLIF($10::bigint,0),'queued',$11,NULLIF($10::bigint,0),NOW(),NOW())
		RETURNING id`, req.ProductID, req.VariantID, channel, target, req.PriceMinor, req.Price.PriceMinor, req.Price.CompareAtMinor, raw, origin, actor.CustomerID, mode).Scan(&id)
	if err != nil {
		return 0, err
	}
	audit := map[string]any{"channel": channel, "targetId": target, "priceMinor": req.Price.PriceMinor}
	return id, insertAudit(ctx, tx, actor, "editor.price.approve", "editor_price", fmt.Sprint(id), nil, audit)
}

// A card save authorizes the site retail price on its linked Saby size. This
// also adopts current drafts left by the former separate price approval button.
func (r *PostgresRepository) queueSavedSabyPrices(ctx context.Context, tx pgx.Tx, actor Actor, productID int64) error {
	mode := r.editorPublicationMode
	if !Can(actor.Role, PermissionProductsManage) || (mode != "mock" && mode != "live") || (mode == "live" && r.priceChannelsConfigured != nil && !r.priceChannelsConfigured["saby"]) {
		return nil
	}
	// A prepared proposal for an old price, code, variant or native identity
	// must never be repurposed for a different listing.
	rows, err := tx.Query(ctx, `SELECT DISTINCT v.id,v.saby_id,n.code,v.base_price_minor
        FROM catalog_editor_price_publications j
        JOIN product_variants v ON v.id=j.variant_id AND v.product_id=j.product_id AND v.archived_at IS NULL
        JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
        WHERE j.product_id=$1 AND j.channel='saby' AND j.status='draft'
          AND j.target_id=n.code AND v.base_price_minor>0 AND j.price_minor=v.base_price_minor
          AND j.expected_site_price_minor=v.base_price_minor AND j.payload->>'sabyId'=v.saby_id
          AND j.fingerprint=encode(sha256(convert_to(j.payload::text,'UTF8')),'hex')
          AND j.payload->>'action'='price' AND j.payload->>'productId'=v.product_id::text AND j.payload->>'variantId'=v.id::text
          AND j.payload#>>'{price,targetId}'=j.target_id AND j.payload#>>'{price,priceMinor}'=v.base_price_minor::text
        ORDER BY n.code,v.id`, productID)
	if err != nil {
		return err
	}
	requests, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ce.Request, error) {
		req := ce.Request{ProductID: productID, Action: "price", Price: &ce.PriceRequest{AfterContent: true}}
		err := row.Scan(&req.VariantID, &req.SabyID, &req.Price.TargetID, &req.PriceMinor)
		req.Price.PriceMinor = req.PriceMinor
		return req, err
	})
	if err != nil {
		return err
	}
	for _, req := range requests {
		// A second Save can replace a queued price only while no worker has
		// ever claimed it. The shared target lock serializes manual approvals.
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, mode+":saby:"+req.Price.TargetID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',
           message='Заменено новой ценой при сохранении карточки',updated_at=now()
           WHERE product_id=$1 AND variant_id=$2 AND channel='saby' AND execution_mode=$3 AND target_id=$4
             AND status='queued' AND attempts=0 AND progress='{}'::jsonb AND payload#>>'{price,afterContent}'='true'
             AND expected_site_price_minor<>$5`, productID, req.VariantID, mode, req.Price.TargetID, req.PriceMinor); err != nil {
			return err
		}
		if _, err = queueConfirmedMarketplacePrice(ctx, tx, actor, req, "saby", mode, "explicit"); err != nil {
			return err
		}
		// The helper may have reused an identical active job (A → B → A).
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET status='superseded',updated_at=now()
          WHERE variant_id=$1 AND channel='saby' AND target_id=$2 AND status='draft' AND price_minor=$3`, req.VariantID, req.Price.TargetID, req.PriceMinor); err != nil {
			return err
		}
	}
	return nil
}

// A new deliberate Save resumes the latest previously approved price for this
// channel. A job that may have reached the provider resumes verification only.
func (r *PostgresRepository) retryEditorPrices(ctx context.Context, tx pgx.Tx, pid int64) error {
	_, err := tx.Exec(ctx, `WITH latest AS (
 SELECT DISTINCT ON(j.variant_id,j.channel) j.id,j.variant_id,j.channel,j.status,j.progress,j.expected_site_price_minor
 FROM catalog_editor_price_publications j JOIN product_variants v ON v.id=j.variant_id AND v.product_id=$1 AND v.archived_at IS NULL
 WHERE j.execution_mode=$2 AND j.approved_at IS NOT NULL AND j.payload#>>'{price,afterContent}'='true'
 ORDER BY j.variant_id,j.channel,j.approved_at DESC,j.id DESC
 )
 UPDATE catalog_editor_price_publications j SET status='queued',next_attempt_at=now(),attempts=0,claim_token='',lease_until=NULL,
 progress=CASE WHEN (latest.progress->>'ambiguous')='true' OR latest.progress->>'stage'='price-verify'
 THEN latest.progress||'{"stage":"price-verify","checks":0,"ambiguous":true}'::jsonb ELSE '{}'::jsonb END
 FROM latest JOIN product_variants v ON v.id=latest.variant_id WHERE j.id=latest.id AND latest.status IN ('failed','needs_attention') AND v.base_price_minor=latest.expected_site_price_minor
 AND (latest.progress->>'stage' IN ('price-rejected','price-verify') OR latest.progress->>'ambiguous'='true')
 AND (latest.progress->>'stage'='price-verify' OR latest.progress->>'ambiguous'='true' OR (
   NOT EXISTS(SELECT 1 FROM catalog_editor_plans ep CROSS JOIN LATERAL jsonb_array_elements(ep.config->'variants') cfg
     WHERE ep.product_id=v.product_id AND cfg->>'variantId'=v.id::text AND
      (CASE WHEN j.channel='flowwow' THEN cfg->'flowwow' ELSE cfg->'marketplace'->j.channel END)->>'publicationPaused'='true')
   AND NOT EXISTS(SELECT 1 FROM catalog_editor_publications pub WHERE pub.variant_id=v.id AND pub.channel=j.channel
    AND pub.execution_mode=j.execution_mode AND pub.payload->>'action' IN ('link','resolve') AND pub.status IN ('prepared','queued','processing','needs_attention','failed'))
   AND ((j.channel='saby' AND j.payload->>'sabyId'=v.saby_id AND EXISTS(
       SELECT 1 FROM saby_nomenclature n WHERE n.saby_id=v.saby_id AND n.missing_since IS NULL AND n.code=j.target_id))
    OR (j.channel<>'saby' AND EXISTS(SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=j.channel
       AND l.execution_mode=j.execution_mode AND CASE WHEN j.channel='ozon' THEN l.offer_id ELSE l.remote_id END=j.target_id))
    OR (NOT EXISTS(SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=j.channel AND l.execution_mode=j.execution_mode)
       AND EXISTS(SELECT 1 FROM canonical_product_directory cd WHERE cd.variant_id=v.id AND
          (CASE WHEN j.channel='ozon' THEN cd.ozon_articles WHEN j.channel='wb' THEN
             CASE WHEN cardinality(cd.wb_nm_ids)>0 THEN cd.wb_nm_ids ELSE cd.wb_articles END ELSE ARRAY[]::text[] END)=ARRAY[j.target_id])))))
 AND NOT EXISTS(SELECT 1 FROM catalog_editor_price_publications other WHERE other.id<>j.id AND other.target_id=j.target_id AND other.execution_mode=j.execution_mode AND other.channel=j.channel AND other.status IN ('queued','processing','needs_attention'))`, pid, r.editorPublicationMode)
	return err
}
