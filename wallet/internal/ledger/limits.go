package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // the limits are of days and nights in Brasília

	"github.com/jackc/pgx/v5"

	"pixfake/wallet/internal/platform/audit"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/db"
)

var ErrLimitExceeded = errors.New("ledger: over the payer's limit")

type LimitKind string

const (
	LimitPerTransaction LimitKind = "PER_TRANSACTION"
	LimitDaily          LimitKind = "DAILY"
	LimitNight          LimitKind = "NIGHT"
)

var limitColumns = map[LimitKind]string{
	LimitPerTransaction: "per_transaction_limit_cents",
	LimitDaily:          "daily_limit_cents",
	LimitNight:          "night_limit_cents",
}

// Limits are what an account may send, in centavos.
type Limits struct {
	PerTransaction, Daily, Night int64
}

func (l Limits) of(k LimitKind) int64 {
	switch k {
	case LimitPerTransaction:
		return l.PerTransaction
	case LimitDaily:
		return l.Daily
	}
	return l.Night
}

// LimitPolicy is what the wallet gives an account that chose nothing.
type LimitPolicy struct {
	Default              Limits
	NightStart, NightEnd int // hours of the day in Brasília
	IncreaseDelay        time.Duration
	// At most VelocityMax payments of an account within VelocityWindow; 0 does not count.
	VelocityMax    int
	VelocityWindow time.Duration
}

var brasilia = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err) // embedded by time/tzdata
	}
	return loc
}()

// WithLimits turns the payer limits on: without it nothing is limited.
func (l *Ledger) WithLimits(p LimitPolicy) *Ledger {
	l.policy = &p
	return l
}

// WithClock replaces the clock of the limits (tests).
func (l *Ledger) WithClock(now func() time.Time) *Ledger {
	l.now = now
	return l
}

func (l *Ledger) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return clock.Now()
}

// Spend marks a reservation or a transfer as money the holder sends, which the limits apply to. Returns and refunds are
// not.
type Spend struct {
	ToPerson   bool // the payee is a natural person
	Unattended bool // a debit the holder authorised beforehand
}

// night tells whether now is in the night, and since when the night or the day being counted runs.
func (p LimitPolicy) window(now time.Time) (inNight bool, nightSince, daySince time.Time) {
	t := now.In(brasilia)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, brasilia)
	start := time.Date(t.Year(), t.Month(), t.Day(), p.NightStart, 0, 0, 0, brasilia)
	switch {
	case t.Hour() >= p.NightStart:
		return true, start, day
	case t.Hour() < p.NightEnd:
		return true, start.AddDate(0, 0, -1), day
	}
	return false, time.Time{}, day
}

// spend refuses what goes over a limit and records the rest, in the transaction that moves the money.
func (l *Ledger) spend(ctx context.Context, tx pgx.Tx, accountID string, cents int64, reference string, s Spend) error {
	if l.policy == nil {
		return nil
	}
	// the lock makes payments of one account count one after the other
	limits, err := l.limits(ctx, tx, accountID, " FOR NO KEY UPDATE")
	if err != nil {
		return err
	}
	now := l.clock()
	inNight, nightSince, daySince := l.policy.window(now)
	night := s.ToPerson && !s.Unattended
	if cents > limits.PerTransaction {
		return fmt.Errorf("%w: per transaction", ErrLimitExceeded)
	}
	// a debit authorised beforehand is not the sign of a taken-over account
	if l.policy.VelocityMax > 0 && !s.Unattended {
		var recent int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM limit_usage WHERE account_id = $1 AND spent_at > $2 AND spent_at <= $3`,
			accountID, now.Add(-l.policy.VelocityWindow), now.Add(time.Minute)).Scan(&recent); err != nil {
			return err
		}
		if recent >= l.policy.VelocityMax {
			return fmt.Errorf("%w: too many payments in a short time", ErrLimitExceeded)
		}
	}
	var today, tonight int64
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(sum(amount_cents) FILTER (WHERE spent_at >= $2), 0),
			COALESCE(sum(amount_cents) FILTER (WHERE night AND spent_at >= $3), 0)
		FROM limit_usage WHERE account_id = $1 AND spent_at >= LEAST($2::timestamptz, $3::timestamptz) AND spent_at <= $4`,
		accountID, daySince, nightSince, now.Add(time.Minute)). // not what was spent with the clock ahead
		Scan(&today, &tonight)
	if err != nil {
		return err
	}
	if cents > limits.Daily-today {
		return fmt.Errorf("%w: daily", ErrLimitExceeded)
	}
	if inNight && night && cents > limits.Night-tonight {
		return fmt.Errorf("%w: night", ErrLimitExceeded)
	}
	_, err = tx.Exec(ctx, `INSERT INTO limit_usage (reference, account_id, amount_cents, night, spent_at) VALUES ($1, $2, $3, $4, $5)`,
		reference, accountID, cents, night, now)
	return err
}

type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (l *Ledger) limits(ctx context.Context, q queryer, accountID, lock string) (Limits, error) {
	var per, daily, night *int64
	err := q.QueryRow(ctx, `SELECT per_transaction_limit_cents, daily_limit_cents, night_limit_cents FROM accounts WHERE id = $1`+lock,
		accountID).Scan(&per, &daily, &night)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Limits{}, ErrAccountNotFound
	}
	if err != nil {
		return Limits{}, err
	}
	out := l.policy.Default
	for to, v := range map[*int64]*int64{&out.PerTransaction: per, &out.Daily: daily, &out.Night: night} {
		if v != nil {
			*to = *v
		}
	}
	return out, nil
}

// PendingLimit is an increase that is not in force yet.
type PendingLimit struct {
	Kind        LimitKind
	Cents       int64
	EffectiveAt time.Time
}

// Limits returns what is in force for an account and the increases that wait.
func (l *Ledger) Limits(ctx context.Context, accountID string) (Limits, []PendingLimit, error) {
	if l.policy == nil {
		return Limits{}, nil, errors.New("ledger: no limit policy")
	}
	accountID = strings.ToLower(accountID)
	limits, err := l.limits(ctx, l.pool, accountID, "")
	if err != nil {
		return Limits{}, nil, err
	}
	rows, err := l.pool.Query(ctx, `SELECT kind, cents, effective_at FROM limit_changes WHERE account_id = $1 AND applied_at IS NULL ORDER BY kind`, accountID)
	if err != nil {
		return Limits{}, nil, err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PendingLimit])
	return limits, pending, err
}

// SetLimit changes one limit: a decrease holds at once and an increase after the policy's delay. Either replaces an
// increase that was waiting.
func (l *Ledger) SetLimit(ctx context.Context, accountID string, kind LimitKind, cents int64) error {
	column, ok := limitColumns[kind]
	if !ok || l.policy == nil {
		return fmt.Errorf("ledger: unknown limit %q", kind)
	}
	if cents < 0 {
		return ErrInvalidAmount
	}
	accountID = strings.ToLower(accountID)
	return db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		limits, err := l.limits(ctx, tx, accountID, " FOR NO KEY UPDATE")
		if err != nil {
			return err
		}
		current := limits.of(kind)
		if cents > current {
			_, err = tx.Exec(ctx, `
				INSERT INTO limit_changes (account_id, kind, cents, effective_at) VALUES ($1, $2, $3, $4)
				ON CONFLICT (account_id, kind) WHERE applied_at IS NULL DO UPDATE SET cents = $3,
					effective_at = CASE WHEN limit_changes.cents = $3 THEN limit_changes.effective_at ELSE $4 END`,
				accountID, kind, cents, l.clock().Add(l.policy.IncreaseDelay))
			if err != nil {
				return err
			}
			return auditLimit(ctx, tx, accountID, kind, cents, true)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM limit_changes WHERE account_id = $1 AND kind = $2 AND applied_at IS NULL`, accountID, kind); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE accounts SET `+column+` = $2 WHERE id = $1`, accountID, cents); err != nil {
			return err
		}
		return auditLimit(ctx, tx, accountID, kind, cents, false)
	})
}

// ApplyLimits puts in force the increases whose time came.
func (l *Ledger) ApplyLimits(ctx context.Context) (applied int, _ error) {
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		applied = 0
		for kind, column := range limitColumns {
			tag, err := tx.Exec(ctx, `
				WITH due AS (
					UPDATE limit_changes SET applied_at = $2 WHERE kind = $1 AND applied_at IS NULL AND effective_at <= $2
					RETURNING account_id, cents)
				UPDATE accounts SET `+column+` = due.cents FROM due WHERE accounts.id = due.account_id`, kind, l.clock())
			if err != nil {
				return err
			}
			applied += int(tag.RowsAffected())
		}
		return nil
	})
	return applied, err
}

func auditLimit(ctx context.Context, tx pgx.Tx, accountID string, kind LimitKind, cents int64, waits bool) error {
	return audit.Record(ctx, tx, accountID, audit.LimitChanged, string(kind), map[string]any{"cents": cents, "waits": waits})
}
