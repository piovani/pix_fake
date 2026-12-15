package automatic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The receiver's side keeps each recurrence, request and charge whole in a jsonb column; the other columns are what the
// lists filter on and are written from it.

var _ ReceiverStore = (*Postgres)(nil)

func decodeRow[T any](row pgx.Row) (T, bool, error) {
	var v T
	var data []byte
	if err := row.Scan(&data); errors.Is(err, pgx.ErrNoRows) {
		return v, false, nil
	} else if err != nil {
		return v, false, err
	}
	return v, true, json.Unmarshal(data, &v)
}

func isBadInput(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "22P02" || pg.Code == "22021")
}

func decodeRows[T any](rows pgx.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []T{}
	for rows.Next() {
		v, _, err := decodeRow[T](rows)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// update reads the row of id under a lock, applies change and writes it back with write when change returns true.
func update[T any](ctx context.Context, p *Postgres, table, key, id string, notFound error, change func(*T) bool,
	write func(tx pgx.Tx, v T, data []byte) error) (T, error) {
	var zero T
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	v, found, err := decodeRow[T](tx.QueryRow(ctx, `SELECT data FROM `+table+` WHERE `+key+` = $1 FOR UPDATE`, id))
	if err != nil {
		return zero, err
	}
	if !found {
		return zero, notFound
	}
	before, _ := json.Marshal(v)
	if !change(&v) {
		var same T
		return same, json.Unmarshal(before, &same)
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

func (p *Postgres) CreateRecurrence(ctx context.Context, r Recurrence) (bool, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return false, err
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO recurrences (id, account_id, status, debtor_tax_id, agreement, data, created_at,
		updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`,
		r.ID, r.AccountID, r.Status, r.DebtorTaxID, r.Agreement, data, r.CreatedAt, r.UpdatedAt)
	return tag.RowsAffected() == 1, err
}

func (p *Postgres) Recurrence(ctx context.Context, id string) (Recurrence, bool, error) {
	return decodeRow[Recurrence](p.pool.QueryRow(ctx, `SELECT data FROM recurrences WHERE id = $1`, id))
}

func (p *Postgres) UpdateRecurrence(ctx context.Context, id string, change func(*Recurrence) bool) (Recurrence, error) {
	return update(ctx, p, "recurrences", "id", id, ErrRecurrenceNotFound, change, func(tx pgx.Tx, r Recurrence, data []byte) error {
		_, err := tx.Exec(ctx, `UPDATE recurrences SET status = $2, data = $3, updated_at = $4 WHERE id = $1`,
			id, r.Status, data, r.UpdatedAt)
		return err
	})
}

// filters writes the WHERE of a list: the account, the window of created_at and the optional columns.
func filters(accountID string, q RecurrenceQuery, extra map[string]string) (string, []any) {
	where, args := []string{"account_id = $1"}, []any{accountID}
	if !q.From.IsZero() {
		args = append(args, q.From)
		where = append(where, fmt.Sprintf("created_at >= $%d", len(args)))
	}
	if !q.To.IsZero() {
		args = append(args, q.To)
		where = append(where, fmt.Sprintf("created_at < $%d", len(args)))
	}
	for _, col := range []string{"recurrence_id", "debtor_tax_id", "status", "agreement"} {
		v := extra[col]
		if v == "" {
			continue
		}
		args = append(args, v)
		where = append(where, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	return strings.Join(where, " AND "), args
}

func (p *Postgres) page(ctx context.Context, table, where string, args []any, limit, offset int) (pgx.Rows, int, error) {
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	sql := `SELECT data FROM ` + table + ` WHERE ` + where + ` ORDER BY created_at, ` + map[string]string{
		"recurrences": "id", "recurring_charges": "tx_id"}[table]
	if limit > 0 {
		args = append(args, limit, offset)
		sql += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	}
	rows, err := p.pool.Query(ctx, sql, args...)
	return rows, total, err
}

func (p *Postgres) Recurrences(ctx context.Context, q RecurrenceQuery) ([]Recurrence, int, error) {
	where, args := filters(q.AccountID, q, map[string]string{"debtor_tax_id": q.DebtorTaxID, "status": q.Status,
		"agreement": q.Agreement})
	rows, total, err := p.page(ctx, "recurrences", where, args, q.Limit, q.Offset)
	list, err := decodeRows[Recurrence](rows, err)
	if isBadInput(err) {
		return nil, 0, nil
	}
	return list, total, err
}

func (p *Postgres) CreateRequest(ctx context.Context, r RecurrenceRequest) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO recurrence_requests (id, recurrence_id, data, created_at) VALUES ($1, $2, $3, $4)`,
		r.ID, r.RecurrenceID, data, r.CreatedAt)
	return err
}

func (p *Postgres) Request(ctx context.Context, id string) (RecurrenceRequest, bool, error) {
	return decodeRow[RecurrenceRequest](p.pool.QueryRow(ctx, `SELECT data FROM recurrence_requests WHERE id = $1`, id))
}

func (p *Postgres) UpdateRequest(ctx context.Context, id string, change func(*RecurrenceRequest) bool) (RecurrenceRequest, error) {
	return update(ctx, p, "recurrence_requests", "id", id, ErrRequestNotFound, change,
		func(tx pgx.Tx, _ RecurrenceRequest, data []byte) error {
			_, err := tx.Exec(ctx, `UPDATE recurrence_requests SET data = $2 WHERE id = $1`, id, data)
			return err
		})
}

func (p *Postgres) Requests(ctx context.Context, recurrenceID string) ([]RecurrenceRequest, error) {
	rows, err := p.pool.Query(ctx, `SELECT data FROM recurrence_requests WHERE recurrence_id = $1 ORDER BY created_at, id`,
		recurrenceID)
	return decodeRows[RecurrenceRequest](rows, err)
}

func (p *Postgres) CreateCharge(ctx context.Context, c RecurringCharge) (bool, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return false, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `INSERT INTO recurring_charges (tx_id, recurrence_id, account_id, status, debtor_tax_id, agreement,
		due_date, data, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT (tx_id) DO NOTHING`,
		c.TxID, c.RecurrenceID, c.AccountID, c.Status, c.DebtorTaxID, c.Agreement, c.DueDate, data, c.CreatedAt, c.UpdatedAt)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	for _, a := range c.Attempts {
		if _, err := tx.Exec(ctx, `INSERT INTO recurring_charge_attempts (end_to_end_id, tx_id) VALUES ($1, $2)`,
			a.EndToEndID, c.TxID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

func (p *Postgres) Charge(ctx context.Context, txID string) (RecurringCharge, bool, error) {
	return decodeRow[RecurringCharge](p.pool.QueryRow(ctx, `SELECT data FROM recurring_charges WHERE tx_id = $1`, txID))
}

func (p *Postgres) ChargeByEndToEnd(ctx context.Context, endToEndID string) (RecurringCharge, bool, error) {
	return decodeRow[RecurringCharge](p.pool.QueryRow(ctx, `SELECT c.data FROM recurring_charges c
		JOIN recurring_charge_attempts a ON a.tx_id = c.tx_id WHERE a.end_to_end_id = $1`, endToEndID))
}

func (p *Postgres) UpdateCharge(ctx context.Context, txID string, change func(*RecurringCharge) bool) (RecurringCharge, error) {
	return update(ctx, p, "recurring_charges", "tx_id", txID, ErrChargeNotFound, change,
		func(tx pgx.Tx, c RecurringCharge, data []byte) error {
			_, err := tx.Exec(ctx, `UPDATE recurring_charges SET status = $2, data = $3, updated_at = $4 WHERE tx_id = $1`,
				txID, c.Status, data, c.UpdatedAt)
			if err != nil {
				return err
			}
			for _, a := range c.Attempts {
				if _, err := tx.Exec(ctx, `INSERT INTO recurring_charge_attempts (end_to_end_id, tx_id) VALUES ($1, $2)
					ON CONFLICT (end_to_end_id) DO NOTHING`, a.EndToEndID, txID); err != nil {
					return err
				}
			}
			return nil
		})
}

func (p *Postgres) Charges(ctx context.Context, q ChargeQuery) ([]RecurringCharge, int, error) {
	where, args := filters(q.AccountID, RecurrenceQuery{From: q.From, To: q.To}, map[string]string{
		"recurrence_id": q.RecurrenceID, "debtor_tax_id": q.DebtorTaxID, "status": q.Status, "agreement": q.Agreement})
	rows, total, err := p.page(ctx, "recurring_charges", where, args, q.Limit, q.Offset)
	list, err := decodeRows[RecurringCharge](rows, err)
	if isBadInput(err) {
		return nil, 0, nil
	}
	return list, total, err
}
