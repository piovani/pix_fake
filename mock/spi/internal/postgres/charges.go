package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"pixfake/mock/spi/internal/charge"
)

var _ charge.Store = (*Repository)(nil)

const chargeColumns = `participant, tx_id, token, account, name, key, amount_cents, editable, expiration, payer_request, status,
	end_to_end_id, created_at, concluded_at, reserved_by, COALESCE(to_char(due_date, 'YYYY-MM-DD'), ''), validity_after_due, terms,
	debtor_name, debtor_tax_id, withdrawal`

func scanCharge(row pgx.Row) (charge.Charge, error) {
	var c charge.Charge
	var concluded *time.Time
	var reserved *string
	var withdrawal string
	err := row.Scan(&c.Participant, &c.TxID, &c.Token, &c.Account, &c.Name, &c.Key, &c.AmountCents, &c.Editable, &c.Expiration,
		&c.PayerRequest, &c.Status, &c.EndToEndID, &c.CreatedAt, &concluded, &reserved, &c.DueDate, &c.ValidityAfterDue, &c.Terms,
		&c.DebtorName, &c.DebtorTaxID, &withdrawal)
	if errors.Is(err, pgx.ErrNoRows) {
		return charge.Charge{}, charge.ErrNotFound
	}
	if err == nil && withdrawal != "" {
		err = json.Unmarshal([]byte(withdrawal), &c.Withdrawal)
	}
	if concluded != nil {
		c.ConcludedAt = *concluded
	}
	if reserved != nil {
		c.ReservedBy = *reserved
	}
	return c, err
}

func (r *Repository) CreateCharge(ctx context.Context, c charge.Charge) error {
	withdrawal := ""
	if c.Withdrawal.Present() {
		b, err := json.Marshal(c.Withdrawal)
		if err != nil {
			return err
		}
		withdrawal = string(b)
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO charges (participant, tx_id, token, account, name, key, amount_cents, editable,
		expiration, payer_request, status, end_to_end_id, created_at, concluded_at, reserved_by, due_date, validity_after_due, terms,
		debtor_name, debtor_tax_id, withdrawal)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULL,NULLIF($14,''),NULLIF($15,'')::date,$16,$17,$18,$19,$20)`,
		c.Participant, c.TxID, c.Token, c.Account, c.Name, c.Key, c.AmountCents, c.Editable, c.Expiration, c.PayerRequest,
		c.Status, c.EndToEndID, c.CreatedAt, c.ReservedBy, c.DueDate, c.ValidityAfterDue, c.Terms, c.DebtorName, c.DebtorTaxID,
		withdrawal)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return charge.ErrExists
	}
	return err
}

func (r *Repository) ChargeByToken(ctx context.Context, token string) (charge.Charge, error) {
	return scanCharge(r.pool.QueryRow(ctx, `SELECT `+chargeColumns+` FROM charges WHERE token = $1`, token))
}

func (r *Repository) Charge(ctx context.Context, participant, txID string) (charge.Charge, error) {
	return scanCharge(r.pool.QueryRow(ctx, `SELECT `+chargeColumns+` FROM charges WHERE participant = $1 AND tx_id = $2`, participant, txID))
}

func (r *Repository) ReserveCharge(ctx context.Context, participant, txID, endToEndID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE charges SET reserved_by = $3
		WHERE participant = $1 AND tx_id = $2 AND status = 'ATIVA' AND (reserved_by IS NULL OR reserved_by = $3)`,
		participant, txID, endToEndID)
	return tag.RowsAffected() == 1, err
}

func (r *Repository) ReleaseCharge(ctx context.Context, participant, txID, endToEndID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE charges SET reserved_by = NULL
		WHERE participant = $1 AND tx_id = $2 AND status = 'ATIVA' AND reserved_by = $3`, participant, txID, endToEndID)
	return err
}

func (r *Repository) ConcludeCharge(ctx context.Context, participant, txID, endToEndID string, at time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE charges SET status = 'CONCLUIDA', end_to_end_id = $3, concluded_at = $4, reserved_by = NULL
		WHERE participant = $1 AND tx_id = $2 AND status = 'ATIVA' AND reserved_by = $3`, participant, txID, endToEndID, at)
	return tag.RowsAffected() == 1, err
}

func (r *Repository) RemoveCharge(ctx context.Context, participant, txID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE charges SET status = 'REMOVIDA_PELO_USUARIO_RECEBEDOR'
		WHERE participant = $1 AND tx_id = $2 AND status = 'ATIVA' AND reserved_by IS NULL`, participant, txID)
	if err != nil || tag.RowsAffected() == 1 {
		return err == nil, err
	}
	var held bool
	err = r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM charges
		WHERE participant = $1 AND tx_id = $2 AND status = 'ATIVA' AND reserved_by IS NOT NULL)`, participant, txID).Scan(&held)
	if err != nil {
		return false, err
	}
	if held {
		return false, charge.ErrInProgress
	}
	return false, nil
}
