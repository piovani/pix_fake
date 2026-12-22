package locrec

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

const columns = `id, account_id::text, token, COALESCE(rec_id, ''), tx_id, created_at`

func scan(row pgx.Row) (Location, error) {
	var l Location
	err := row.Scan(&l.ID, &l.AccountID, &l.Token, &l.RecID, &l.TxID, &l.CreatedAt)
	return l, err
}

func (p *Postgres) one(ctx context.Context, where string, arg any) (Location, bool, error) {
	l, err := scan(p.pool.QueryRow(ctx, `SELECT `+columns+` FROM rec_locations WHERE `+where, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return Location{}, false, nil
	}
	return l, err == nil, err
}

func (p *Postgres) Create(ctx context.Context, l Location) (Location, error) {
	return scan(p.pool.QueryRow(ctx, `INSERT INTO rec_locations (account_id, token, created_at) VALUES ($1, $2, $3)
		RETURNING `+columns, l.AccountID, l.Token, l.CreatedAt))
}

func (p *Postgres) ByID(ctx context.Context, id int64) (Location, bool, error) {
	return p.one(ctx, `id = $1`, id)
}

func (p *Postgres) ByRec(ctx context.Context, recID string) (Location, bool, error) {
	return p.one(ctx, `rec_id = $1`, recID)
}

func (p *Postgres) ByToken(ctx context.Context, token string) (Location, bool, error) {
	return p.one(ctx, `token = $1`, token)
}

func (p *Postgres) List(ctx context.Context, accountID string, from, to time.Time, limit, offset int) ([]Location, int, error) {
	const where = ` FROM rec_locations WHERE account_id = $1 AND created_at >= $2 AND created_at <= $3`
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*)`+where, accountID, from, to).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := p.pool.Query(ctx, `SELECT `+columns+where+` ORDER BY created_at, id LIMIT $4 OFFSET $5`,
		accountID, from, to, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Location, error) { return scan(row) })
	return out, total, err
}

func (p *Postgres) Bind(ctx context.Context, id int64, recID string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE rec_locations SET rec_id = $2 WHERE id = $1 AND rec_id IS NULL`, id, recID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // the recurrence has another location
		return false, nil
	}
	return tag.RowsAffected() > 0, err
}

func (p *Postgres) Unbind(ctx context.Context, id int64) error {
	_, err := p.pool.Exec(ctx, `UPDATE rec_locations SET rec_id = NULL, tx_id = '' WHERE id = $1`, id)
	return err
}

func (p *Postgres) SetTxID(ctx context.Context, id int64, txID string) error {
	_, err := p.pool.Exec(ctx, `UPDATE rec_locations SET tx_id = $2 WHERE id = $1`, id, txID)
	return err
}
