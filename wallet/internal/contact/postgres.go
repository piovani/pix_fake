package contact

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

const columns = `id::text, account_id::text, nickname, key, key_type, created_at`

func (p *Postgres) Insert(ctx context.Context, c Contact, max int) (Contact, error) {
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// the lock keeps two additions from both passing the cap
		var n int
		err := tx.QueryRow(ctx, `SELECT 1 FROM accounts WHERE id::text = $1 FOR NO KEY UPDATE`, c.AccountID).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM contacts WHERE account_id::text = $1 AND key <> $2`, c.AccountID, c.Key).Scan(&n); err != nil {
			return err
		}
		if n >= max {
			return ErrFull
		}
		rows, err := tx.Query(ctx, `INSERT INTO contacts (account_id, nickname, key, key_type) VALUES ($1, $2, $3, $4)
			RETURNING `+columns, c.AccountID, c.Nickname, c.Key, c.KeyType)
		if err != nil {
			return err
		}
		c, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Contact])
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrExists
		}
		return err
	})
	if err != nil {
		return Contact{}, err
	}
	return c, nil
}

func (p *Postgres) ByAccount(ctx context.Context, accountID string) ([]Contact, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+columns+` FROM contacts WHERE account_id::text = $1 ORDER BY nickname, id`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Contact])
}

func (p *Postgres) Delete(ctx context.Context, accountID, id string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM contacts WHERE account_id::text = $1 AND id::text = $2`, accountID, id)
	return err
}
