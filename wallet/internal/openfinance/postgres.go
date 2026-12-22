package openfinance

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

const columns = `id::text, account_id::text, request_id, key, creditor, payer_tax_id, amount_cents, description,
	payment_date, end_to_end_id, consent_id, consent_status, payment_id, payment_status, rejection_code, created_at`

func (p *Postgres) Insert(ctx context.Context, i Initiation) (Initiation, error) {
	if _, err := p.pool.Exec(ctx, `INSERT INTO openfinance_initiations (account_id, request_id, key, creditor, payer_tax_id,
		amount_cents, description, payment_date, end_to_end_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (account_id, request_id) DO NOTHING`, i.AccountID, i.RequestID, i.Key, i.Creditor, i.PayerTaxID,
		i.AmountCents, i.Description, i.Date, i.EndToEndID, i.CreatedAt); err != nil {
		return Initiation{}, err
	}
	return p.ByRequest(ctx, i.AccountID, i.RequestID)
}

func (p *Postgres) query(ctx context.Context, where string, args ...any) ([]Initiation, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+columns+` FROM openfinance_initiations WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Initiation])
}

func (p *Postgres) one(ctx context.Context, where string, args ...any) (Initiation, error) {
	list, err := p.query(ctx, where, args...)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Initiation{}, err
	}
	return list[0], nil
}

// The account is part of every lookup: an initiation is only its account's.
func (p *Postgres) Get(ctx context.Context, accountID, id string) (Initiation, error) {
	return p.one(ctx, `account_id::text = $1 AND id::text = $2`, accountID, id)
}

func (p *Postgres) ByRequest(ctx context.Context, accountID, requestID string) (Initiation, error) {
	return p.one(ctx, `account_id::text = $1 AND request_id = $2`, accountID, requestID)
}

func (p *Postgres) ByAccount(ctx context.Context, accountID string) ([]Initiation, error) {
	return p.query(ctx, `account_id::text = $1 ORDER BY created_at DESC, id LIMIT 100`, accountID)
}

// Save never takes a payment or a refusal back: a slow reader must not overwrite what a submission stored meanwhile.
func (p *Postgres) Save(ctx context.Context, i Initiation) error {
	tag, err := p.pool.Exec(ctx, `UPDATE openfinance_initiations SET consent_id = $2, consent_status = $3, payment_id = $4,
		payment_status = $5, rejection_code = $6 WHERE id::text = $1
		AND (payment_id = '' OR payment_id = $4) AND payment_status NOT IN ('ACSC', 'RJCT', 'CANC')
		AND ($4 <> '' OR NOT (consent_status = 'CONSUMED' AND payment_id = '' AND rejection_code <> ''))`,
		i.ID, i.ConsentID, i.ConsentStatus, i.PaymentID, i.PaymentStatus, i.RejectionCode)
	if err == nil && tag.RowsAffected() == 0 {
		_, err = p.one(ctx, `id::text = $1`, i.ID)
		if errors.Is(err, ErrNotFound) {
			return err
		}
		return nil
	}
	return err
}
