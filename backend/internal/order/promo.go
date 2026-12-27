package order

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Promo struct {
	Code        string    `json:"code"`
	Percent     int       `json:"percent"`
	CreatedAt   time.Time `json:"createdAt"`
	Issuer      string    `json:"issuer"`
	OrderNumber string    `json:"orderNumber"`
	Revoked     bool      `json:"revoked"`
}

func (s *Service) IssuePromos(ctx context.Context, staff int64, percent, count int) ([]string, error) {
	if percent < 1 || percent > 90 || count < 1 || count > 100 {
		return nil, invalid("Укажите скидку от 1 до 90% и количество от 1 до 100")
	}
	codes := make([]string, count)
	for i := range codes {
		const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		for j, v := range b {
			b[j] = alphabet[v%32]
		}
		codes[i] = string(b[:])
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO checkout_promo_codes(code,percent,created_by) SELECT unnest($1::text[]),$2,$3`, codes, percent, staff)
	return codes, err
}

func (s *Service) ListPromos(ctx context.Context) ([]Promo, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.code,p.percent,p.created_at,coalesce(c.full_name,''),coalesce(p.order_number,''),p.revoked_at IS NOT NULL
 FROM checkout_promo_codes p LEFT JOIN customers c ON c.id=p.created_by
 WHERE (p.used_at IS NULL AND p.revoked_at IS NULL) OR p.code IN (SELECT code FROM checkout_promo_codes ORDER BY created_at DESC LIMIT 200)
 ORDER BY p.created_at DESC,p.code`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Promo])
}

const promoUnavailable = "Промокод не найден, отозван или уже использован"

func (s *Service) RevokePromo(ctx context.Context, staff int64, code string) error {
	res, err := s.pool.Exec(ctx, `UPDATE checkout_promo_codes SET revoked_at=now(),revoked_by=$2 WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL`, code, staff)
	if err == nil && res.RowsAffected() != 1 {
		return invalid(promoUnavailable)
	}
	return err
}

func normalizePromo(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

func (s *Service) PreviewPromo(ctx context.Context, code string) (int, error) {
	var percent int
	err := s.pool.QueryRow(ctx, `SELECT percent FROM checkout_promo_codes WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL`, normalizePromo(code)).Scan(&percent)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, invalid(promoUnavailable)
	}
	return percent, err
}

// PostgreSQL rechecks the predicate after waiting for a competing checkout or revocation.
func lockPromo(ctx context.Context, tx pgx.Tx, code string, personal int) (int, error) {
	var percent int
	err := tx.QueryRow(ctx, `SELECT percent FROM checkout_promo_codes WHERE code=$1 AND used_at IS NULL AND revoked_at IS NULL FOR UPDATE`, normalizePromo(code)).Scan(&percent)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, invalid(promoUnavailable)
	}
	if err != nil {
		return 0, err
	}
	if percent*100 <= personal {
		return 0, invalid("Ваша персональная скидка уже равна скидке по коду или больше. Уберите промокод")
	}
	return percent * 100, nil
}
