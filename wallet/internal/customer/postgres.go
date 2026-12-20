package customer

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/platform/db"
)

type Postgres struct {
	pool *pgxpool.Pool
}

var _ Store = (*Postgres)(nil)

func NewPostgres(pool *pgxpool.Pool) *Postgres {
	return &Postgres{pool: pool}
}

func isCode(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

func (p *Postgres) Insert(ctx context.Context, c Customer) (Customer, error) {
	err := p.pool.QueryRow(ctx,
		`INSERT INTO customers (id, kind, name, tax_id) VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4)
		 RETURNING id::text, created_at`, c.ID, c.Kind, c.Name, c.TaxID).Scan(&c.ID, &c.CreatedAt)
	if isCode(err, "23505") {
		return Customer{}, ErrInvalid
	}
	return c, err
}

func (p *Postgres) Customer(ctx context.Context, id string) (Customer, bool, error) {
	var c Customer
	err := p.pool.QueryRow(ctx, `SELECT id::text, kind, name, tax_id, created_at FROM customers WHERE id = $1`, id).
		Scan(&c.ID, &c.Kind, &c.Name, &c.TaxID, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") || isCode(err, "22021") {
		return Customer{}, false, nil
	}
	return c, err == nil, err
}

const accessColumns = `account_id::text, customer_id::text, role, COALESCE(max_amount_cents, 0), created_at`

func scanAccess(row pgx.Row) (Access, error) {
	var a Access
	err := row.Scan(&a.AccountID, &a.CustomerID, &a.Role, &a.MaxAmountCents, &a.CreatedAt)
	return a, err
}

func badInput(err error) bool {
	return errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") || isCode(err, "22021")
}

func (p *Postgres) Access(ctx context.Context, accountID, customerID string) (Access, bool, error) {
	a, err := scanAccess(p.pool.QueryRow(ctx,
		`SELECT `+accessColumns+` FROM account_access WHERE account_id = $1 AND customer_id = $2`, accountID, customerID))
	if badInput(err) {
		return Access{}, false, nil
	}
	return a, err == nil, err
}

func (p *Postgres) many(ctx context.Context, where string, arg string) ([]Access, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+accessColumns+` FROM account_access WHERE `+where+` ORDER BY created_at, customer_id, account_id`, arg)
	if badInput(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Access
	for rows.Next() {
		a, err := scanAccess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (p *Postgres) OfAccount(ctx context.Context, accountID string) ([]Access, error) {
	return p.many(ctx, `account_id = $1`, accountID)
}

func (p *Postgres) OfCustomer(ctx context.Context, customerID string) ([]Access, error) {
	return p.many(ctx, `customer_id = $1`, customerID)
}

func lockedRoles(ctx context.Context, tx pgx.Tx, accountID string) (map[string]Role, error) {
	// An account with no rows has nothing to lock: the advisory lock serializes the first grants, which decide the holder.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, accountID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT customer_id::text, role FROM account_access WHERE account_id = $1 FOR UPDATE`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roles := map[string]Role{}
	for rows.Next() {
		var customer string
		var role Role
		if err := rows.Scan(&customer, &role); err != nil {
			return nil, err
		}
		roles[customer] = role
	}
	return roles, rows.Err()
}

func keepsAnOwner(roles map[string]Role, leaving string) bool {
	for customer, role := range roles {
		if role == Owner && customer != leaving {
			return true
		}
	}
	return false
}

func (p *Postgres) Upsert(ctx context.Context, a Access) error {
	err := db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		roles, err := lockedRoles(ctx, tx, a.AccountID)
		if err != nil {
			return err
		}
		if a.Role != Owner && roles[a.CustomerID] == Owner && !keepsAnOwner(roles, a.CustomerID) {
			return ErrLastOwner
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO account_access (account_id, customer_id, role, max_amount_cents) VALUES ($1, $2, $3, NULLIF($4, 0))
			 ON CONFLICT (account_id, customer_id) DO UPDATE SET role = EXCLUDED.role, max_amount_cents = EXCLUDED.max_amount_cents`,
			a.AccountID, a.CustomerID, a.Role, a.MaxAmountCents)
		if err != nil {
			return err
		}
		return keepAHolder(ctx, tx, a.AccountID)
	})
	if isCode(err, "23503") || badInput(err) {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) Remove(ctx context.Context, accountID, customerID string) error {
	err := db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		roles, err := lockedRoles(ctx, tx, accountID)
		if err != nil {
			return err
		}
		role, found := roles[customerID]
		if !found {
			return ErrNotFound
		}
		if role == Owner && !keepsAnOwner(roles, customerID) {
			return ErrLastOwner
		}
		if _, err = tx.Exec(ctx, `DELETE FROM account_access WHERE account_id = $1 AND customer_id = $2`, accountID, customerID); err != nil {
			return err
		}
		return keepAHolder(ctx, tx, accountID)
	})
	if isCode(err, "22P02") || isCode(err, "22021") {
		return ErrNotFound
	}
	return err
}

// keepAHolder leaves the account with one holder that is an OWNER: a holder that stopped being one is dropped, and with none
// left the oldest OWNER takes over. Runs inside the transaction that changed the access, after lockedRoles.
func keepAHolder(ctx context.Context, tx pgx.Tx, accountID string) error {
	if _, err := tx.Exec(ctx, `UPDATE account_access SET is_holder = false WHERE account_id = $1 AND is_holder AND role <> 'OWNER'`, accountID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE account_access SET is_holder = true
		WHERE (account_id, customer_id) = (SELECT account_id, customer_id FROM account_access
		                                   WHERE account_id = $1 AND role = 'OWNER' ORDER BY created_at, customer_id LIMIT 1)
		  AND NOT EXISTS (SELECT 1 FROM account_access WHERE account_id = $1 AND is_holder)`, accountID)
	return err
}

func (p *Postgres) Holder(ctx context.Context, accountID string) (Customer, bool, error) {
	var c Customer
	err := p.pool.QueryRow(ctx, `
		SELECT c.id::text, c.kind, c.name, c.tax_id, c.created_at
		FROM account_access x JOIN customers c ON c.id = x.customer_id WHERE x.account_id = $1 AND x.is_holder`, accountID).
		Scan(&c.ID, &c.Kind, &c.Name, &c.TaxID, &c.CreatedAt)
	if badInput(err) {
		return Customer{}, false, nil
	}
	return c, err == nil, err
}

func (p *Postgres) SetHolder(ctx context.Context, accountID, customerID string) error {
	err := db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		roles, err := lockedRoles(ctx, tx, accountID)
		if err != nil {
			return err
		}
		role, found := roles[customerID]
		if !found {
			return ErrNotFound
		}
		if role != Owner {
			return ErrInvalid
		}
		if _, err := tx.Exec(ctx, `UPDATE account_access SET is_holder = false WHERE account_id = $1 AND is_holder AND customer_id <> $2`, accountID, customerID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE account_access SET is_holder = true WHERE account_id = $1 AND customer_id = $2`, accountID, customerID)
		return err
	})
	if badInput(err) {
		return ErrNotFound
	}
	return err
}
