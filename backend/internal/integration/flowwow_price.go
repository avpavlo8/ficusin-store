package integration

import (
	"context"
	"errors"
	"fmt"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func (c *FlowwowClient) advancePrice(ctx context.Context, request ce.Request, progress ce.Progress) (ce.Result, error) {
	price := request.Price
	if price == nil || request.ExistingID == "" || mustFlowwowID(price.TargetID) <= 0 || price.PriceMinor <= 0 {
		return ce.Result{}, errors.New("Flowwow: нужна подтверждённая цена и связь карточки")
	}
	done := func(stage, status, message string) (ce.Result, error) {
		progress.Stage = stage
		return ce.Result{Progress: progress, Status: status, Message: message}, nil
	}
	card, err := c.find(ctx, request.ExistingID, price.TargetID)
	if err != nil {
		return ce.Result{}, err
	}
	if card == nil || card.IsArchived || card.OfferID != request.ExistingID || fmt.Sprint(card.ProductID) != price.TargetID {
		if progress.Stage == "price-verify" {
			return done(progress.Stage, "needs_attention", "Flowwow: после отправки не удалось подтвердить связь карточки")
		}
		return done("price-rejected", "failed", "Flowwow: проверьте связь карточки")
	}
	if flowwowPriceEqual(card.Price, price.PriceMinor) {
		progress.Ambiguous = false
		return done("done", "synced", "Цена Flowwow подтверждена")
	}
	switch progress.Stage {
	case "":
		return done("price-send", "queued", "Цена Flowwow подготовлена")
	case "price-send":
		_, err := c.batch(ctx, "PUT", "prices/put", "offers", map[string]any{
			"offerId": request.ExistingID, "price": fmt.Sprintf("%d.%02d", price.PriceMinor/100, price.PriceMinor%100),
		})
		var rejected *FlowwowValidationError
		if errors.As(err, &rejected) {
			return done("price-rejected", "failed", rejected.Message)
		}
		var httpErr *FlowwowError
		if errors.As(err, &httpErr) {
			switch httpErr.Status {
			case 429:
				return done("price-send", "queued", err.Error())
			case 400, 401, 403, 404, 422:
				return done("price-rejected", "failed", err.Error())
			}
		}
		progress.Ambiguous = err != nil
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
