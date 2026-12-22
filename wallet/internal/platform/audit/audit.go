// Package audit keeps the trail of what changed an account. It only inserts and reads: there is no way here to change
// or remove a row.
package audit

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	KeyRegistered  = "KEY_REGISTERED"
	KeyRemoved     = "KEY_REMOVED"
	PaymentCreated = "PAYMENT_CREATED"
	// PaymentDiscarded follows PaymentCreated when nothing moved and the attempt was forgotten.
	PaymentDiscarded  = "PAYMENT_DISCARDED"
	LimitChanged      = "LIMIT_CHANGED"
	ContestOpened     = "CONTEST_OPENED"
	ScheduleCreated   = "SCHEDULE_CREATED"
	ScheduleCancelled = "SCHEDULE_CANCELLED"
	ReportAnalysed    = "REPORT_ANALYSED"
	ReportResent      = "REPORT_RESENT"
)

// System is the actor of what nobody asked for in this call, such as the worker's jobs.
const System = "system"

type actorKey struct{}

// WithActor records who the call acts as.
func WithActor(ctx context.Context, actor string) context.Context {
	if actor == "" {
		return ctx
	}
	return context.WithValue(ctx, actorKey{}, actor)
}

func actor(ctx context.Context) string {
	if a, ok := ctx.Value(actorKey{}).(string); ok {
		return a
	}
	return System
}

// Record writes the row in the transaction of the change, so that both happen or neither. details holds no personal data.
func Record(ctx context.Context, tx pgx.Tx, accountID, action, subjectID string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit_log (account_id, actor, action, subject_id, details) VALUES ($1, $2, $3, $4, $5)`,
		accountID, actor(ctx), action, subjectID, details)
	return err
}

type Entry struct {
	At        time.Time
	Actor     string
	Action    string
	SubjectID string
	Details   map[string]any
}

// Of returns the trail of an account, oldest first.
func Of(ctx context.Context, pool *pgxpool.Pool, accountID string) ([]Entry, error) {
	rows, err := pool.Query(ctx, `SELECT at, actor, action, subject_id, details FROM audit_log WHERE account_id::text = $1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Entry])
}
