package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
)

// EditorPublisher keeps price-only operations in the editor's gated publication
// process without giving them permission to create or rebind a remote card.
type EditorPublisher struct {
	Cards  ce.Publisher
	Prices *EditorPricePublisher
}

func (p *EditorPublisher) Advance(ctx context.Context, ch string, r ce.Request, s ce.Progress) (ce.Result, error) {
	if r.Action == "price" {
		return p.Prices.Advance(ctx, ch, r, s)
	}
	return p.Cards.Advance(ctx, ch, r, s)
}

type editorAvitoPrices interface {
	Configured() bool
	UpdatePrice(context.Context, string, float64) error
	ReadPrice(context.Context, string) (int64, error)
}
type EditorPricePublisher struct {
	Flowwow      *FlowwowClient
	Marketplaces *MarketplaceExecutor
	Saby         *SabyClient
	Avito        editorAvitoPrices
	Mock         bool
}
type editorPriceState struct {
	SabyBasePriceIncluded bool            `json:"sabyBasePriceIncluded,omitempty"`
	OperationID           string          `json:"operationId,omitempty"`
	PreparedData          json.RawMessage `json:"preparedData,omitempty"`
	PreparedHash          string          `json:"preparedHash,omitempty"`
	BaselineHash          string          `json:"baselineHash,omitempty"`
	RequestHash           string          `json:"requestHash,omitempty"`
}

func (p *EditorPricePublisher) Advance(ctx context.Context, ch string, r ce.Request, s ce.Progress) (ce.Result, error) {
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	if ce.SabyArchivePaused(ch, r.VariantID) {
		return result("superseded", ce.SabyArchiveMessage)
	}
	if p == nil || r.Action != "price" || r.Price == nil || r.Price.TargetID == "" || r.Price.PriceMinor <= 0 {
		return ce.Result{}, errors.New("Нет подтверждённой цены или существующей связи площадки")
	}
	if ch == "flowwow" {
		if p.Flowwow == nil {
			return priceUnavailable(s, "Ключ Flowwow не настроен")
		}
		return p.Flowwow.advancePrice(ctx, r, s)
	}
	if r.Price.SellerProtection {
		if !r.Price.Automatic || p.Marketplaces == nil || !p.Marketplaces.Configured(ch) {
			return priceUnavailable(s, "Автоматическая защита цены недоступна")
		}
		return p.advanceSellerProtection(ctx, ch, r, s)
	}
	if ch == "wb" && r.Price.Automatic && r.Price.PreviousMinor == nil {
		return result("needs_attention", "Нет подтверждённой предыдущей цены WB")
	}
	if r.Price.PreviousMinor != nil && (s.Stage == "" || s.Stage == "price-send") {
		got, e := p.ReadSellerPrice(ctx, ch, r.Price.TargetID, r.ExistingID)
		if e != nil {
			var remote *remoteError
			if errors.As(e, &remote) && remote.Status == 429 && s.LockedReads < 5 {
				s.LockedReads++
				return ce.Result{Status: "queued", Progress: s, RetryAfter: time.Minute << (s.LockedReads - 1), Message: "Площадка ограничила чтение цены. Проверим автоматически."}, nil
			}
			return ce.Result{Progress: s}, e
		}
		intended := r.Price.PriceMinor
		if ch == "wb" {
			item := procurement.ActionItem{NewValue: money.Rubles(intended)}
			if r.Price.CompareAtMinor != nil {
				cmp := money.Rubles(*r.Price.CompareAtMinor)
				item.CompareAtValue = &cmp
			}
			base, discount := wbEditorPrice(item)
			intended = base * (100 - discount)
		}
		var compare int64
		if r.Price.CompareAtMinor != nil {
			compare = *r.Price.CompareAtMinor
		}
		if got.Minor == intended && !(r.Price.Automatic && r.Price.CompareAtMinor != nil && got.SellerFieldsDiffer(ch, r.Price.PriceMinor, compare)) {
			s.Stage = "done"
			return result("synced", "Цена площадки уже совпадает")
		}
		if got.Minor != *r.Price.PreviousMinor {
			s.Stage = "price-rejected"
			return result("failed", "Цена площадки изменилась после предварительного расчёта")
		}
	}
	if ch != "wb" && ch != "ozon" && ch != "saby" && ch != "avito" {
		return ce.Result{}, errors.New("Неподдерживаемый канал цены")
	}
	if p.Mock && (ch == "saby" || ch == "avito") {
		s.Stage = "done"
		return result("synced", "Локальная проверка цены; внешняя площадка не изменялась")
	}
	var state editorPriceState
	if len(s.Native) > 0 && json.Unmarshal(s.Native, &state) != nil {
		return result("needs_attention", "Повреждено подтверждение цены. Повторная отправка запрещена")
	}
	save := func() { s.Native, _ = json.Marshal(state) }
	if s.Stage == "" {
		s.Stage = "price-send"
		return result("queued", "Цена подготовлена. Ожидает отправки после сохранения задания")
	}
	if s.Stage == "done" {
		return result("synced", "Цена площадки проверена")
	}
	if ch == "saby" {
		return p.advanceSabyPrice(ctx, r, s, state)
	}
	if ch == "avito" {
		if p.Avito == nil || !p.Avito.Configured() {
			return priceUnavailable(s, "Ключи Avito не настроены")
		}
		if s.Stage == "price-send" {
			s.Stage = "price-verify"
			if err := p.Avito.UpdatePrice(ctx, r.Price.TargetID, money.Rubles(r.Price.PriceMinor)); err != nil {
				s.Ambiguous = true
				return result("queued", "Ответ Avito не подтверждён. Проверяем цену без повторной отправки")
			}
			return result("queued", "Цена Avito отправлена. Проверяем объявление")
		}
		got, err := p.Avito.ReadPrice(ctx, r.Price.TargetID)
		if err == nil && got == ((r.Price.PriceMinor+50)/100)*100 {
			s.Stage = "done"
			s.Ambiguous = false
			return result("synced", "Цена объявления Avito подтверждена")
		}
		s.Checks++
		if s.Checks >= 90 {
			return result("needs_attention", "Avito не подтвердил цену. Повторная отправка не выполнялась")
		}
		return result("queued", "Ожидаем подтверждения цены Avito")
	}
	if p.Marketplaces == nil || !p.Marketplaces.Configured(ch) {
		return priceUnavailable(s, "Ключи площадки не настроены")
	}
	item := procurement.ActionItem{Channel: ch, ExternalArticle: r.Price.TargetID, NewValue: money.Rubles(r.Price.PriceMinor), Attempts: s.Checks}
	if r.Price.CompareAtMinor != nil {
		v := money.Rubles(*r.Price.CompareAtMinor)
		item.CompareAtValue = &v
	}
	if s.Stage == "price-send" {
		execution, err := p.Marketplaces.Execute(ctx, item)
		state.OperationID = execution.ExternalOperationID
		if state.OperationID == "" {
			state.OperationID = "readback"
		}
		save()
		s.Stage = "price-verify"
		if err != nil {
			var remote *remoteError
			if execution.ExternalOperationID == "" && errors.As(err, &remote) && remote.Status == 429 && s.Checks < 5 {
				s.Stage = "price-send"
				s.Checks++
				s.Native = nil
				return ce.Result{Status: "queued", Progress: s, RetryAfter: time.Minute << (s.Checks - 1), Message: "Площадка ограничила частоту запросов. Повторим отправку цены автоматически."}, nil
			}
			if execution.ExternalOperationID == "" || errors.As(err, &remote) && remote.Status >= 400 && remote.Status < 500 {
				s.Stage = "price-rejected"
				state.OperationID = ""
				save()
				return ce.Result{Progress: s, Status: "failed", Message: safeRemoteMessage(err.Error())}, nil
			}
			s.Ambiguous = true
		}
		return result("queued", "Цена отправлена. Проверяем цену и скидку без повторной отправки")
	}
	// Always reconcile directly against the seller's actual tuple. An accepted
	// task or equal effective price alone cannot prove the discount/old_price.
	difference, err := p.marketplacePriceDifference(ctx, ch, item)
	if err == nil && difference == "" {
		s.Stage = "done"
		s.Ambiguous = false
		return result("synced", "Цена и скидка площадки подтверждены")
	}
	// When the actual tuple differs, use a positive WB receipt to distinguish
	// an explicit rejection from ongoing processing or a missing history entry.
	if id, parseErr := strconv.ParseInt(state.OperationID, 10, 64); ch == "wb" && id > 0 && parseErr == nil && s.Checks%5 == 0 {
		status, historyErr := p.Marketplaces.wbPriceTaskStatus(ctx, id)
		if historyErr == nil && (status == 4 || status == 5 || status == 6) {
			s.Stage = "price-rejected"
			return result("failed", fmt.Sprintf("Wildberries завершил загрузку цены №%d со статусом %d. Запрошенная цена и скидка не подтверждены.", id, status))
		}
	}
	s.Checks++
	if s.Checks >= 90 {
		if err != nil {
			return result("needs_attention", "Не удалось прочитать цену и скидку после отправки: "+safeRemoteMessage(err.Error()))
		}
		return result("needs_attention", "Площадка продолжает возвращать другую цену или скидку после отправки. "+difference)
	}
	return result("queued", "Ожидаем применения цены и скидки площадки")
}
func wbEditorPrice(item procurement.ActionItem) (int64, int64) {
	var compare int64
	if item.CompareAtValue != nil {
		compare = int64(math.Round(*item.CompareAtValue * 100))
	}
	return procurement.WildberriesPriceFields(int64(math.Round(item.NewValue*100)), compare)
}
func (executor *MarketplaceExecutor) verifyWBPriceTuple(ctx context.Context, target string, base, discount int64) (bool, error) {
	card, err := executor.readWBPriceCard(ctx, target)
	return card.priceDifference(base, discount, base*(100-discount)) == "", err
}

func (p *EditorPricePublisher) marketplacePriceDifference(ctx context.Context, ch string, item procurement.ActionItem) (string, error) {
	if ch == "wb" {
		base, discount := wbEditorPrice(item)
		card, err := p.Marketplaces.readWBPriceCard(ctx, item.ExternalArticle)
		diff := card.priceDifference(base, discount, base*(100-discount))
		if diff != "" {
			diff += fmt.Sprintf(". Ожидаем базовую цену %d ₽ и скидку %d%%.", base, discount)
		}
		return diff, err
	}
	price, old, e := p.Marketplaces.readEditorOzonPrice(ctx, item.ExternalArticle)
	if e != nil {
		return "", e
	}
	expectedOld := float64(0)
	if item.CompareAtValue != nil && *item.CompareAtValue > item.NewValue {
		expectedOld = *item.CompareAtValue
	}
	if math.Abs(price-item.NewValue) < .01 && math.Abs(old-expectedOld) < .01 {
		return "", nil
	}
	return fmt.Sprintf("На Ozon цена %.2f ₽, до скидки %.2f ₽. Ожидаем %.2f ₽ и %.2f ₽ соответственно.", price, old, item.NewValue, expectedOld), nil
}
func (e *MarketplaceExecutor) readEditorOzonPrice(ctx context.Context, offer string) (float64, float64, error) {
	price, old, err := e.ozonSellerPriceFields(ctx, offer)
	return money.Rubles(price.Minor), old, err
}

func (e *MarketplaceExecutor) ozonSellerPriceFields(ctx context.Context, offer string) (ce.SellerPrice, float64, error) {
	var out struct {
		Items []struct {
			ProductID int64  `json:"product_id"`
			Offer     string `json:"offer_id"`
			Price     struct {
				Price    marketplaceNumber  `json:"price"`
				Promo    marketplaceNumber  `json:"marketing_seller_price"`
				Minimum  marketplaceNumber  `json:"min_price"`
				Enabled  *bool              `json:"min_price_for_auto_actions_enabled"`
				Currency string             `json:"currency_code"`
				Old      *marketplaceNumber `json:"old_price"`
			} `json:"price"`
		} `json:"items"`
	}
	body := map[string]any{"filter": map[string]any{"offer_id": []string{offer}, "visibility": "ALL"}, "limit": 100, "cursor": ""}
	if err := e.requestRead(ctx, http.MethodPost, e.ozonBase+"/v5/product/info/prices", body, map[string]string{"Client-Id": e.ozonClientID, "Api-Key": e.ozonAPIKey}, &out); err != nil {
		return ce.SellerPrice{}, 0, err
	}
	for _, item := range out.Items {
		if item.Offer == offer && float64(item.Price.Price) > 0 {
			if item.Price.Currency != "" && item.Price.Currency != "RUB" {
				return ce.SellerPrice{}, 0, errors.New("У товара Ozon другая валюта")
			}
			base, baseErr := money.Exact(float64(item.Price.Price))
			promo, promoErr := money.Exact(float64(item.Price.Promo))
			minimum, minErr := money.Exact(float64(item.Price.Minimum))
			if baseErr != nil || promoErr != nil || minErr != nil || promo < 0 || minimum < 0 {
				return ce.SellerPrice{}, 0, errors.New("Ozon вернул некорректную цену продавца")
			}
			price := ce.SellerPrice{Minor: base, PromotionMinor: promo, OzonProductID: item.ProductID, OzonMinimumMinor: minimum, OzonMinimumEnabled: item.Price.Enabled}
			if item.Price.Old == nil {
				return price, 0, nil
			}
			old, err := money.Exact(float64(*item.Price.Old))
			if err != nil || old < 0 {
				return ce.SellerPrice{}, 0, errors.New("Ozon вернул некорректную цену до скидки")
			}
			price.OzonOldMinor = &old
			return price, float64(*item.Price.Old), nil
		}
	}
	return ce.SellerPrice{}, 0, fmt.Errorf("Не найдена цена существующего артикула Ozon")
}

// A missing capability before HTTP is a known rejection. Keep an already
// ambiguous receipt read-only when credentials disappear between deployments.
func priceUnavailable(s ce.Progress, message string) (ce.Result, error) {
	if s.Stage == "price-verify" || s.Ambiguous {
		return ce.Result{Progress: s}, errors.New(message)
	}
	s.Stage = "price-rejected"
	return ce.Result{Progress: s, Status: "failed", Message: message}, nil
}

func (p *EditorPricePublisher) VerifyWBRecovery(ctx context.Context, previous, article, target string) error {
	if p.Marketplaces == nil || !p.Marketplaces.Configured("wb") {
		return errors.New("Нет доступа к Wildberries")
	}
	reader := CatalogPublisher{Executor: p.Marketplaces}
	found, err := reader.findLinkedWBCard(ctx, previous, article)
	if err != nil {
		return err
	}
	if found == nil && target == "" || found != nil && target != "" && found.ids.ProductID == target && found.ids.OfferID == article {
		return nil
	}
	return errors.New("Карточка по этому артикулу изменилась. Откройте редактор заново")
}

func (c *FlowwowClient) sellerPrice(card FlowwowProduct, offer string) (ce.SellerPrice, error) {
	if card.IsArchived || offer == "" || card.OfferID != offer {
		return ce.SellerPrice{}, errors.New("Карточка Flowwow не соответствует активной связи")
	}

	value, err := strconv.ParseFloat(card.Price, 64)
	minor, amountErr := money.Minor(value)
	if err != nil || amountErr != nil || minor <= 0 || card.Currency != "" && card.Currency != "RUB" {
		return ce.SellerPrice{}, errors.New("Flowwow не вернул подтверждённую цену в рублях")
	}
	if card.Discount != "" && !flowwowPriceEqual(card.Discount, 0) {
		discount, e := strconv.ParseInt(card.Discount, 10, 64)
		if e != nil || discount < 0 || discount >= 100 {
			return ce.SellerPrice{}, errors.New("Flowwow вернул неизвестную скидку товара")
		}
		minor = (minor*(100-discount) + 50) / 100
	}
	return ce.SellerPrice{Minor: minor, Shop: c.ShopID(), Category: card.SubCategoryID}, nil
}

// ReadFlowwowSellerPrices reads linked cards in bounded batches. Missing,
// ambiguous, discounted and mismatched cards have no usable seller price.
func (p *EditorPricePublisher) ReadFlowwowSellerPrices(ctx context.Context, targets map[string]string) (map[string]ce.SellerPrice, error) {
	if p.Flowwow == nil {
		return nil, errors.New("Нет доступа к ценам Flowwow")
	}
	var ids []int64
	for target, offer := range targets {
		id, err := strconv.ParseInt(target, 10, 64)
		if err == nil && id > 0 && strconv.FormatInt(id, 10) == target && offer != "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	prices := make(map[string]ce.SellerPrice, len(ids))
	for batch := range slices.Chunk(ids, 50) {
		cards, total, err := p.Flowwow.Products(ctx, map[string]any{"productIds": batch, "extended": true, "withArchive": true, "limit": len(batch)})
		if err != nil {
			return prices, err
		}
		if cards == nil || total != len(cards) {
			return prices, errors.New("Flowwow вернул неполный список цен")
		}
		seen := make(map[int64]bool, len(cards))
		for _, card := range cards {
			if _, ok := slices.BinarySearch(batch, card.ProductID); !ok {
				continue
			}
			target := strconv.FormatInt(card.ProductID, 10)
			if seen[card.ProductID] {
				delete(prices, target)
				continue
			}
			seen[card.ProductID] = true
			if price, err := p.Flowwow.sellerPrice(card, targets[target]); err == nil && (card.Discount == "" || flowwowPriceEqual(card.Discount, 0)) {
				prices[target] = price
			}
		}
	}
	return prices, nil
}

func (p *EditorPricePublisher) ReadSellerPrice(ctx context.Context, ch, target, offer string) (ce.SellerPrice, error) {
	var price ce.SellerPrice
	if ch == "flowwow" && p.Flowwow != nil {
		card, e := p.Flowwow.find(ctx, offer, target)
		if e != nil {
			return price, e
		}
		if card != nil && fmt.Sprint(card.ProductID) == target {
			return p.Flowwow.sellerPrice(*card, offer)
		}
	}
	if ch != "flowwow" && (p.Marketplaces == nil || !p.Marketplaces.Configured(ch)) {
		return price, errors.New("Нет доступа к ценам площадки")
	}
	if ch == "ozon" {
		price, _, err := p.Marketplaces.ozonSellerPriceFields(ctx, target)
		if err == nil && price.OzonProductID > 0 && price.OzonMinimumEnabled == nil && (price.PromotionMinor == 0 || price.PromotionMinor >= price.Minor) {
			price.OzonMinimumEnabled, err = p.Marketplaces.ozonMinimumStatus(ctx, price.OzonProductID)
		}
		return price, err
	}
	if ch == "wb" {
		card, err := p.Marketplaces.readWBPriceCard(ctx, target)
		if err != nil {
			return price, err
		}
		return card.sellerPrice()
	}
	return price, errors.New("Площадка не вернула подтверждённую цену товара")
}
