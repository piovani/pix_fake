package cob

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/db"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

func jsonOf(v any) ([]byte, error) { return json.Marshal(v) }

const locationColumns = `l.id, l.token, l.account_id, COALESCE(c.tx_id, ''), l.created_at, l.kind`

func scanLocation(row pgx.Row) (Location, bool, error) {
	var l Location
	err := row.Scan(&l.ID, &l.Token, &l.AccountID, &l.TxID, &l.CreatedAt, &l.Kind)
	if errors.Is(err, pgx.ErrNoRows) || isBadInput(err) {
		return Location{}, false, nil
	}
	return l, err == nil, err
}

func (p *Postgres) CreateLocation(ctx context.Context, l Location) (Location, error) {
	return insertLocation(ctx, p.pool, l)
}

func insertLocation(ctx context.Context, db querier, l Location) (Location, error) {
	l.Kind = kindOf(l.Kind)
	err := db.QueryRow(ctx, `INSERT INTO charge_locations (token, account_id, created_at, kind) VALUES ($1, $2, $3, $4) RETURNING id`,
		l.Token, l.AccountID, l.CreatedAt, l.Kind).Scan(&l.ID)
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
	return insertCharge(ctx, p.pool, c)
}

func (p *Postgres) CreateChargeWithLocation(ctx context.Context, c Charge) (Location, bool, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Location{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if c.Location, err = insertLocation(ctx, tx, c.Location); err != nil {
		return Location{}, false, err
	}
	created, err := insertCharge(ctx, tx, c)
	if err != nil || !created {
		return Location{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Location{}, false, err
	}
	return c.Location, true, nil
}

func (p *Postgres) TxIDTaken(ctx context.Context, accountID, txID string) (bool, error) {
	var taken bool
	err := p.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM charges c
			WHERE c.tx_id = $2 AND (c.account_id = $1 OR c.account_id IN (
				SELECT h.account_id FROM account_access h JOIN customers k ON k.id = h.customer_id
				WHERE h.is_holder AND k.tax_id = (
					SELECT k2.tax_id FROM account_access h2 JOIN customers k2 ON k2.id = h2.customer_id
					WHERE h2.account_id = $1 AND h2.is_holder))))`, accountID, txID).Scan(&taken)
	return taken, err
}

// querier is the pool or a transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertCharge(ctx context.Context, db querier, c Charge) (bool, error) {
	info, debtor, terms, err := marshalExtra(c)
	if err != nil {
		return false, err
	}
	withdrawal, err := marshalWithdrawal(c)
	if err != nil {
		return false, err
	}
	_, err = db.Exec(ctx, `
		INSERT INTO charges (account_id, tx_id, location_id, revision, status, key, amount_cents, editable, expiration,
			payer_request, info, debtor, created_at, kind, due_date, validity_after_due, due_terms, withdrawal)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
		c.AccountID, c.TxID, locationID(c), c.Revision, c.Status, c.Key, c.AmountCents, c.Editable, c.Expiration,
		c.PayerRequest, info, debtor, c.CreatedAt, kindOf(c.Kind), dueDate(c), c.ValidityAfterDue, terms, withdrawal)
	if isCode(err, "23505") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, insertRevision(ctx, db, c, c.CreatedAt)
}

func insertRevision(ctx context.Context, db querier, c Charge, at time.Time) error {
	info, debtor, terms, err := marshalExtra(c)
	if err != nil {
		return err
	}
	withdrawal, err := marshalWithdrawal(c)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
		INSERT INTO charge_revisions (account_id, tx_id, revision, status, location_id, key, amount_cents, editable, expiration,
			payer_request, info, debtor, revised_at, due_date, validity_after_due, due_terms, withdrawal)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		c.AccountID, c.TxID, c.Revision, c.Status, locationID(c), c.Key, c.AmountCents, c.Editable, c.Expiration,
		c.PayerRequest, info, debtor, at, dueDate(c), c.ValidityAfterDue, terms, withdrawal)
	return err
}

func locationID(c Charge) *int64 {
	if c.Location.ID == 0 {
		return nil
	}
	return &c.Location.ID
}

const chargeColumns = `c.account_id, c.tx_id, c.revision, c.status, c.key, c.amount_cents, c.editable, c.expiration,
	c.payer_request, c.info, c.debtor, c.created_at, l.id, l.token, l.created_at, c.kind, c.due_date, c.validity_after_due,
	c.due_terms, c.withdrawal`

func scanCharge(row pgx.Row) (Charge, error) {
	var c Charge
	var info, debtor, terms, withdrawal []byte
	var locID *int64
	var token *string
	var locCreated, due *time.Time
	if err := row.Scan(&c.AccountID, &c.TxID, &c.Revision, &c.Status, &c.Key, &c.AmountCents, &c.Editable, &c.Expiration,
		&c.PayerRequest, &info, &debtor, &c.CreatedAt, &locID, &token, &locCreated, &c.Kind, &due, &c.ValidityAfterDue,
		&terms, &withdrawal); err != nil {
		return Charge{}, err
	}
	if withdrawal != nil {
		c.Withdrawal = &pix.Retirada{}
		if err := json.Unmarshal(withdrawal, c.Withdrawal); err != nil {
			return Charge{}, err
		}
	}
	if locID != nil {
		c.Location = Location{ID: *locID, Token: *token, AccountID: c.AccountID, TxID: c.TxID, CreatedAt: *locCreated, Kind: c.Kind}
	}
	if due != nil {
		c.DueDate = time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, time.UTC)
	}
	if err := json.Unmarshal(terms, &c.Terms); err != nil {
		return Charge{}, err
	}
	if err := json.Unmarshal(info, &c.Info); err != nil {
		return Charge{}, err
	}
	if debtor != nil {
		c.Debtor = &pix.Devedor{}
		if err := json.Unmarshal(debtor, c.Debtor); err != nil {
			return Charge{}, err
		}
	}
	return c, nil
}

func (p *Postgres) Charge(ctx context.Context, accountID, txID string) (Charge, bool, error) {
	c, err := scanCharge(p.pool.QueryRow(ctx, `SELECT `+chargeColumns+`
		FROM charges c LEFT JOIN charge_locations l ON l.id = c.location_id
		WHERE c.account_id = $1 AND c.tx_id = $2`, accountID, txID))
	if errors.Is(err, pgx.ErrNoRows) || isBadInput(err) {
		return Charge{}, false, nil
	}
	return c, err == nil, err
}

// ChargeRevision reads a revision with the charge's created_at: the API Pix keeps calendario.criacao across revisions.
func (p *Postgres) ChargeRevision(ctx context.Context, accountID, txID string, revision int) (Charge, bool, error) {
	c, err := scanCharge(p.pool.QueryRow(ctx, `
		SELECT c.account_id, c.tx_id, c.revision, c.status, c.key, c.amount_cents, c.editable, c.expiration, c.payer_request,
			c.info, c.debtor, created.created_at, l.id, l.token, l.created_at, created.kind, c.due_date, c.validity_after_due,
			c.due_terms, c.withdrawal
		FROM charge_revisions c
		LEFT JOIN charge_locations l ON l.id = c.location_id
		JOIN charges created ON created.account_id = c.account_id AND created.tx_id = c.tx_id
		WHERE c.account_id = $1 AND c.tx_id = $2 AND c.revision = $3`,
		accountID, txID, revision))
	if errors.Is(err, pgx.ErrNoRows) || isBadInput(err) {
		return Charge{}, false, nil
	}
	return c, err == nil, err
}

func (p *Postgres) Charges(ctx context.Context, q ListQuery) ([]Charge, int, error) {
	// A charge stored ATIVA with a settled payment received with its txid is CONCLUIDA, as payment.ReceivedPix reads it.
	const from = `
		FROM (SELECT c.*, CASE WHEN c.status = 'ATIVA' AND EXISTS (
				SELECT 1 FROM payments p WHERE p.account_id = c.account_id AND p.tx_id = c.tx_id AND p.direction = 'INBOUND'
					AND p.type IN ('PIX', 'BOOK_TRANSFER') AND p.status = 'SETTLED') THEN 'CONCLUIDA' ELSE c.status END AS shown
			FROM charges c
			WHERE c.account_id = $1 AND c.kind = $8 AND c.created_at >= $2 AND c.created_at < $3
				AND ($4 = '' OR c.debtor->>'cpf' = $4) AND ($5 = '' OR c.debtor->>'cnpj' = $5)
				AND ($6::boolean IS NULL OR (c.location_id IS NOT NULL) = $6)) c
		LEFT JOIN charge_locations l ON l.id = c.location_id
		WHERE ($7 = '' OR c.shown = $7)`
	args := []any{q.AccountID, q.From, q.To, q.CPF, q.CNPJ, q.LocationPresent, q.Status, kindOf(q.Kind)}
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		if isBadInput(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	rows, err := p.pool.Query(ctx, `SELECT `+chargeColumns+from+` ORDER BY c.created_at, c.tx_id LIMIT $9 OFFSET $10`,
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Charge
	for rows.Next() {
		c, err := scanCharge(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (p *Postgres) Locations(ctx context.Context, q LocationQuery) ([]Location, int, error) {
	const from = `
		FROM charge_locations l LEFT JOIN charges c ON c.location_id = l.id
		WHERE l.account_id = $1 AND l.created_at >= $2 AND l.created_at < $3
			AND ($4::boolean IS NULL OR (c.tx_id IS NOT NULL) = $4) AND ($5 = '' OR l.kind = $5)`
	args := []any{q.AccountID, q.From, q.To, q.TxIDPresent, q.Kind}
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		if isBadInput(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	rows, err := p.pool.Query(ctx, `SELECT `+locationColumns+from+` ORDER BY l.created_at, l.id LIMIT $6 OFFSET $7`,
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Location
	for rows.Next() {
		var l Location
		if err := rows.Scan(&l.ID, &l.Token, &l.AccountID, &l.TxID, &l.CreatedAt, &l.Kind); err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	return out, total, rows.Err()
}

func (p *Postgres) Unbind(ctx context.Context, accountID string, id int64) (Location, bool, error) {
	l, found, err := p.Location(ctx, accountID, id)
	if err != nil || !found {
		return Location{}, found, err
	}
	if _, err := p.pool.Exec(ctx, `UPDATE charges SET location_id = NULL WHERE account_id = $1 AND location_id = $2`,
		accountID, id); err != nil {
		return Location{}, false, err
	}
	l.TxID = ""
	return l, true, nil
}

// UpdateCharge stores c and its revision; false when the revision moved on or c.Location is taken meanwhile.
func (p *Postgres) UpdateCharge(ctx context.Context, c Charge) (bool, error) {
	info, debtor, terms, err := marshalExtra(c)
	if err != nil {
		return false, err
	}
	withdrawal, err := marshalWithdrawal(c)
	if err != nil {
		return false, err
	}
	updated := false
	err = db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE charges SET revision = $3, status = $4, key = $5, amount_cents = $6, editable = $7, expiration = $8,
				payer_request = $9, info = $10, debtor = $11, location_id = $12, due_date = $13, validity_after_due = $14,
				due_terms = $15, withdrawal = $16
			WHERE account_id = $1 AND tx_id = $2 AND revision = $3 - 1`,
			c.AccountID, c.TxID, c.Revision, c.Status, c.Key, c.AmountCents, c.Editable, c.Expiration, c.PayerRequest, info,
			debtor, locationID(c), dueDate(c), c.ValidityAfterDue, terms, withdrawal)
		if err != nil || tag.RowsAffected() != 1 {
			return err
		}
		updated = true
		return insertRevision(ctx, tx, c, clock.Now())
	})
	if isCode(err, "23505") {
		return false, nil
	}
	return updated && err == nil, err
}

func (p *Postgres) SetStatus(ctx context.Context, accountID, txID, status string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE charges SET status = $3 WHERE account_id = $1 AND tx_id = $2 AND status = $4`,
		accountID, txID, status, pix.CobActive)
	return tag.RowsAffected() == 1, err
}

func marshalExtra(c Charge) (info, debtor, terms []byte, err error) {
	list := c.Info
	if list == nil {
		list = []pix.InfoAdicional{}
	}
	if info, err = json.Marshal(list); err != nil {
		return nil, nil, nil, err
	}
	if c.Debtor != nil {
		if debtor, err = json.Marshal(c.Debtor); err != nil {
			return nil, nil, nil, err
		}
	}
	terms, err = json.Marshal(c.Terms)
	return info, debtor, terms, err
}

// marshalWithdrawal is the valor.retirada of c, nil (NULL) when it has none.
func marshalWithdrawal(c Charge) ([]byte, error) {
	if c.Withdrawal == nil {
		return nil, nil
	}
	return json.Marshal(c.Withdrawal)
}

func kindOf(kind string) string {
	if kind == "" {
		return KindCob
	}
	return kind
}

func dueDate(c Charge) *time.Time {
	if c.DueDate.IsZero() {
		return nil
	}
	return &c.DueDate
}

func isBadInput(err error) bool {
	return isCode(err, "22P02") || isCode(err, "22021")
}

func isCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
