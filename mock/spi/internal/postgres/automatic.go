package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"pixfake/mock/spi/internal/automatic"
)

var _ automatic.Store = (*Repository)(nil)

const recurrenceColumns = `id, participant, request_id, account, branch, account_type, creditor_name, creditor_tax_id, payer_ispb,
	payer_branch, payer_account, payer_tax_id, frequency, first_date, final_date, amount_cents, floor_cents, contract, description,
	status, reason, cancelled_by, confirmation_id, payer_city, created_at, expires_at, updated_at, journey, location_token,
	charge_txid, static_key, static_amount_cents, debtor_name, debtor_tax_id`

func recurrenceArgs(r automatic.Recurrence) []any {
	return []any{r.ID, r.Participant, r.RequestID, r.Account, r.Branch, r.AccountType, r.CreditorName, r.CreditorTaxID, r.PayerISPB,
		r.PayerBranch, r.PayerAccount, r.PayerTaxID, r.Frequency, r.FirstDate, r.FinalDate, r.AmountCents, r.FloorCents, r.Contract,
		r.Description, r.Status, r.Reason, r.CancelledBy, r.ConfirmationID, r.PayerCity, r.CreatedAt, r.ExpiresAt, r.UpdatedAt,
		r.Journey, r.Token, r.ChargeTxID, r.StaticKey, r.StaticAmountCents, r.DebtorName, r.DebtorTaxID}
}

func scanRecurrence(row pgx.Row) (automatic.Recurrence, error) {
	var r automatic.Recurrence
	err := row.Scan(&r.ID, &r.Participant, &r.RequestID, &r.Account, &r.Branch, &r.AccountType, &r.CreditorName, &r.CreditorTaxID,
		&r.PayerISPB, &r.PayerBranch, &r.PayerAccount, &r.PayerTaxID, &r.Frequency, &r.FirstDate, &r.FinalDate, &r.AmountCents,
		&r.FloorCents, &r.Contract, &r.Description, &r.Status, &r.Reason, &r.CancelledBy, &r.ConfirmationID, &r.PayerCity,
		&r.CreatedAt, &r.ExpiresAt, &r.UpdatedAt, &r.Journey, &r.Token, &r.ChargeTxID, &r.StaticKey, &r.StaticAmountCents,
		&r.DebtorName, &r.DebtorTaxID)
	if errors.Is(err, pgx.ErrNoRows) {
		return automatic.Recurrence{}, automatic.ErrNotFound
	}
	return r, err
}

func (r *Repository) CreateRecurrence(ctx context.Context, rec automatic.Recurrence) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO automatic_recurrences (`+recurrenceColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34)`,
		recurrenceArgs(rec)...)
	return uniqueAs(err, automatic.ErrExists)
}

func (r *Repository) Recurrence(ctx context.Context, id string) (automatic.Recurrence, error) {
	return scanRecurrence(r.pool.QueryRow(ctx, `SELECT `+recurrenceColumns+` FROM automatic_recurrences WHERE id = $1`, id))
}

func (r *Repository) RecurrenceByToken(ctx context.Context, token string) (automatic.Recurrence, error) {
	return scanRecurrence(r.pool.QueryRow(ctx, `SELECT `+recurrenceColumns+` FROM automatic_recurrences
		WHERE location_token = $1 AND location_token <> ''`, token))
}

func (r *Repository) UpdateRecurrence(ctx context.Context, id string, change func(*automatic.Recurrence) bool) (automatic.Recurrence, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return automatic.Recurrence{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rec, err := scanRecurrence(tx.QueryRow(ctx, `SELECT `+recurrenceColumns+` FROM automatic_recurrences WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return automatic.Recurrence{}, err
	}
	if before := rec; !change(&rec) {
		return before, nil
	}
	rec.ID = id
	if _, err := tx.Exec(ctx, `UPDATE automatic_recurrences SET (`+recurrenceColumns+`) =
		($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34) WHERE id = $1`,
		recurrenceArgs(rec)...); err != nil {
		return automatic.Recurrence{}, err
	}
	return rec, tx.Commit(ctx)
}

const instructionColumns = `end_to_end_id, participant, tx_id, mandate_id, date, amount_cents, purpose, message, status, reason,
	created_at, updated_at, cancellation_id, cancellation_by, cancellation_reason, cancellation_status, cancellation_rejection`

func instructionArgs(in automatic.Instruction) []any {
	return []any{in.EndToEndID, in.Participant, in.TxID, in.MandateID, in.Date, in.AmountCents, in.Purpose, in.Message, in.Status,
		in.Reason, in.CreatedAt, in.UpdatedAt, in.CancellationID, in.CancellationBy, in.CancellationReason, in.CancellationStatus,
		in.CancellationRejection}
}

func scanInstruction(row pgx.Row) (automatic.Instruction, error) {
	var in automatic.Instruction
	err := row.Scan(&in.EndToEndID, &in.Participant, &in.TxID, &in.MandateID, &in.Date, &in.AmountCents, &in.Purpose, &in.Message,
		&in.Status, &in.Reason, &in.CreatedAt, &in.UpdatedAt, &in.CancellationID, &in.CancellationBy, &in.CancellationReason,
		&in.CancellationStatus, &in.CancellationRejection)
	if errors.Is(err, pgx.ErrNoRows) {
		return automatic.Instruction{}, automatic.ErrNotFound
	}
	return in, err
}

func (r *Repository) CreateInstruction(ctx context.Context, in automatic.Instruction) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO automatic_instructions (`+instructionColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, instructionArgs(in)...)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return automatic.ErrNotFound // no such recurrence
	}
	return uniqueAs(err, automatic.ErrExists)
}

func (r *Repository) Instruction(ctx context.Context, endToEndID string) (automatic.Instruction, error) {
	return scanInstruction(r.pool.QueryRow(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions WHERE end_to_end_id = $1`,
		endToEndID))
}

func (r *Repository) UpdateInstruction(ctx context.Context, endToEndID string, change func(*automatic.Instruction) bool) (automatic.Instruction, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return automatic.Instruction{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, err := scanInstruction(tx.QueryRow(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions
		WHERE end_to_end_id = $1 FOR UPDATE`, endToEndID))
	if err != nil {
		return automatic.Instruction{}, err
	}
	if before := in; !change(&in) {
		return before, nil
	}
	in.EndToEndID = endToEndID
	if _, err := tx.Exec(ctx, `UPDATE automatic_instructions SET (`+instructionColumns+`) =
		($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) WHERE end_to_end_id = $1`, instructionArgs(in)...); err != nil {
		return automatic.Instruction{}, err
	}
	return in, tx.Commit(ctx)
}

func (r *Repository) Instructions(ctx context.Context, mandateID string) ([]automatic.Instruction, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+instructionColumns+` FROM automatic_instructions
		WHERE mandate_id = $1 ORDER BY created_at, end_to_end_id`, mandateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []automatic.Instruction
	for rows.Next() {
		in, err := scanInstruction(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, in)
	}
	return list, rows.Err()
}

func uniqueAs(err, as error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return as
	}
	return err
}
