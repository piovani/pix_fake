package webhook

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

func (p *Postgres) Put(ctx context.Context, w Webhook) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO webhooks (chave, account_id, url, cnpj, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (chave) DO UPDATE SET account_id = $2, url = $3, cnpj = $4,
			created_at = CASE WHEN webhooks.account_id = $2 THEN webhooks.created_at ELSE $5 END`,
		w.Key, w.AccountID, w.URL, w.CNPJ, w.CreatedAt)
	return err
}

const columns = `chave, account_id, url, cnpj, created_at`

func scan(row pgx.Row) (Webhook, error) {
	var w Webhook
	err := row.Scan(&w.Key, &w.AccountID, &w.URL, &w.CNPJ, &w.CreatedAt)
	return w, err
}

func (p *Postgres) Get(ctx context.Context, accountID, key string) (Webhook, bool, error) {
	w, err := scan(p.pool.QueryRow(ctx, `SELECT `+columns+` FROM webhooks WHERE account_id = $1 AND chave = $2`, accountID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, false, nil
	}
	return w, err == nil, err
}

func (p *Postgres) Delete(ctx context.Context, accountID, key string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM webhooks WHERE account_id = $1 AND chave = $2`, accountID, key)
	return tag.RowsAffected() > 0, err
}

func (p *Postgres) List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Webhook, int, error) {
	const where = ` FROM webhooks WHERE account_id = $1 AND created_at >= $2 AND created_at <= $3`
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*)`+where, accountID, from, to).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := p.pool.Query(ctx, `SELECT `+columns+where+` ORDER BY created_at, chave LIMIT $4 OFFSET $5`,
		accountID, from, to, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Webhook, error) { return scan(row) })
	return out, total, err
}

func (p *Postgres) Enqueue(ctx context.Context, since, now time.Time) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO webhook_deliveries (event_id, payment_id, chave, next_at)
		SELECT e.id, o.id, w.chave, $2
		FROM payments e
		JOIN payments o ON o.id = COALESCE(e.original_payment_id, e.id)
		JOIN webhooks w ON w.account_id = o.account_id AND w.chave = o.received_key
		WHERE o.direction = 'INBOUND' AND o.tx_id <> '' AND e.finished_at >= $1 AND e.finished_at >= w.created_at
			AND (e.status = 'SETTLED' OR (e.status = 'REJECTED' AND e.original_payment_id IS NOT NULL))
		ON CONFLICT (event_id) DO NOTHING`, since, now)
	return err
}

func (p *Postgres) Due(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Delivery, error) {
	rows, err := p.pool.Query(ctx, `
		UPDATE webhook_deliveries d SET next_at = $2
		FROM webhooks w
		WHERE w.chave = d.chave AND d.event_id IN (
			SELECT event_id FROM webhook_deliveries
			WHERE delivered_at IS NULL AND failed_at IS NULL AND next_at <= $1
			ORDER BY next_at LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING d.event_id, d.payment_id, w.url, d.attempts`, now, now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Delivery])
}

func (p *Postgres) Delivered(ctx context.Context, eventID string, at time.Time) error {
	_, err := p.pool.Exec(ctx, `UPDATE webhook_deliveries SET delivered_at = $2, attempts = attempts + 1 WHERE event_id = $1`,
		eventID, at)
	return err
}

func (p *Postgres) Failed(ctx context.Context, eventID string, next time.Time, givenUp bool) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE webhook_deliveries SET attempts = attempts + 1, next_at = $2,
			failed_at = CASE WHEN $3 THEN $2::timestamptz END
		WHERE event_id = $1`, eventID, next, givenUp)
	return err
}
