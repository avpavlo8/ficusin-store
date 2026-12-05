package payment

import (
	"context"
	"log/slog"
	"time"
)

const reconcileInterval = time.Minute
const reconcileWindow = 2 * time.Hour

type ReconcileWorker struct {
	service  *Service
	logger   *slog.Logger
	interval time.Duration
}

func NewReconcileWorker(service *Service, logger *slog.Logger) *ReconcileWorker {
	return &ReconcileWorker{service: service, logger: logger, interval: reconcileInterval}
}

func (worker *ReconcileWorker) Run(ctx context.Context) {
	if worker.service == nil || !worker.service.Configured() {
		return
	}
	ticker := time.NewTicker(worker.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			worker.process(ctx)
		}
	}
}

func (worker *ReconcileWorker) process(ctx context.Context) {
	if err := worker.service.reconcileSettlementReceipts(ctx); err != nil {
		worker.logger.Error("reconcile settlement receipts failed", "error", err)
	}
	if err := worker.service.reconcilePaymentReceipts(ctx); err != nil {
		worker.logger.Error("reconcile payment receipts failed", "error", err)
	}
	if err := worker.service.createCompletedSettlementReceipts(ctx); err != nil {
		worker.logger.Error("create completed settlement receipts failed", "error", err)
	}
	if err := worker.service.processCancellationRefunds(ctx); err != nil {
		worker.logger.Error("process cancelled order refunds failed", "error", err)
	}
	if err := worker.service.reconcileRefunds(ctx); err != nil {
		worker.logger.Error("reconcile refunds failed", "error", err)
	}
	// Offers without a started payment can expire directly. If a payment is
	// pending or its outcome is unknown, it stays open until the provider is
	// queried below; expiry never guesses that money did not move.
	if _, err := worker.service.pool.Exec(ctx, `UPDATE shipment_offers SET status='expired',updated_at=CURRENT_TIMESTAMP WHERE status='offered' AND expires_at<=CURRENT_TIMESTAMP`); err != nil {
		worker.logger.Error("expire idle shipment offers failed", "error", err)
	}
	unknown, err := worker.service.claimUnknownPayments(ctx, 20)
	if err != nil {
		worker.logger.Error("claim unknown payments failed", "error", err)
		return
	}
	for _, id := range unknown {
		if _, err := worker.service.RecoverUnknown(ctx, id); err != nil {
			worker.logger.Error("recover unknown payment failed", "error", err, "payment_row_id", id)
		}
	}
	rows, err := worker.service.pool.Query(ctx, `
		SELECT p.provider_payment_id
		FROM payments p
		WHERE p.status IN ($1,$2) AND p.provider_payment_id<>''
			AND p.created_at>CURRENT_TIMESTAMP-INTERVAL '8 days'
			AND (p.created_at>CURRENT_TIMESTAMP-$3::INTERVAL OR
				(COALESCE(p.request_payload->'Metadata'->>'ficusin_capture_mode',p.request_payload->'metadata'->>'ficusin_capture_mode','')='two_stage'
				AND p.updated_at<CURRENT_TIMESTAMP-INTERVAL '5 minutes'))
		ORDER BY p.updated_at,p.id LIMIT 50
	`, StatusPending, StatusSuperseded, reconcileWindow.String())
	if err != nil {
		worker.logger.Error("reconcile query failed", "error", err)
		return
	}
	pending := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			worker.logger.Error("reconcile scan failed", "error", err)
			break
		}
		pending = append(pending, id)
	}
	rows.Close()
	for _, id := range pending {
		if err := worker.service.SyncOutstanding(ctx, id); err != nil {
			worker.logger.Error("reconcile payment failed", "error", err, "payment_id", id)
		}
	}
}
