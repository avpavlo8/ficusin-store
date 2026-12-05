package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func (c *FlowwowClient) advancePrice(ctx context.Context, request ce.Request, progress ce.Progress) (ce.Result, error) {
	price := request.Price
	if price == nil || request.ExistingID == "" || mustFlowwowID(price.TargetID) <= 0 || price.PriceMinor <= 0 {
		return ce.Result{}, errors.New("Flowwow: нужна подтверждённая цена и связь карточки")
	}
	if progress.Ambiguous {
		progress.Stage = "price-verify"
	}
	done := func(stage, status, message string) (ce.Result, error) {
		progress.Stage = stage
		return ce.Result{Progress: progress, Status: status, Message: message}, nil
	}
	// One native read serves both the approved old-price check and the exact
	// target check immediately before a price-only PUT.
	stopped := func(reason string) (ce.Result, error) {
		if progress.Stage == "price-verify" || progress.Ambiguous {
			return done("price-verify", "needs_attention", reason)
		}
		return done("price-rejected", "failed", reason)
	}
	card, err := c.find(ctx, request.ExistingID, price.TargetID)
	if err != nil {
		delay, transient := flowwowPriceReadDelay(err)
		if transient {
			progress.LockedReads++
			if progress.LockedReads < 3 {
				return ce.Result{Progress: progress, Status: "queued", Message: err.Error(), RetryAfter: max(delay, time.Duration(progress.LockedReads)*time.Minute)}, nil
			}
		}
		return stopped(err.Error())
	}
	progress.LockedReads = 0
	if card == nil || card.IsArchived || card.OfferID != request.ExistingID || fmt.Sprint(card.ProductID) != price.TargetID {
		return stopped("Flowwow: проверьте связь карточки")
	}
	discounted := card.Discount != "" && !flowwowPriceEqual(card.Discount, 0)
	if discounted && !price.Automatic {
		return stopped("У Flowwow действует скидка; требуется сверка цены продавца")
	}
	if price.PreviousMinor != nil {
		got, err := c.sellerPrice(*card, request.ExistingID)
		if err != nil {
			return stopped(err.Error())
		}
		if got.Shop != price.FlowwowShop || got.Category != price.FlowwowCategory {
			return stopped("Категория или магазин Flowwow изменились")
		}
		if price.Automatic && got.Minor == price.PriceMinor {
			progress.Ambiguous = false
			return done("done", "synced", "Цена продавца Flowwow подтверждена")
		}
		if (progress.Stage == "" || progress.Stage == "price-send") && got.Minor != *price.PreviousMinor && got.Minor != price.PriceMinor {
			return stopped("Цена площадки изменилась после предварительного расчёта")
		}
	}
	if !discounted && flowwowPriceEqual(card.Price, price.PriceMinor) {
		progress.Ambiguous = false
		return done("done", "synced", "Цена Flowwow подтверждена")
	}
	switch progress.Stage {
	case "":
		return done("price-send", "queued", "Цена Flowwow подготовлена")
	case "price-send":
		fields := map[string]any{
			"offerId": request.ExistingID, "price": fmt.Sprintf("%d.%02d", price.PriceMinor/100, price.PriceMinor%100),
		}
		if price.Automatic && discounted {
			fields["discount"] = "0"
		}
		_, err := c.batch(ctx, "PUT", "prices/put", "offers", fields)
		var rejected *FlowwowValidationError
		if errors.As(err, &rejected) {
			return done("price-rejected", "failed", rejected.Message)
		}
		var httpErr *FlowwowError
		if errors.As(err, &httpErr) {
			switch httpErr.Status {
			case 429:
				progress.Checks++
				if progress.Checks >= 3 {
					return stopped(err.Error())
				}
				return ce.Result{Progress: progress, Status: "queued", Message: err.Error(), RetryAfter: max(httpErr.retryDelay, time.Duration(progress.Checks)*time.Minute)}, nil
			case 400, 401, 403, 404, 422:
				return done("price-rejected", "failed", err.Error())
			}
		}
		progress.Ambiguous = err != nil
		progress.Checks = 0
		return done("price-verify", "queued", "Проверяем цену в Flowwow")
	case "price-verify":
		progress.Checks++
		if progress.Checks >= 90 {
			return done("price-verify", "needs_attention", "Flowwow не подтвердил цену")
		}
		return done("price-verify", "queued", "Ожидаем применения цены Flowwow")
	default:
		return done(progress.Stage, "needs_attention", "Flowwow: состояние отправки цены требует проверки")
	}
}

// Called only for a products read. A timeout or a locked read is not evidence
// that the separate prices/put request was sent.
func flowwowPriceReadDelay(err error) (time.Duration, bool) {
	var httpErr *FlowwowError
	if errors.As(err, &httpErr) {
		return httpErr.retryDelay, httpErr.Status == http.StatusLocked && httpErr.Operation == "products" || httpErr.Status == http.StatusTooManyRequests || httpErr.Status == http.StatusRequestTimeout || httpErr.Status >= 500
	}
	return 0, errors.Is(err, errFlowwowNoResponse) || errors.Is(err, errFlowwowResponseRead)
}
