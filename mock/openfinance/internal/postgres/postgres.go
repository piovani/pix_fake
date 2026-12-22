// Package postgres keeps the consents and payments in PostgreSQL, each as a JSON document.
package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/openfinance/internal/openfinance"
)

const schema = `CREATE TABLE IF NOT EXISTS consents (
	seq      bigint GENERATED ALWAYS AS IDENTITY,
	id       text   PRIMARY KEY,
	idem_key text   NOT NULL UNIQUE,
	doc      jsonb  NOT NULL
);
CREATE TABLE IF NOT EXISTS payments (
	seq        bigint GENERATED ALWAYS AS IDENTITY,
	id         text   PRIMARY KEY,
	consent_id text   NOT NULL UNIQUE REFERENCES consents (id),
	idem_key   text   NOT NULL UNIQUE,
	doc        jsonb  NOT NULL
)`

type Store struct{ pool *pgxpool.Pool }

// New creates the tables when they are not there: a mock needs no migration history.
func New(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	_, err := pool.Exec(ctx, schema)
	return &Store{pool: pool}, err
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func one[T any](ctx context.Context, q querier, sql, arg string) (out T, err error) {
	err = q.QueryRow(ctx, sql, arg).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		err = openfinance.ErrNotFound
	}
	return out, err
}

func exists(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) CreateConsent(ctx context.Context, c openfinance.Consent) (openfinance.Consent, error) {
	_, err := s.pool.Exec(ctx, `INSERT INTO consents (id, idem_key, doc) VALUES ($1, $2, $3)`, c.ID, c.Request.Key, c)
	if exists(err) {
		first, err := one[openfinance.Consent](ctx, s.pool, `SELECT doc FROM consents WHERE idem_key = $1`, c.Request.Key)
		if err != nil {
			return openfinance.Consent{}, err
		}
		return first, openfinance.ErrExists
	}
	return c, err
}

func (s *Store) Consent(ctx context.Context, id string) (openfinance.Consent, error) {
	return one[openfinance.Consent](ctx, s.pool, `SELECT doc FROM consents WHERE id = $1`, id)
}

func (s *Store) UpdateConsent(ctx context.Context, id string, change func(*openfinance.Consent) error) (c openfinance.Consent, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if c, err = one[openfinance.Consent](ctx, tx, `SELECT doc FROM consents WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if err := change(&c); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE consents SET doc = $2 WHERE id = $1`, id, c)
		return err
	})
	return c, err
}

func (s *Store) Consume(ctx context.Context, consentID string, pay func(*openfinance.Consent) (openfinance.Payment, error)) (p openfinance.Payment, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c, err := one[openfinance.Consent](ctx, tx, `SELECT doc FROM consents WHERE id = $1 FOR UPDATE`, consentID)
		if err != nil {
			return err
		}
		if p, err = pay(&c); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO payments (id, consent_id, idem_key, doc) VALUES ($1, $2, $3, $4)`,
			p.ID, consentID, p.Request.Key, p); exists(err) {
			return openfinance.ErrExists
		} else if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE consents SET doc = $2 WHERE id = $1`, consentID, c)
		return err
	})
	return p, err
}

func (s *Store) Payment(ctx context.Context, id string) (openfinance.Payment, error) {
	return one[openfinance.Payment](ctx, s.pool, `SELECT doc FROM payments WHERE id = $1`, id)
}

func (s *Store) PaymentByKey(ctx context.Context, key string) (openfinance.Payment, error) {
	return one[openfinance.Payment](ctx, s.pool, `SELECT doc FROM payments WHERE idem_key = $1`, key)
}

func (s *Store) UpdatePayment(ctx context.Context, id string, change func(*openfinance.Payment) error) (p openfinance.Payment, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if p, err = one[openfinance.Payment](ctx, tx, `SELECT doc FROM payments WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if err := change(&p); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE payments SET doc = $2 WHERE id = $1`, id, p)
		return err
	})
	return p, err
}

func list[T any](ctx context.Context, pool *pgxpool.Pool, sql string) ([]T, error) {
	rows, err := pool.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[T])
}

func (s *Store) Consents(ctx context.Context) ([]openfinance.Consent, error) {
	return list[openfinance.Consent](ctx, s.pool, `SELECT doc FROM consents ORDER BY seq`)
}

func (s *Store) Payments(ctx context.Context) ([]openfinance.Payment, error) {
	return list[openfinance.Payment](ctx, s.pool, `SELECT doc FROM payments ORDER BY seq`)
}

func (s *Store) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE consents, payments`)
	return err
}
