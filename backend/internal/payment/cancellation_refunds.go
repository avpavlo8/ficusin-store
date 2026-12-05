package payment

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// RefundCancellation consumes only new cancellation events. The cancellation
// commits first; its intent is replaced by durable provider requests atomically.
func (s *Service) RefundCancellation(ctx context.Context, orderID int64) (Balance, error) {
	guard, err := s.lockOrderPreparation(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	defer func() { _ = guard.Rollback(ctx) }()
	var queued bool
	if err := guard.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM order_cancellation_refunds WHERE order_id=$1)", orderID).Scan(&queued); err != nil || !queued {
		return Balance{}, err
	}
	balance, err := s.BalanceForOrder(ctx, orderID)
	if err != nil {
		return Balance{}, err
	}
	for _, previous := range balance.Refunds {
		if previous.Status == "pending" || previous.NeedsReview {
			return balance, errors.New("ожидается сверка предыдущего возврата в ЮKassa")
		}
	}
	if cents(balance.NetPaid) == 0 {
		_, err := s.pool.Exec(ctx, "DELETE FROM order_cancellation_refunds WHERE order_id=$1", orderID)
		return balance, err
	}
	if !s.Configured() {
		return balance, errors.New("оплата ЮKassa не настроена")
	}
	if balance.Refunded > 0 {
		items := make([]RefundSelection, 0, len(balance.RefundOptions))
		for _, option := range balance.RefundOptions {
			items = append(items, RefundSelection{PaymentID: option.PaymentID, ItemIndex: option.ItemIndex, Quantity: option.Quantity})
		}
		ctx = WithRefundSelections(ctx, items)
	}
	return s.refundAmountLocked(ctx, orderID, cents(balance.NetPaid), "Отмена заказа", true)
}

func (s *Service) processCancellationRefunds(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `UPDATE order_cancellation_refunds SET next_attempt_at=now()+interval '1 minute'
		WHERE order_id IN (SELECT order_id FROM order_cancellation_refunds WHERE next_attempt_at<=now()
			ORDER BY next_attempt_at, order_id LIMIT 20 FOR UPDATE SKIP LOCKED)
		RETURNING order_id`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.RefundCancellation(ctx, id); err != nil {
			s.logger.Error("process cancelled order refund", "order_id", id, "error", err)
		}
	}
	return nil
}
