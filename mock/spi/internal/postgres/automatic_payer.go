package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"pixfake/mock/spi/internal/automatic"
)

func decode[T any](row pgx.Row) (T, error) {
	var v T
	var data []byte
	if err := row.Scan(&data); errors.Is(err, pgx.ErrNoRows) {
		return v, automatic.ErrNotFound
	} else if err != nil {
		return v, err
	}
	return v, json.Unmarshal(data, &v)
}

func decodeAll[T any](rows pgx.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []T{}
	for rows.Next() {
		v, err := decode[T](rows)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// change reads one row FOR UPDATE, applies change and writes it back with write.
func change[T any](ctx context.Context, r *Repository, query, key string, change func(*T) bool,
	write func(pgx.Tx, T, []byte) error) (T, error) {
	var zero T
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	v, err := decode[T](tx.QueryRow(ctx, query, key))
	if err != nil || !change(&v) {
		return v, err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return zero, err
	}
	if err := write(tx, v, data); err != nil {
		return zero, err
	}
	return v, tx.Commit(ctx)
}

func (r *Repository) CreateAuthorization(ctx context.Context, a automatic.Authorization) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO automatic_authorizations (id, participant, data, created_at) VALUES ($1,$2,$3,$4)`,
		a.ID, a.Participant, data, a.CreatedAt)
	return uniqueAs(err, automatic.ErrExists)
}

func (r *Repository) Authorization(ctx context.Context, id string) (automatic.Authorization, error) {
	return decode[automatic.Authorization](r.pool.QueryRow(ctx, `SELECT data FROM automatic_authorizations WHERE id = $1`, id))
}

func (r *Repository) UpdateAuthorization(ctx context.Context, id string, fn func(*automatic.Authorization) bool) (automatic.Authorization, error) {
	return change(ctx, r, `SELECT data FROM automatic_authorizations WHERE id = $1 FOR UPDATE`, id, fn,
		func(tx pgx.Tx, a automatic.Authorization, data []byte) error {
			_, err := tx.Exec(ctx, `UPDATE automatic_authorizations SET data = $2 WHERE id = $1`, a.ID, data)
			return err
		})
}

func (r *Repository) CreatePayerCharge(ctx context.Context, c automatic.Charge) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO automatic_charges (end_to_end_id, mandate_id, status, date, data, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, c.EndToEndID, c.MandateID, c.Status, c.Date, data, c.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return automatic.ErrNotFound
	}
	return uniqueAs(err, automatic.ErrExists)
}

func (r *Repository) PayerCharge(ctx context.Context, endToEndID string) (automatic.Charge, error) {
	return decode[automatic.Charge](r.pool.QueryRow(ctx, `SELECT data FROM automatic_charges WHERE end_to_end_id = $1`, endToEndID))
}

func (r *Repository) UpdatePayerCharge(ctx context.Context, endToEndID string, fn func(*automatic.Charge) bool) (automatic.Charge, error) {
	return change(ctx, r, `SELECT data FROM automatic_charges WHERE end_to_end_id = $1 FOR UPDATE`, endToEndID, fn,
		func(tx pgx.Tx, c automatic.Charge, data []byte) error {
			_, err := tx.Exec(ctx, `UPDATE automatic_charges SET status = $2, data = $3 WHERE end_to_end_id = $1`,
				c.EndToEndID, c.Status, data)
			return err
		})
}

func (r *Repository) PayerCharges(ctx context.Context, mandateID string) ([]automatic.Charge, error) {
	return decodeAll[automatic.Charge](r.pool.Query(ctx, `SELECT data FROM automatic_charges WHERE mandate_id = $1
		ORDER BY created_at, end_to_end_id`, mandateID))
}

func (r *Repository) DuePayerCharges(ctx context.Context, date string, limit int) ([]automatic.Charge, error) {
	return decodeAll[automatic.Charge](r.pool.Query(ctx, `SELECT data FROM automatic_charges
		WHERE status = 'SCHEDULED' AND date <= $1 ORDER BY created_at, end_to_end_id LIMIT $2`, date, limit))
}
