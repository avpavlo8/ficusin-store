package order

import (
	"context"
	"errors"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
)

func withinExpressLimit(paid, price int64) bool {
	return paid > 0 && price > 0 && price-paid <= 10000
}

func QueueExpress(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `UPDATE yandex_express SET next_check=now(),dispatch_note='queued'
 WHERE order_id=$1 AND NOT accepted AND claim_id IS NULL AND dispatch_note=''`, id)
	return err
}

type milestone func(context.Context, int64, string, string) error

func (s *Service) RunExpress(ctx context.Context, advance milestone) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for i := 0; i < 10; i++ {
				task, cancel := context.WithTimeout(ctx, 45*time.Second)
				err := s.nextExpress(task, advance)
				cancel()
				if errors.Is(err, pgx.ErrNoRows) {
					break
				}
				if err != nil {
					s.logger.Error("yandex dispatch check failed", "error", err)
					break
				}
			}
		}
	}
}

// A short persisted lease permits restart and multiple replicas without
// holding a connection across network calls. accepted is a separate, permanent
// reservation: after any ambiguous acceptance only read the existing claim.
func (s *Service) nextExpress(ctx context.Context, advance milestone) error {
	var id int64
	var accepted bool
	var q integration.ExpressQuote
	var status string
	var lease time.Time
	var until *time.Time
	err := s.pool.QueryRow(ctx, `
 WITH job AS (
 SELECT y.order_id,o.status FROM yandex_express y JOIN orders o ON o.id=y.order_id
 WHERE y.next_check<=now() AND o.delivery_method='yandex' AND o.payment_status='paid'
 AND (o.status='ready' OR (y.accepted AND o.status='shipped'))
 ORDER BY y.next_check LIMIT 1 FOR UPDATE OF y SKIP LOCKED)
 UPDATE yandex_express y SET next_check=now()+interval '90 seconds'
 FROM job WHERE y.order_id=job.order_id
 RETURNING y.order_id,y.accepted,y.quote,job.status,y.next_check,y.retry_until`).Scan(&id, &accepted, &q, &status, &lease, &until)
	if err != nil {
		return err
	}
	now := time.Now()
	save := func(note string, delay time.Duration) error {
		var next *time.Time
		if delay > 0 {
			at := time.Now().Add(delay)
			next = &at
		}
		_, err := s.pool.Exec(ctx, `UPDATE yandex_express SET dispatch_note=$3,next_check=$4,retry_until=$5 WHERE order_id=$1 AND next_check=$2`, id, lease, note, next, until)
		return err
	}
	if !accepted {
		if !now.Before(q.To) {
			return save("expired", 0)
		}
		if !q.Immediate && q.Due.Sub(now) > 5*time.Minute {
			return save("scheduled", q.Due.Sub(now)-5*time.Minute)
		}
		if until == nil {
			end := now.Add(15 * time.Minute)
			until = &end
		}
		if now.After(until.Add(10 * time.Second)) {
			return save("manual", 0)
		}
	} else if now.After(q.To.Add(24 * time.Hour)) {
		return save("manual", 0)
	}
	state, err := s.dispatch(ctx, id, DispatchInput{Action: "prepare"}, true)
	if err != nil {
		if accepted {
			return save("checking", time.Minute)
		}
		if !errors.Is(err, integration.ErrExpress) || !now.Before(*until) {
			return save("manual", 0)
		}
		return save("retry", min(3*time.Minute, until.Sub(now)))
	}
	if !accepted {
		switch state.Status {
		case "estimating":
			return save("estimating", 5*time.Second)
		case "ready_for_approval":
			if state.Price > 0 && state.Paid > 0 && state.Price > state.Paid {
				return save("over_limit", 0)
			}
			return save("manual", 0)
		case "accepted":
			return nil // reservation already scheduled the next check
		default:
			return save("manual", 0)
		}
	}
	switch state.Status {
	case "pickuped", "delivery_arrived", "ready_for_delivery_confirmation", "delivered", "delivered_finish":
		next := expressMilestone(status, state.Status)
		if next != "" {
			if err := advance(ctx, id, state.Claim, next); err != nil {
				return save("checking", time.Minute)
			}
			if next == "completed" {
				return save("", 0)
			}
			return save("", 5*time.Second)
		}
	case "accepted", "performer_lookup", "performer_draft", "performer_found", "pickup_arrived", "ready_for_pickup_confirmation":
	case "checking":
		return save("checking", time.Minute)
	default:
		return save("manual", 0)
	}
	return save("", 30*time.Second)
}

func expressMilestone(current, carrier string) string {
	delivered := carrier == "delivered" || carrier == "delivered_finish"
	if current == "ready" && (delivered || carrier == "pickuped" || carrier == "delivery_arrived" || carrier == "ready_for_delivery_confirmation") {
		return "shipped"
	}
	if current == "shipped" && delivered {
		return "completed"
	}
	return ""
}
