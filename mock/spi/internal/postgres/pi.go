package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"pixfake/mock/spi/internal/pix"
)

// SetPIBalance makes cents the participant's balance now.
func (r *Repository) SetPIBalance(ctx context.Context, ispb string, cents int64) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO pi_accounts (ispb, base_cents)
		SELECT $1, $2::bigint
			- coalesce(sum(amount_cents) FILTER (WHERE payee_ispb = $1), 0)
			+ coalesce(sum(amount_cents) FILTER (WHERE payer_ispb = $1), 0)
		FROM payments WHERE status = 'SETTLED' AND (payer_ispb = $1 OR payee_ispb = $1)
		ON CONFLICT (ispb) DO UPDATE SET base_cents = excluded.base_cents`, ispb, cents)
	return err
}

// PIPosition sums the settlements up to until.
func (r *Repository) PIPosition(ctx context.Context, ispb string, until time.Time) (pix.PIPosition, error) {
	pos := pix.PIPosition{BaseCents: pix.DefaultPICents}
	err := r.pool.QueryRow(ctx, `SELECT base_cents FROM pi_accounts WHERE ispb = $1`, ispb).Scan(&pos.BaseCents)
	switch {
	case err == nil:
		pos.Set = true
	case !errors.Is(err, pgx.ErrNoRows):
		return pos, err
	}
	var end *time.Time
	if !until.IsZero() {
		end = &until
	}
	err = r.pool.QueryRow(ctx, `SELECT
		coalesce(sum(amount_cents) FILTER (WHERE status = 'SETTLED' AND payee_ispb = $1 AND ($2::timestamptz IS NULL OR settled_at < $2)), 0),
		coalesce(sum(amount_cents) FILTER (WHERE status = 'SETTLED' AND payer_ispb = $1 AND ($2::timestamptz IS NULL OR settled_at < $2)), 0),
		coalesce(sum(amount_cents) FILTER (WHERE status = 'PENDING' AND payer_ispb = $1), 0)
		FROM payments WHERE payer_ispb = $1 OR payee_ispb = $1`, ispb, end).Scan(&pos.InCents, &pos.OutCents, &pos.BlockedCents)
	return pos, err
}
