package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
)

// Freeze one seller-side change per write. After a lost reply only observe its
// outcome. Independent changes resume at the initial stage with fresh local guards.
type sellerDiscountChange struct {
	Kind                        string
	ProductID, ActionID, Amount int64
}
type actionMoney struct {
	Amount   marketplaceNumber `json:"amount"`
	Currency string            `json:"currency"`
}

func (e *MarketplaceExecutor) actionPrice(ctx context.Context, action, product int64) (int64, bool, error) {
	cursor := ""
	seen := map[string]bool{}
	for {
		var page struct {
			Products []struct {
				ID    int64       `json:"id"`
				Price actionMoney `json:"action_price"`
			} `json:"products"`
			Last string `json:"last_id"`
		}
		err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v2/actions/products", map[string]any{"action_id": action, "limit": 100, "last_id": cursor}, e.ozonPriceHeaders(), &page)
		if err != nil {
			return 0, false, err
		}
		if page.Products == nil {
			return 0, false, errors.New("Ozon не подтвердил состав акции")
		}
		for _, row := range page.Products {
			if row.ID == product {
				if row.Price.Currency != "RUB" {
					return 0, false, errors.New("Нет подтверждённой акционной цены в рублях")
				}
				minor, err := money.Exact(float64(row.Price.Amount))
				if err != nil || minor <= 0 {
					return 0, false, errors.New("Некорректная акционная цена Ozon")
				}
				return minor, true, nil
			}
		}
		if page.Last == "" || len(page.Products) == 0 {
			return 0, false, nil
		}
		if seen[page.Last] {
			return 0, false, errors.New("Ozon вернул повторную страницу акции")
		}
		seen[page.Last] = true
		cursor = page.Last
	}
}
func (e *MarketplaceExecutor) ozonPriceHeaders() map[string]string {
	return map[string]string{"Client-Id": e.ozonClientID, "Api-Key": e.ozonAPIKey}
}

func (e *MarketplaceExecutor) ozonMinimumStatus(ctx context.Context, product int64) (*bool, error) {
	var out struct {
		Statuses []struct {
			ID      marketplaceNumber `json:"product_id"`
			Enabled *bool             `json:"min_price_for_auto_actions_enabled"`
		} `json:"statuses"`
	}
	body := map[string]any{"product_ids": []string{strconv.FormatInt(product, 10)}}
	if err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v1/product/action/timer/status", body, e.ozonPriceHeaders(), &out); err != nil {
		return nil, err
	}
	for _, row := range out.Statuses {
		if int64(row.ID) == product && row.Enabled != nil {
			return row.Enabled, nil
		}
	}
	return nil, errors.New("Ozon не подтвердил защиту минимальной цены")
}

func (e *MarketplaceExecutor) nextSellerDiscount(ctx context.Context, ch string, price ce.SellerPrice, target int64) (sellerDiscountChange, error) {
	var change sellerDiscountChange
	if !price.NeedsProtection(ch, target) {
		return change, nil
	}
	if ch == "wb" {
		return sellerDiscountChange{Kind: "wb-club"}, nil
	}
	if price.PromotionMinor == 0 || price.PromotionMinor >= target {
		return sellerDiscountChange{Kind: "ozon-floor", Amount: max(target, price.OzonMinimumMinor), ProductID: price.OzonProductID}, nil
	}
	if price.OzonProductID <= 0 {
		return change, errors.New("Нет подтверждённого ID товара Ozon")
	}
	var list struct {
		Result []struct {
			ID            int64 `json:"id"`
			Participating bool  `json:"is_participating"`
			Voucher       bool  `json:"is_voucher_action"`
		} `json:"result"`
	}
	if err := e.requestRead(ctx, http.MethodGet, e.ozonBase+"/v1/actions", nil, e.ozonPriceHeaders(), &list); err != nil {
		return change, err
	}
	for _, a := range list.Result {
		if !a.Participating || a.ID <= 0 {
			continue
		}
		amount, found, err := e.actionPrice(ctx, a.ID, price.OzonProductID)
		if err != nil {
			return change, err
		}
		if found && amount < target {
			kind := "ozon-action"
			if a.Voucher {
				kind = "ozon-voucher"
			}
			return sellerDiscountChange{Kind: kind, ActionID: a.ID, ProductID: price.OzonProductID, Amount: amount}, nil
		}
	}
	return change, errors.New("Цена продавца Ozon снижена, но площадка не подтвердила конкретную акцию с пониженной ценой")
}

func (p *EditorPricePublisher) advanceSellerProtection(ctx context.Context, ch string, r ce.Request, s ce.Progress) (ce.Result, error) {
	e := p.Marketplaces
	target := r.Price.PriceMinor
	if ch == "wb" {
		item := procurement.ActionItem{NewValue: money.Rubles(target)}
		if r.Price.CompareAtMinor != nil {
			cmp := money.Rubles(*r.Price.CompareAtMinor)
			item.CompareAtValue = &cmp
		}
		base, discount := wbEditorPrice(item)
		target = base * (100 - discount)
	} else if ch != "ozon" {
		return ce.Result{}, errors.New("Неизвестный канал защиты скидок")
	}
	finish := func(stage, status, message string) (ce.Result, error) {
		s.Stage = stage
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	price, err := p.ReadSellerPrice(ctx, ch, r.Price.TargetID, "")
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	var saved sellerDiscountChange
	if s.Stage != "" {
		if err = json.Unmarshal(s.Native, &saved); err != nil {
			return ce.Result{Progress: s}, err
		}
	}
	if s.Stage == "price-verify" {
		var confirmed bool
		switch saved.Kind {
		case "wb-club":
			confirmed = price.WBClubDiscount != nil && *price.WBClubDiscount == 0
		case "ozon-floor":
			confirmed = price.OzonProductID == saved.ProductID && price.OzonMinimumEnabled != nil && *price.OzonMinimumEnabled && price.OzonMinimumMinor >= target
		case "ozon-action", "ozon-voucher":
			if price.OzonProductID != saved.ProductID {
				return finish("price-verify", "needs_attention", "Изменилась связь с товаром Ozon")
			}
			amount, found, err := e.actionPrice(ctx, saved.ActionID, saved.ProductID)
			if err != nil {
				return ce.Result{Progress: s}, err
			}
			confirmed = !found || amount >= target
		default:
			return finish("price-verify", "needs_attention", "Неизвестное изменение скидки")
		}
		if !confirmed {
			s.Checks++
			if s.Checks >= 15 {
				return finish("price-verify", "needs_attention", "Площадка не подтвердила изменение скидки продавца")
			}
			return ce.Result{Progress: s, Status: "queued", RetryAfter: time.Minute}, nil
		}
		s = ce.Progress{}
		// Re-read the seller price on the next step, after the promotion has propagated.
		return ce.Result{Progress: s, Status: "queued", RetryAfter: 15 * time.Second}, nil
	}
	if price.Minor != target && !(ch == "ozon" && price.Minor > target && (price.PromotionMinor == target || r.Price.PreviousMinor != nil && price.Minor == *r.Price.PreviousMinor)) {
		return finish("price-rejected", "failed", "Изменилась цена продавца. Требуется новый расчёт")
	}
	change, err := e.nextSellerDiscount(ctx, ch, price, target)
	if err != nil {
		return finish("price-rejected", "failed", err.Error())
	}
	if change.Kind == "" {
		return finish("done", "synced", "Цена продавца подтверждена")
	}
	if s.Stage == "" || change != saved {
		s.Native, err = json.Marshal(change)
		if err != nil {
			return ce.Result{}, err
		}
		return finish("price-send", "queued", "Подготовлено изменение скидки продавца")
	}
	if s.Stage != "price-send" {
		return ce.Result{}, errors.New("Неизвестный этап защиты скидки")
	}
	path := ""
	headers := e.ozonPriceHeaders()
	var body any
	rub := strconv.FormatFloat(money.Rubles(target), 'f', 2, 64)
	switch change.Kind {
	case "wb-club":
		id, err := strconv.ParseInt(r.Price.TargetID, 10, 64)
		if err != nil || id <= 0 {
			return finish("price-rejected", "failed", "Некорректный артикул WB")
		}
		path = e.wbBase + "/api/v2/upload/task/club-discount"
		headers = map[string]string{"Authorization": e.wbToken}
		body = map[string]any{"data": []any{map[string]any{"nmID": id, "clubDiscount": 0}}}
	case "ozon-floor":
		path = e.ozonBase + "/v1/product/import/prices"
		body = map[string]any{"prices": []any{map[string]any{"offer_id": r.Price.TargetID, "currency_code": "RUB", "price": strconv.FormatFloat(money.Rubles(price.Minor), 'f', 2, 64), "min_price": strconv.FormatFloat(money.Rubles(change.Amount), 'f', 2, 64), "min_price_for_auto_actions_enabled": true}}}
	case "ozon-voucher":
		path = e.ozonBase + "/v2/actions/products/deactivate"
		body = map[string]any{"action_id": change.ActionID, "product_ids": []int64{change.ProductID}}
	case "ozon-action":
		path = e.ozonBase + "/v1/actions/products/update"
		body = map[string]any{"action_id": change.ActionID, "products": []any{map[string]any{"product_id": change.ProductID, "action_price": map[string]string{"amount": rub, "currency": "RUB"}}}}
	}
	var response json.RawMessage
	err = e.request(ctx, http.MethodPost, path, body, headers, &response)
	var remote *remoteError
	if errors.As(err, &remote) && remote.Status >= 400 && remote.Status < 500 {
		return finish("price-rejected", "failed", fmt.Sprintf("Площадка отклонила изменение: %s", safeRemoteMessage(err.Error())))
	}
	s.Ambiguous = err != nil
	return finish("price-verify", "queued", "Проверяем изменение скидки продавца")
}
