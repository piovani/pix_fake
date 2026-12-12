package automatic

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const cancellationColumns = `id, end_to_end_id, tx_id, initiator, sent, counterparty, originator, reason, status, rejection,
	created_at, updated_at`

func scanCancellation(row pgx.Row) (Cancellation, bool, error) {
	var c Cancellation
	err := row.Scan(&c.ID, &c.EndToEndID, &c.TxID, &c.Initiator, &c.Sent, &c.Counterparty, &c.Originator, &c.Reason, &c.Status,
		&c.Rejection, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Cancellation{}, false, nil
	}
	return c, err == nil, err
}

func (p *Postgres) CreateCancellation(ctx context.Context, c Cancellation) (Cancellation, bool, error) {
	tag, err := p.pool.Exec(ctx, `INSERT INTO automatic_cancellations (`+cancellationColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (id) DO NOTHING`, c.ID, c.EndToEndID, c.TxID, c.Initiator,
		c.Sent, c.Counterparty, c.Originator, c.Reason, c.Status, c.Rejection, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return Cancellation{}, false, err
	}
	stored, _, err := p.Cancellation(ctx, c.ID)
	return stored, tag.RowsAffected() == 1, err
}

func (p *Postgres) Cancellation(ctx context.Context, id string) (Cancellation, bool, error) {
	return scanCancellation(p.pool.QueryRow(ctx, `SELECT `+cancellationColumns+` FROM automatic_cancellations WHERE id = $1`, id))
}

func (p *Postgres) Cancellations(ctx context.Context, endToEndID string) ([]Cancellation, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+cancellationColumns+` FROM automatic_cancellations WHERE end_to_end_id = $1
		ORDER BY created_at, id`, endToEndID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Cancellation, error) {
		c, _, err := scanCancellation(r)
		return c, err
	})
}

func (p *Postgres) UpdateCancellation(ctx context.Context, id string, change func(*Cancellation) bool) (Cancellation, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Cancellation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, found, err := scanCancellation(tx.QueryRow(ctx, `SELECT `+cancellationColumns+` FROM automatic_cancellations
		WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return Cancellation{}, err
	}
	if !found {
		return Cancellation{}, ErrChargeNotFound
	}
	if before := c; !change(&c) {
		return before, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE automatic_cancellations SET status = $2, rejection = $3, updated_at = $4 WHERE id = $1`,
		id, c.Status, c.Rejection, c.UpdatedAt); err != nil {
		return Cancellation{}, err
	}
	return c, tx.Commit(ctx)
}
