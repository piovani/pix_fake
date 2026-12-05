package cob

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/pix"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

func jsonOf(v any) ([]byte, error) { return json.Marshal(v) }

const locationColumns = `l.id, l.token, l.account_id, COALESCE(c.tx_id, ''), l.created_at`

func scanLocation(row pgx.Row) (Location, bool, error) {
	var l Location
	err := row.Scan(&l.ID, &l.Token, &l.AccountID, &l.TxID, &l.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Location{}, false, nil
	}
	return l, err == nil, err
}

func (p *Postgres) CreateLocation(ctx context.Context, l Location) (Location, error) {
	err := p.pool.QueryRow(ctx, `INSERT INTO charge_locations (token, account_id, created_at) VALUES ($1, $2, $3) RETURNING id`,
		l.Token, l.AccountID, l.CreatedAt).Scan(&l.ID)
	return l, err
}

func (p *Postgres) Location(ctx context.Context, accountID string, id int64) (Location, bool, error) {
	return scanLocation(p.pool.QueryRow(ctx, `SELECT `+locationColumns+`
		FROM charge_locations l LEFT JOIN charges c ON c.location_id = l.id WHERE l.account_id = $1 AND l.id = $2`, accountID, id))
}

func (p *Postgres) LocationByToken(ctx context.Context, token string) (Location, bool, error) {
	return scanLocation(p.pool.QueryRow(ctx, `SELECT `+locationColumns+`
		FROM charge_locations l LEFT JOIN charges c ON c.location_id = l.id WHERE l.token = $1`, token))
}

func (p *Postgres) CreateCharge(ctx context.Context, c Charge) (bool, error) {
	info, debtor, err := marshalExtra(c)
	if err != nil {
		return false, err
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO charges (account_id, tx_id, location_id, revision, status, key, amount_cents, editable, expiration,
			payer_request, info, debtor, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		c.AccountID, c.TxID, c.Location.ID, c.Revision, c.Status, c.Key, c.AmountCents, c.Editable, c.Expiration,
		c.PayerRequest, info, debtor, c.CreatedAt)
	if isCode(err, "23505") {
		return false, nil
	}
	return err == nil, err
}

func (p *Postgres) Charge(ctx context.Context, accountID, txID string) (Charge, bool, error) {
	var c Charge
	var info, debtor []byte
	err := p.pool.QueryRow(ctx, `
		SELECT c.account_id, c.tx_id, c.revision, c.status, c.key, c.amount_cents, c.editable, c.expiration, c.payer_request,
			c.info, c.debtor, c.created_at, l.id, l.token, l.created_at
		FROM charges c JOIN charge_locations l ON l.id = c.location_id
		WHERE c.account_id = $1 AND c.tx_id = $2`, accountID, txID).
		Scan(&c.AccountID, &c.TxID, &c.Revision, &c.Status, &c.Key, &c.AmountCents, &c.Editable, &c.Expiration, &c.PayerRequest,
			&info, &debtor, &c.CreatedAt, &c.Location.ID, &c.Location.Token, &c.Location.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Charge{}, false, nil
	}
	if err != nil {
		return Charge{}, false, err
	}
	c.Location.AccountID, c.Location.TxID = c.AccountID, c.TxID
	if err := json.Unmarshal(info, &c.Info); err != nil {
		return Charge{}, false, err
	}
	if debtor != nil {
		c.Debtor = &pix.Devedor{}
		if err := json.Unmarshal(debtor, c.Debtor); err != nil {
			return Charge{}, false, err
		}
	}
	return c, true, nil
}

func (p *Postgres) UpdateCharge(ctx context.Context, c Charge) (bool, error) {
	info, debtor, err := marshalExtra(c)
	if err != nil {
		return false, err
	}
	tag, err := p.pool.Exec(ctx, `
		UPDATE charges SET revision = $3, status = $4, key = $5, amount_cents = $6, editable = $7, expiration = $8,
			payer_request = $9, info = $10, debtor = $11
		WHERE account_id = $1 AND tx_id = $2 AND revision = $3 - 1`,
		c.AccountID, c.TxID, c.Revision, c.Status, c.Key, c.AmountCents, c.Editable, c.Expiration, c.PayerRequest, info, debtor)
	return tag.RowsAffected() == 1, err
}

func (p *Postgres) SetStatus(ctx context.Context, accountID, txID, status string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE charges SET status = $3 WHERE account_id = $1 AND tx_id = $2 AND status = $4`,
		accountID, txID, status, pix.CobActive)
	return tag.RowsAffected() == 1, err
}

func marshalExtra(c Charge) (info, debtor []byte, err error) {
	list := c.Info
	if list == nil {
		list = []pix.InfoAdicional{}
	}
	if info, err = json.Marshal(list); err != nil {
		return nil, nil, err
	}
	if c.Debtor != nil {
		debtor, err = json.Marshal(c.Debtor)
	}
	return info, debtor, err
}

func isCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
