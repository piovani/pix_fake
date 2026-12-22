package schedule

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"pixfake/wallet/internal/platform/audit"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const scheduleColumns = `s.id::text, s.account_id::text, s.kind, s.key, s.amount_cents, s.message, s.frequency, s.reference,
	COALESCE(s.request_id, ''), s.created_at, s.cancelled_at`

const occurrenceColumns = `o.id::text, o.schedule_id::text, o.seq, o.due_date, o.amount_cents, o.external_id, o.status,
	COALESCE(o.payment_id::text, ''), o.failure_reason, o.progress, o.attempts, o.updated_at`

func scanSchedule(row pgx.Row, extra ...any) (Schedule, error) {
	var s Schedule
	var cancelled *time.Time
	dest := append([]any{&s.ID, &s.AccountID, &s.Kind, &s.Key, &s.AmountCents, &s.Message, &s.Frequency, &s.Reference,
		&s.RequestID, &s.CreatedAt, &cancelled}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Schedule{}, err
	}
	if cancelled != nil {
		s.CancelledAt = *cancelled
	}
	return s, nil
}

func occurrenceDest(o *Occurrence) []any {
	return []any{&o.ID, &o.ScheduleID, &o.Seq, &o.Date, &o.AmountCents, &o.ExternalID, &o.Status, &o.PaymentID,
		&o.FailureReason, &o.Progress, &o.Attempts, &o.UpdatedAt}
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (p *Postgres) Create(ctx context.Context, s Schedule) (Schedule, bool, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Schedule{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO scheduled_payments (account_id, kind, key, amount_cents, message, frequency, reference, request_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (request_id) DO NOTHING RETURNING id::text`,
		s.AccountID, s.Kind, s.Key, s.AmountCents, s.Message, s.Frequency, s.Reference, nullable(s.RequestID), s.CreatedAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx, `SELECT id::text FROM scheduled_payments WHERE request_id = $1`, s.RequestID).Scan(&id); err != nil {
			return Schedule{}, false, err
		}
		stored, _, err := scheduleBy(ctx, tx, `s.id = $1`, id)
		return stored, false, err
	}
	if err != nil {
		return Schedule{}, false, err
	}
	for _, o := range s.Occurrences {
		if _, err := tx.Exec(ctx, `
			INSERT INTO scheduled_occurrences (schedule_id, seq, due_date, amount_cents, status, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, o.Seq, o.Date, o.AmountCents, o.Status, s.CreatedAt); err != nil {
			return Schedule{}, false, err
		}
	}
	if err := audit.Record(ctx, tx, s.AccountID, audit.ScheduleCreated, id,
		map[string]any{"kind": string(s.Kind), "frequency": string(s.Frequency), "amount_cents": s.AmountCents}); err != nil {
		return Schedule{}, false, err
	}
	stored, _, err := scheduleBy(ctx, tx, `s.id = $1`, id)
	if err != nil {
		return Schedule{}, false, err
	}
	return stored, true, tx.Commit(ctx)
}

func (p *Postgres) Schedule(ctx context.Context, id string) (Schedule, bool, error) {
	return scheduleBy(ctx, p.pool, `s.id = $1`, id)
}

func (p *Postgres) ScheduleOf(ctx context.Context, occurrenceID string) (Schedule, bool, error) {
	return scheduleBy(ctx, p.pool, `s.id = (SELECT schedule_id FROM scheduled_occurrences WHERE id = $1)`, occurrenceID)
}

func scheduleBy(ctx context.Context, q querier, where string, arg any) (Schedule, bool, error) {
	s, err := scanSchedule(q.QueryRow(ctx, `SELECT `+scheduleColumns+` FROM scheduled_payments s WHERE `+where, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return Schedule{}, false, nil
	}
	if err != nil {
		return Schedule{}, false, err
	}
	list := []Schedule{s}
	if err := withOccurrences(ctx, q, list); err != nil {
		return Schedule{}, false, err
	}
	return list[0], true, nil
}

func withOccurrences(ctx context.Context, q querier, list []Schedule) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	at := map[string]int{}
	for i, s := range list {
		ids[i], at[s.ID] = s.ID, i
	}
	rows, err := q.Query(ctx, `SELECT `+occurrenceColumns+` FROM scheduled_occurrences o
		WHERE o.schedule_id = ANY($1::uuid[]) ORDER BY o.due_date, o.seq`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var o Occurrence
		if err := rows.Scan(occurrenceDest(&o)...); err != nil {
			return err
		}
		i := at[o.ScheduleID]
		list[i].Occurrences = append(list[i].Occurrences, o)
	}
	return rows.Err()
}

func (p *Postgres) List(ctx context.Context, accountID string, kind Kind) ([]Schedule, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+scheduleColumns+` FROM scheduled_payments s
		WHERE s.account_id = $1 AND s.kind = $2 ORDER BY s.created_at DESC, s.id`, accountID, kind)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Schedule, error) { return scanSchedule(r) })
	if err != nil {
		return nil, err
	}
	return list, withOccurrences(ctx, p.pool, list)
}

func (p *Postgres) AddOccurrence(ctx context.Context, o Occurrence, at time.Time) (Occurrence, bool, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Occurrence{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// the lock orders the additions to a series, so the sequence numbers do not collide
	if _, err := tx.Exec(ctx, `SELECT 1 FROM scheduled_payments WHERE id = $1 FOR UPDATE`, o.ScheduleID); err != nil {
		return Occurrence{}, false, err
	}
	var stored Occurrence
	if o.ExternalID != "" {
		err := tx.QueryRow(ctx, `SELECT `+occurrenceColumns+` FROM scheduled_occurrences o
			WHERE o.schedule_id = $1 AND o.external_id = $2`, o.ScheduleID, o.ExternalID).Scan(occurrenceDest(&stored)...)
		if err == nil {
			return stored, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Occurrence{}, false, err
		}
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO scheduled_occurrences AS o (schedule_id, seq, due_date, amount_cents, external_id, status, updated_at)
		VALUES ($1, (SELECT COALESCE(MAX(seq), 0) + 1 FROM scheduled_occurrences WHERE schedule_id = $1), $2, $3, $4, $5, $6)
		RETURNING `+occurrenceColumns,
		o.ScheduleID, o.Date, o.AmountCents, o.ExternalID, o.Status, at).Scan(occurrenceDest(&stored)...)
	if err != nil {
		return Occurrence{}, false, err
	}
	return stored, true, tx.Commit(ctx)
}

// An occurrence is being executed while claimed, and once its executor recorded progress (until it finishes).
const notStarted = `o.status = 'SCHEDULED' AND o.progress = '' AND (o.claim_token IS NULL OR o.claimed_until < $2)`

func (p *Postgres) Cancel(ctx context.Context, scheduleID, occurrenceID string, at time.Time) (int, error) {
	var cancelled int
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		column, id := "o.schedule_id", scheduleID
		if occurrenceID != "" {
			column, id = "o.id", occurrenceID
		} else if _, err := tx.Exec(ctx, `UPDATE scheduled_payments SET cancelled_at = $2 WHERE id = $1 AND cancelled_at IS NULL`,
			scheduleID, at); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE scheduled_occurrences o SET status = 'CANCELLED', claim_token = NULL,
			claimed_until = NULL, updated_at = $2 WHERE `+column+` = $1 AND `+notStarted, id, at)
		if err != nil {
			return err
		}
		if cancelled = int(tag.RowsAffected()); cancelled == 0 {
			return nil
		}
		var accountID string
		if err := tx.QueryRow(ctx, `SELECT account_id::text FROM scheduled_payments WHERE id = $1`, scheduleID).Scan(&accountID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, accountID, audit.ScheduleCancelled, scheduleID,
			map[string]any{"occurrence_id": occurrenceID, "occurrences": cancelled})
	})
	return cancelled, err
}

func (p *Postgres) Claim(ctx context.Context, kinds []Kind, today, now, until time.Time, limit int) ([]Claim, error) {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	rows, err := p.pool.Query(ctx, `
		UPDATE scheduled_occurrences o SET claim_token = gen_random_uuid(), claimed_until = $3, attempts = o.attempts + 1
		FROM scheduled_payments s
		WHERE s.id = o.schedule_id AND o.id IN (
			SELECT o2.id FROM scheduled_occurrences o2 JOIN scheduled_payments s2 ON s2.id = o2.schedule_id
			WHERE o2.status = 'SCHEDULED' AND o2.due_date <= $1 AND (o2.claimed_until IS NULL OR o2.claimed_until < $2)
				AND s2.kind = ANY($4)
			ORDER BY o2.due_date, o2.seq LIMIT $5 FOR UPDATE OF o2 SKIP LOCKED)
		RETURNING o.claim_token::text, o.claimed_until, `+scheduleColumns+`, `+occurrenceColumns,
		today, now, until, names, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Claim, error) {
		var c Claim
		var cancelled *time.Time
		s := &c.Schedule
		dest := append([]any{&c.Token, &c.Until, &s.ID, &s.AccountID, &s.Kind, &s.Key, &s.AmountCents, &s.Message,
			&s.Frequency, &s.Reference, &s.RequestID, &s.CreatedAt, &cancelled}, occurrenceDest(&c.Occurrence)...)
		if err := r.Scan(dest...); err != nil {
			return Claim{}, err
		}
		if cancelled != nil {
			s.CancelledAt = *cancelled
		}
		return c, nil
	})
}

func (p *Postgres) Checkpoint(ctx context.Context, c Claim, progress string, at time.Time) error {
	tag, err := p.pool.Exec(ctx, `UPDATE scheduled_occurrences SET progress = $3, updated_at = $4
		WHERE id = $1 AND claim_token = $2 AND status = 'SCHEDULED'`, c.Occurrence.ID, c.Token, progress, at)
	if err == nil && tag.RowsAffected() == 0 {
		return errLostClaim
	}
	return err
}

func (p *Postgres) Finish(ctx context.Context, c Claim, f Finish, at time.Time) error {
	var due *time.Time
	if !f.RetryOn.IsZero() {
		due = &f.RetryOn
	}
	var notBefore *time.Time
	if !f.NotBefore.IsZero() {
		notBefore = &f.NotBefore
	}
	tag, err := p.pool.Exec(ctx, `
		UPDATE scheduled_occurrences SET status = $3, payment_id = $4, failure_reason = CASE WHEN $5 = '' THEN failure_reason ELSE $5 END,
			due_date = COALESCE($6, due_date), claim_token = NULL, claimed_until = $7, updated_at = $8
		WHERE id = $1 AND claim_token = $2 AND status = 'SCHEDULED'`,
		c.Occurrence.ID, c.Token, f.Status, nullable(f.PaymentID), f.Reason, due, notBefore, at)
	if err == nil && tag.RowsAffected() == 0 {
		return errLostClaim
	}
	return err
}
