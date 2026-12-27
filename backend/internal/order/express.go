package order

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"strings"
	"time"
)

type ExpressInput struct {
	Quote integration.ExpressQuote `json:"quote"`
	Unit  string                   `json:"unit"`
}
type QuoteInput struct {
	Address string      `json:"address"`
	Minutes int         `json:"minutes"`
	Items   []ItemInput `json:"items"`
}

func (s *Service) ExpressEnabled() bool { return s.express.Enabled() }
func (s *Service) ExpressQuote(ctx context.Context, in QuoteInput) (integration.ExpressQuote, error) {
	var empty integration.ExpressQuote
	count := 0
	for _, i := range in.Items {
		if i.Quantity < 1 || i.Quantity > 100 || len(i.ID) > 160 {
			return empty, invalid("Проверьте состав корзины")
		}
		count += i.Quantity
	}
	if count == 0 || count > 100 {
		return empty, invalid("Проверьте состав корзины")
	}
	items, err := loadCheckoutItems(ctx, s.pool, mergeItems(in.Items), 0)
	if err != nil {
		return empty, invalid("Обновите корзину и повторите расчёт")
	}
	box, ok := shippingBox(items)
	if !ok {
		return empty, invalid("Для этого заказа пока нет габаритов упаковки")
	}
	return s.express.Quote(ctx, in.Address, box, in.Minutes)
}

type DispatchInput struct {
	Action  string `json:"action"`
	Price   int64  `json:"feeKopecks"`
	Version int    `json:"version"`
	Claim   string `json:"claim"`
}
type DispatchState struct {
	Paid    int64     `json:"paidFee"`
	Claim   string    `json:"claim"`
	Status  string    `json:"status"`
	Price   int64     `json:"feeKopecks"`
	Version int       `json:"version"`
	Due     time.Time `json:"due"`
}

func (s *Service) Dispatch(ctx context.Context, id int64, in DispatchInput) (DispatchState, error) {
	var state DispatchState
	var q integration.ExpressQuote
	var key, name, phone, unit, address, status, pay string
	var subtotal float64
	var accepted bool
	err := s.pool.QueryRow(ctx, `SELECT y.quote,y.unit,y.request_key,COALESCE(y.claim_id,''),y.accepted,o.customer_name,o.phone,o.subtotal,o.address,o.status,o.payment_status FROM yandex_express y JOIN orders o ON o.id=y.order_id WHERE o.id=$1 AND o.delivery_method='yandex'`, id).Scan(&q, &unit, &key, &state.Claim, &accepted, &name, &phone, &subtotal, &address, &status, &pay)
	if err != nil {
		return state, invalid("Заявка не найдена")
	}
	state.Due = q.Due
	state.Paid = q.Fee
	if in.Action != "info" && (status != "ready" || pay != "paid" || accepted || address != strings.TrimSpace(q.Label()+" "+unit) || time.Now().After(q.To)) {
		return state, invalid("Проверьте оплату, готовность, время и адрес заказа")
	}
	if state.Claim == "" {
		if in.Action == "info" {
			state.Status = "new"
			return state, nil
		}
		if in.Action != "prepare" {
			return state, invalid("Сначала рассчитайте доставку")
		}
		// The request key survives timeouts and concurrent clicks. Creation never starts driver search.
		c, err := s.express.Prepare(ctx, key, q, name, phone, unit, subtotal)
		if err != nil {
			return state, err
		}
		tag, err := s.pool.Exec(ctx, `UPDATE yandex_express SET claim_id=$2 WHERE order_id=$1 AND (claim_id IS NULL OR claim_id=$2)`, id, c.ID)
		if err != nil || tag.RowsAffected() != 1 {
			return state, integration.ErrExpress
		}
		state.Claim = c.ID
	}
	c, err := s.express.Claim(ctx, state.Claim)
	if err != nil {
		return state, err
	}
	state.Status = c.Status
	state.Price = c.Price()
	state.Version = c.Version
	if in.Action == "accept" {
		if in.Price != state.Price || in.Version != c.Version || in.Claim != c.ID || c.Status != "ready_for_approval" || state.Price == 0 {
			return state, invalid("Условия изменились. Обновите заявку")
		}
		// Reserve before the paid operation. A timeout requires reconciliation, never blind retry.
		tag, err := s.pool.Exec(ctx, `UPDATE yandex_express y SET accepted=true FROM orders o WHERE y.order_id=o.id AND o.id=$1 AND y.claim_id=$2 AND NOT y.accepted AND o.status='ready' AND o.payment_status='paid' AND o.address=$3`, id, c.ID, address)
		if err != nil || tag.RowsAffected() != 1 {
			return state, invalid("Проверьте заказ и статус вызова")
		}
		if err = s.express.Accept(ctx, c); err != nil {
			return state, errors.New("Результат не подтверждён. Проверьте заявку в кабинете Яндекса до любых повторных действий")
		}
		state.Status = "accepted"
		state.Price = 0
	} else if accepted && state.Status == "ready_for_approval" {
		state.Status = "checking"
		state.Price = 0
	}
	if accepted || state.Status == "accepted" {
		if link := s.express.Tracking(ctx, c.ID); link != "" {
			_, _ = s.pool.Exec(ctx, `UPDATE yandex_express SET tracking=$2 WHERE order_id=$1`, id, link)
		}
	}
	return state, nil
}
