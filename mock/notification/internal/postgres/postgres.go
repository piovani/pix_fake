// Package postgres keeps the notifications in PostgreSQL.
package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/notification/internal/notification"
)

const schema = `CREATE TABLE IF NOT EXISTS notifications (
	seq         bigint      GENERATED ALWAYS AS IDENTITY,
	id          text        PRIMARY KEY,
	account_id  text        NOT NULL,
	event       text        NOT NULL,
	channel     text        NOT NULL,
	data        jsonb       NOT NULL,
	received_at timestamptz NOT NULL
)`

type Store struct{ pool *pgxpool.Pool }

// New creates the table when it is not there: one table needs no migration history.
func New(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	_, err := pool.Exec(ctx, schema)
	return &Store{pool: pool}, err
}

func (s *Store) Add(ctx context.Context, n notification.Notification) (bool, error) {
	if n.Data == nil {
		n.Data = map[string]any{}
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO notifications (id, account_id, event, channel, data, received_at)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`, n.ID, n.AccountID, n.Event, n.Channel, n.Data, n.ReceivedAt)
	return tag.RowsAffected() == 1, err
}

func (s *Store) List(ctx context.Context, accountID string) ([]notification.Notification, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, account_id, event, channel, data, received_at FROM notifications
		WHERE $1 = '' OR account_id = $1 ORDER BY seq`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (n notification.Notification, err error) {
		return n, row.Scan(&n.ID, &n.AccountID, &n.Event, &n.Channel, &n.Data, &n.ReceivedAt)
	})
}

func (s *Store) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE notifications`)
	return err
}
