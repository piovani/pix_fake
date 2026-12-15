package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

type migration struct {
	name string
	sql  string
}

var migrations = []migration{
	{"001_create_tables", `
CREATE TABLE certificates (
	serial text CONSTRAINT certificates_pkey PRIMARY KEY,
	ca text NOT NULL,
	ispb text NOT NULL,
	file_code text NOT NULL,
	subject text NOT NULL,
	not_before timestamptz NOT NULL,
	not_after timestamptz NOT NULL,
	status text NOT NULL,
	public_key bytea NOT NULL,
	key_hash text NOT NULL CONSTRAINT certificates_key_hash_key UNIQUE,
	pem text NOT NULL,
	accepted_at timestamptz NOT NULL,
	activate_at timestamptz NOT NULL,
	activated_at timestamptz,
	deactivated_at timestamptz,
	deactivation_reason text NOT NULL DEFAULT '',
	changed_at timestamptz NOT NULL
);
CREATE INDEX certificates_ispb_idx ON certificates (ispb);
CREATE TABLE allowed_ips (
	ispb text NOT NULL,
	ip text NOT NULL,
	PRIMARY KEY (ispb, ip)
);
CREATE TABLE proposals (
	id bigserial PRIMARY KEY,
	serial text NOT NULL,
	ispb text NOT NULL,
	proponent text NOT NULL,
	justification text NOT NULL DEFAULT '',
	status text NOT NULL,
	created_at timestamptz NOT NULL,
	decided_by text NOT NULL DEFAULT '',
	decided_at timestamptz
);
CREATE TABLE audit_log (
	id bigserial PRIMARY KEY,
	at timestamptz NOT NULL,
	kind text NOT NULL,
	action text NOT NULL,
	actor text NOT NULL,
	ispb text NOT NULL,
	subject text NOT NULL,
	detail text NOT NULL DEFAULT ''
);
CREATE TABLE crl (
	id int PRIMARY KEY CHECK (id = 1),
	pem bytea NOT NULL
);`},
}

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	const lockID = 727276
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockID) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	for _, m := range migrations {
		var done bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, m.name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		if err := apply(ctx, conn, m); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
	}
	return nil
}

func apply(ctx context.Context, conn *pgxpool.Conn, m migration) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, m.name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
