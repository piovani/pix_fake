package med

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"pixfake/wallet/internal/platform/audit"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/db"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

const reportColumns = `id, transaction_id, COALESCE(payment_id::text, ''), COALESCE(account_id::text, ''), status, situation, details,
	amount_cents, COALESCE(block_id::text, ''), blocked_cents, block_status, result, funds_recovery_id, created_at, updated_at`

func scanReport(row pgx.Row) (Report, error) {
	var r Report
	err := row.Scan(&r.ID, &r.TransactionID, &r.PaymentID, &r.AccountID, &r.Status, &r.Situation, &r.Details,
		&r.AmountCents, &r.BlockID, &r.BlockedCents, &r.BlockStatus, &r.Result, &r.FundsRecoveryID, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (p *Postgres) Report(ctx context.Context, id string) (Report, bool, error) {
	r, err := scanReport(p.pool.QueryRow(ctx, `SELECT `+reportColumns+` FROM med_reports WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Report{}, false, nil
	}
	return r, err == nil, err
}

func (p *Postgres) SaveReport(ctx context.Context, r Report) error {
	return db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		var before string
		err := tx.QueryRow(ctx, `SELECT result FROM med_reports WHERE id = $1 FOR UPDATE`, r.ID).Scan(&before)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `
		INSERT INTO med_reports (id, transaction_id, payment_id, account_id, status, situation, details, amount_cents,
			block_id, blocked_cents, block_status, result, funds_recovery_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO UPDATE SET payment_id = EXCLUDED.payment_id, account_id = EXCLUDED.account_id,
			status = EXCLUDED.status, situation = EXCLUDED.situation, details = EXCLUDED.details, block_id = EXCLUDED.block_id,
			blocked_cents = EXCLUDED.blocked_cents, block_status = EXCLUDED.block_status, result = EXCLUDED.result,
			updated_at = EXCLUDED.updated_at`,
			r.ID, r.TransactionID, nullable(r.PaymentID), nullable(r.AccountID), r.Status, r.Situation, r.Details, r.AmountCents,
			nullable(r.BlockID), r.BlockedCents, r.BlockStatus, r.Result, r.FundsRecoveryID, r.CreatedAt, r.UpdatedAt); err != nil {
			return err
		}
		// the analysis is what an operator does to the account
		if r.Result == "" || before != "" || r.AccountID == "" {
			return nil
		}
		return audit.Record(ctx, tx, r.AccountID, audit.ReportAnalysed, r.ID, map[string]any{"result": r.Result})
	})
}

func (p *Postgres) BlockedFor(ctx context.Context, transactionID string) (Report, bool, error) {
	r, err := scanReport(p.pool.QueryRow(ctx, `SELECT `+reportColumns+` FROM med_reports
		WHERE transaction_id = $1 AND result = 'AGREED' AND block_status = 'HELD' ORDER BY created_at LIMIT 1`, transactionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Report{}, false, nil
	}
	return r, err == nil, err
}

func (p *Postgres) AwaitingAnalysis(ctx context.Context) ([]Report, error) {
	return p.reports(ctx, `status = 'ACKNOWLEDGED' AND result = '' ORDER BY created_at`)
}

func (p *Postgres) ReportsOfRecovery(ctx context.Context, recoveryID string) ([]Report, error) {
	return p.reports(ctx, `funds_recovery_id = $1 AND funds_recovery_id <> '' ORDER BY created_at`, recoveryID)
}

func (p *Postgres) reports(ctx context.Context, where string, args ...any) ([]Report, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+reportColumns+` FROM med_reports WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const refundColumns = `id, transaction_id, COALESCE(payment_id::text, ''), reason, amount_cents, status, request_id::text,
	return_cents, COALESCE(return_payment_id::text, ''), result, rejection_reason, created_at, updated_at`

func scanRefund(row pgx.Row) (Refund, error) {
	var f Refund
	err := row.Scan(&f.ID, &f.TransactionID, &f.PaymentID, &f.Reason, &f.AmountCents, &f.Status, &f.RequestID,
		&f.ReturnCents, &f.ReturnPaymentID, &f.Result, &f.RejectionReason, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

func (p *Postgres) Refund(ctx context.Context, id string) (Refund, bool, error) {
	f, err := scanRefund(p.pool.QueryRow(ctx, `SELECT `+refundColumns+` FROM med_refunds WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Refund{}, false, nil
	}
	return f, err == nil, err
}

func (p *Postgres) InsertRefund(ctx context.Context, f Refund) (Refund, bool, error) {
	stored, err := scanRefund(p.pool.QueryRow(ctx, `
		INSERT INTO med_refunds (id, transaction_id, reason, amount_cents, status, request_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING
		RETURNING `+refundColumns, f.ID, f.TransactionID, f.Reason, f.AmountCents, f.Status, f.RequestID, f.CreatedAt, f.UpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, _, err := p.Refund(ctx, f.ID)
		return existing, false, err
	}
	return stored, err == nil, err
}

func (p *Postgres) SaveRefund(ctx context.Context, f Refund) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE med_refunds SET payment_id = $2, status = $3, return_cents = $4, return_payment_id = $5, result = $6,
			rejection_reason = $7, updated_at = $8
		WHERE id = $1`,
		f.ID, nullable(f.PaymentID), f.Status, f.ReturnCents, nullable(f.ReturnPaymentID), f.Result, f.RejectionReason, f.UpdatedAt)
	return err
}

func (p *Postgres) Returning(ctx context.Context, limit int) ([]Refund, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+refundColumns+` FROM med_refunds WHERE status = 'RETURNING' ORDER BY created_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Refund
	for rows.Next() {
		f, err := scanRefund(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (p *Postgres) Watermark(ctx context.Context, name string) (time.Time, error) {
	var at time.Time
	err := p.pool.QueryRow(ctx, `SELECT at FROM med_watermarks WHERE name = $1`, name).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return at, err
}

func (p *Postgres) SetWatermark(ctx context.Context, name string, at time.Time) error {
	if at.IsZero() {
		return nil
	}
	_, err := p.pool.Exec(ctx, `
		INSERT INTO med_watermarks (name, at) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET at = GREATEST(med_watermarks.at, EXCLUDED.at)`, name, at)
	return err
}

func (p *Postgres) EventPosition(ctx context.Context, name string) (EventPosition, error) {
	var pos EventPosition
	err := p.pool.QueryRow(ctx, `SELECT cursor, last_id FROM med_event_position WHERE name = $1`, name).Scan(&pos.Cursor, &pos.LastID)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventPosition{}, nil
	}
	return pos, err
}

func (p *Postgres) SetEventPosition(ctx context.Context, name string, pos EventPosition) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO med_event_position (name, cursor, last_id) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET cursor = EXCLUDED.cursor, last_id = GREATEST(med_event_position.last_id, EXCLUDED.last_id)`,
		name, pos.Cursor, pos.LastID)
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

const contestColumns = `id::text, account_id::text, payment_id::text, transaction_id, request_id::text, situation, details, amount_cents,
	status, report_id, refund_id, refunded_cents, return_id, rejection, track_funds, funds_recovery_id, created_at, updated_at`

func scanContest(row pgx.Row) (Contest, error) {
	var c Contest
	err := row.Scan(&c.ID, &c.AccountID, &c.PaymentID, &c.TransactionID, &c.RequestID, &c.Situation, &c.Details, &c.AmountCents,
		&c.Status, &c.ReportID, &c.RefundID, &c.RefundedCents, &c.ReturnID, &c.Rejection, &c.TrackFunds, &c.FundsRecoveryID, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (p *Postgres) contestWhere(ctx context.Context, where string, arg any) (Contest, bool, error) {
	c, err := scanContest(p.pool.QueryRow(ctx, `SELECT `+contestColumns+` FROM med_contests WHERE `+where, arg))
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Contest{}, false, nil
	}
	return c, err == nil, err
}

func (p *Postgres) InsertContest(ctx context.Context, c Contest) (Contest, bool, error) {
	var stored Contest
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) (err error) {
		if stored, err = scanContest(tx.QueryRow(ctx, `
		INSERT INTO med_contests (account_id, payment_id, transaction_id, request_id, situation, details, amount_cents, status, track_funds,
			created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (request_id) DO NOTHING
		RETURNING `+contestColumns,
			c.AccountID, c.PaymentID, c.TransactionID, c.RequestID, c.Situation, c.Details, c.AmountCents, c.Status, c.TrackFunds, c.CreatedAt, c.UpdatedAt)); err != nil {
			return err
		}
		return audit.Record(ctx, tx, stored.AccountID, audit.ContestOpened, stored.ID,
			map[string]any{"payment_id": stored.PaymentID, "amount_cents": stored.AmountCents})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		existing, _, err := p.contestWhere(ctx, `request_id = $1`, c.RequestID)
		return existing, false, err
	case isCode(err, "23505"):
		return Contest{}, false, ErrAlreadyContested
	}
	return stored, err == nil, err
}

func (p *Postgres) Contest(ctx context.Context, id string) (Contest, bool, error) {
	return p.contestWhere(ctx, `id = $1`, id)
}

func (p *Postgres) ContestByReport(ctx context.Context, reportID string) (Contest, bool, error) {
	return p.contestWhere(ctx, `report_id = $1 AND report_id <> ''`, reportID)
}

func (p *Postgres) ContestByRefund(ctx context.Context, refundID string) (Contest, bool, error) {
	return p.contestWhere(ctx, `refund_id = $1 AND refund_id <> ''`, refundID)
}

func (p *Postgres) ContestByRecovery(ctx context.Context, recoveryID string) (Contest, bool, error) {
	return p.contestWhere(ctx, `funds_recovery_id = $1 AND funds_recovery_id <> ''`, recoveryID)
}

func (p *Postgres) contests(ctx context.Context, query string, args ...any) ([]Contest, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+contestColumns+` FROM med_contests WHERE `+query, args...)
	if isCode(err, "22P02") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contest
	for rows.Next() {
		c, err := scanContest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if isCode(rows.Err(), "22P02") {
		return nil, nil
	}
	return out, rows.Err()
}

func (p *Postgres) ContestsOf(ctx context.Context, accountID string) ([]Contest, error) {
	return p.contests(ctx, `account_id = $1 ORDER BY created_at DESC, id LIMIT 100`, accountID)
}

func (p *Postgres) ContestsToSubmit(ctx context.Context, limit int) ([]Contest, error) {
	return p.contests(ctx, `status IN ('OPENING', 'AGREED') AND updated_at < $2 ORDER BY updated_at LIMIT $1`,
		limit, clock.Now().Add(-10*time.Second))
}

func (p *Postgres) RecoveriesToCheck(ctx context.Context, limit int) ([]Contest, error) {
	return p.contests(ctx, `funds_recovery_id <> '' AND status IN ('REPORTED', 'REFUND_REQUESTED') AND updated_at < $2
		ORDER BY updated_at LIMIT $1`, limit, clock.Now().Add(-time.Hour))
}

func (p *Postgres) SaveContest(ctx context.Context, c Contest) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE med_contests SET status = $2, report_id = $3, refund_id = $4, refunded_cents = $5, return_id = $6, rejection = $7,
			funds_recovery_id = $8, updated_at = $9
		WHERE id = $1`, c.ID, c.Status, c.ReportID, c.RefundID, c.RefundedCents, c.ReturnID, c.Rejection, c.FundsRecoveryID, c.UpdatedAt)
	return err
}

func isCode(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}
