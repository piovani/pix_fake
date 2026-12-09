package automatic

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/pix"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

var _ Store = (*Postgres)(nil)

const mandateColumns = `id, account_id::text, request_id, status, creditor_name, creditor_tax_id, creditor_ispb, payer_tax_id,
	payer_branch, payer_account, frequency, first_date, final_date, amount_cents, floor_cents, max_cents, contract, description,
	retries, expires_at, reason, cancelled_by, COALESCE(schedule_id::text, ''), confirmation_id, confirmed_at, created_at,
	updated_at, journey, debtor_name, debtor_tax_id, rec_created_at, authorized_at`

func scanMandate(row pgx.Row) (Mandate, bool, error) {
	var m Mandate
	var expires, confirmed, recCreated, authorized *time.Time
	err := row.Scan(&m.ID, &m.AccountID, &m.RequestID, &m.Status, &m.CreditorName, &m.CreditorTaxID, &m.CreditorISPB,
		&m.PayerTaxID, &m.PayerBranch, &m.PayerAccount, &m.Frequency, &m.FirstDate, &m.FinalDate, &m.AmountCents,
		&m.FloorCents, &m.MaxCents, &m.Contract, &m.Description, &m.Retries, &expires, &m.Reason, &m.CancelledBy,
		&m.ScheduleID, &m.ConfirmationID, &confirmed, &m.CreatedAt, &m.UpdatedAt, &m.Journey, &m.DebtorName, &m.DebtorTaxID,
		&recCreated, &authorized)
	if errors.Is(err, pgx.ErrNoRows) {
		return Mandate{}, false, nil
	}
	if err != nil {
		return Mandate{}, false, err
	}
	m.ExpiresAt, m.ConfirmedAt = deref(expires), deref(confirmed)
	m.RecCreatedAt, m.AuthorizedAt = deref(recCreated), deref(authorized)
	return m, true, nil
}

func deref(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (p *Postgres) CreateMandate(ctx context.Context, m Mandate) (Mandate, bool, error) {
	tag, err := p.pool.Exec(ctx, `INSERT INTO automatic_mandates (id, account_id, request_id, status, creditor_name,
		creditor_tax_id, creditor_ispb, payer_tax_id, payer_branch, payer_account, frequency, first_date, final_date,
		amount_cents, floor_cents, max_cents, contract, description, retries, expires_at, reason, cancelled_by, schedule_id,
		confirmation_id, confirmed_at, created_at, updated_at, journey, debtor_name, debtor_tax_id, rec_created_at,
		authorized_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,
		$31,$32)
		ON CONFLICT (id) DO NOTHING`,
		m.ID, m.AccountID, m.RequestID, m.Status, m.CreditorName, m.CreditorTaxID, m.CreditorISPB, m.PayerTaxID, m.PayerBranch,
		m.PayerAccount, m.Frequency, m.FirstDate, m.FinalDate, m.AmountCents, m.FloorCents, m.MaxCents, m.Contract,
		m.Description, m.Retries, nullTime(m.ExpiresAt), m.Reason, m.CancelledBy, nullable(m.ScheduleID), m.ConfirmationID,
		nullTime(m.ConfirmedAt), m.CreatedAt, m.UpdatedAt, max(m.Journey, 1), m.DebtorName, m.DebtorTaxID,
		nullTime(m.RecCreatedAt), nullTime(m.AuthorizedAt))
	if err != nil {
		return Mandate{}, false, err
	}
	stored, _, err := p.Mandate(ctx, m.ID)
	return stored, tag.RowsAffected() == 1, err
}

func (p *Postgres) Mandate(ctx context.Context, id string) (Mandate, bool, error) {
	return scanMandate(p.pool.QueryRow(ctx, `SELECT `+mandateColumns+` FROM automatic_mandates WHERE id = $1`, id))
}

func (p *Postgres) UpdateMandate(ctx context.Context, id string, change func(*Mandate) bool) (Mandate, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Mandate{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m, found, err := scanMandate(tx.QueryRow(ctx, `SELECT `+mandateColumns+` FROM automatic_mandates WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return Mandate{}, err
	}
	if !found {
		return Mandate{}, ErrNotFound
	}
	if before := m; !change(&m) {
		return before, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE automatic_mandates SET status = $2, max_cents = $3, reason = $4, cancelled_by = $5,
		schedule_id = $6, confirmation_id = $7, confirmed_at = $8, updated_at = $9, journey = $10, authorized_at = $11
		WHERE id = $1`,
		id, m.Status, m.MaxCents, m.Reason, m.CancelledBy, nullable(m.ScheduleID), m.ConfirmationID, nullTime(m.ConfirmedAt),
		m.UpdatedAt, max(m.Journey, 1), nullTime(m.AuthorizedAt)); err != nil {
		return Mandate{}, err
	}
	return m, tx.Commit(ctx)
}

func (p *Postgres) Mandates(ctx context.Context, accountID string) ([]Mandate, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+mandateColumns+` FROM automatic_mandates WHERE account_id = $1
		ORDER BY created_at DESC, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Mandate{}
	for rows.Next() {
		m, _, err := scanMandate(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

const instructionColumns = `end_to_end_id, mandate_id, account_id::text, tx_id, due_date, amount_cents, purpose, message,
	receiver, status, reason, COALESCE(occurrence_id::text, ''), COALESCE(payment_id::text, ''), received_at, updated_at`

func scanInstruction(row pgx.Row) (Instruction, bool, error) {
	var in Instruction
	var receiver []byte
	err := row.Scan(&in.EndToEndID, &in.MandateID, &in.AccountID, &in.TxID, &in.Date, &in.AmountCents, &in.Purpose, &in.Message,
		&receiver, &in.Status, &in.Reason, &in.OccurrenceID, &in.PaymentID, &in.ReceivedAt, &in.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Instruction{}, false, nil
	}
	if err != nil {
		return Instruction{}, false, err
	}
	in.Date = time.Date(in.Date.Year(), in.Date.Month(), in.Date.Day(), 0, 0, 0, 0, time.UTC)
	if err := json.Unmarshal(receiver, &in.Receiver); err != nil {
		return Instruction{}, false, err
	}
	return in, true, nil
}

func receiverJSON(p pix.Party) ([]byte, error) { return json.Marshal(p) }

func (p *Postgres) CreateInstruction(ctx context.Context, in Instruction) (Instruction, bool, error) {
	receiver, err := receiverJSON(in.Receiver)
	if err != nil {
		return Instruction{}, false, err
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO automatic_instructions (end_to_end_id, mandate_id, account_id, tx_id, due_date,
		amount_cents, purpose, message, receiver, status, reason, occurrence_id, payment_id, received_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT (end_to_end_id) DO NOTHING`,
		in.EndToEndID, in.MandateID, in.AccountID, in.TxID, in.Date, in.AmountCents, in.Purpose, in.Message, receiver, in.Status,
		in.Reason, nullable(in.OccurrenceID), nullable(in.PaymentID), in.ReceivedAt, in.UpdatedAt)
	if err != nil {
		return Instruction{}, false, err
	}
	stored, _, err := p.Instruction(ctx, in.EndToEndID)
	return stored, tag.RowsAffected() == 1, err
}

func (p *Postgres) Instruction(ctx context.Context, endToEndID string) (Instruction, bool, error) {
	return scanInstruction(p.pool.QueryRow(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions
		WHERE end_to_end_id = $1`, endToEndID))
}

func (p *Postgres) UpdateInstruction(ctx context.Context, endToEndID string, change func(*Instruction) bool) (Instruction, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Instruction{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, found, err := scanInstruction(tx.QueryRow(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions
		WHERE end_to_end_id = $1 FOR UPDATE`, endToEndID))
	if err != nil {
		return Instruction{}, err
	}
	if !found {
		return Instruction{}, ErrNotFound
	}
	if before := in; !change(&in) {
		return before, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE automatic_instructions SET status = $2, reason = $3, occurrence_id = $4, payment_id = $5,
		updated_at = $6 WHERE end_to_end_id = $1`, endToEndID, in.Status, in.Reason, nullable(in.OccurrenceID),
		nullable(in.PaymentID), in.UpdatedAt); err != nil {
		return Instruction{}, err
	}
	return in, tx.Commit(ctx)
}

func (p *Postgres) Instructions(ctx context.Context, mandateID string) ([]Instruction, error) {
	return p.instructions(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions WHERE mandate_id = $1
		ORDER BY received_at, end_to_end_id`, mandateID)
}

func (p *Postgres) Unfinished(ctx context.Context, limit int) ([]Instruction, error) {
	return p.instructions(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions
		WHERE status = 'SCHEDULED' AND payment_id IS NOT NULL ORDER BY updated_at LIMIT $1`, limit)
}

func (p *Postgres) instructions(ctx context.Context, sql string, args ...any) ([]Instruction, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Instruction{}
	for rows.Next() {
		in, _, err := scanInstruction(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, in)
	}
	return list, rows.Err()
}
