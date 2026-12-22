package ledger

import (
	"context"
	"errors"
	"pixfake/wallet/internal/platform/clock"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/platform/db"
)

var (
	ErrAccountNotFound     = errors.New("ledger: account not found")
	ErrAccountExists       = errors.New("ledger: account already exists")
	ErrInsufficientFunds   = errors.New("ledger: insufficient funds")
	ErrInvalidAmount       = errors.New("ledger: amount must be positive")
	ErrInvalidReference    = errors.New("ledger: reference is required")
	ErrReservationNotFound = errors.New("ledger: reservation not found")
	ErrReservationClosed   = errors.New("ledger: reservation already closed")
	ErrReferenceConflict   = errors.New("ledger: reference reused with other data")
	ErrSameAccount         = errors.New("ledger: same account on both sides")
	ErrAccountNotActive    = errors.New("ledger: account not active")
)

// Holders says who the holder of an account is. The ledger asks it on every read of an account: the name and the tax id of an
// Account come from the customer, the accounts table keeps neither.
type Holders interface {
	HolderOf(ctx context.Context, accountID string) (name, taxID string, found bool, err error)
	// OpenHolder makes holderID the owner and holder of a new account; empty makes a customer with the account's id from
	// name and taxID. A holderID that names no customer is an error.
	OpenHolder(ctx context.Context, accountID, holderID, name, taxID string) error
}

// Branch and Number match what the DICT holds, so the wallet recognizes its own keys.
type Account struct {
	ID         string // empty on Open means "generate one"
	Branch     string
	Number     string
	HolderName string
	TaxID      string
	// HolderID is the customer that holds the account, on Open: empty makes a new customer with the
	// account's id from HolderName and TaxID. It is not read back (the holder comes from Holders).
	HolderID string
	Type     string        // CACC (the default), SVGS or TRAN
	Status   AccountStatus // Active when opened

	// 0 means no limit.
	ReceiveLimitCents int64
	OpenedAt          time.Time // set when read
}

// A blocked or closed account cannot spend, or be the payee of a transfer.
type AccountStatus string

const (
	Active  AccountStatus = "ACTIVE"
	Blocked AccountStatus = "BLOCKED"
	Closed  AccountStatus = "CLOSED"
)

type Balance struct {
	AvailableCents int64
	ReservedCents  int64
}

type ReservationStatus string

const (
	Held     ReservationStatus = "HELD"
	Settled  ReservationStatus = "SETTLED"
	Released ReservationStatus = "RELEASED"
)

type Reservation struct {
	ID          string
	AccountID   string
	AmountCents int64
	Reference   string
	Status      ReservationStatus
	CreatedAt   time.Time // set when listed by HeldBefore
}

type entryKind string

const (
	kindCredit  entryKind = "CREDIT"
	kindReserve entryKind = "RESERVE"
	kindSettle  entryKind = "SETTLE"
	kindRelease entryKind = "RELEASE"
	kindDebit   entryKind = "DEBIT"
)

type Ledger struct {
	pool    *pgxpool.Pool
	holders Holders
	policy  *LimitPolicy
	now     func() time.Time
}

// New is a ledger that reads the holder of the accounts it returns from holders, and opens the holder of the accounts it makes.
func New(pool *pgxpool.Pool, holders Holders) *Ledger { return &Ledger{pool: pool, holders: holders} }

// withHolder sets the name and the tax id of a from its holder, when it has one.
func (l *Ledger) withHolder(ctx context.Context, a Account) (Account, error) {
	name, taxID, found, err := l.holders.HolderOf(ctx, a.ID)
	if err != nil {
		return Account{}, err
	}
	if found {
		a.HolderName, a.TaxID = name, taxID
	}
	return a, nil
}

func (l *Ledger) Open(ctx context.Context, a Account) (Account, error) {
	err := l.pool.QueryRow(ctx, `
		INSERT INTO accounts (id, branch, number, account_type)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, COALESCE(NULLIF($4, ''), 'CACC'))
		RETURNING id, account_type, status, COALESCE(receive_limit_cents, 0), created_at`,
		strings.ToLower(a.ID), a.Branch, a.Number, a.Type).Scan(&a.ID, &a.Type, &a.Status, &a.ReceiveLimitCents, &a.OpenedAt)
	if isCode(err, "23505") {
		return Account{}, ErrAccountExists
	}
	if err != nil {
		return a, err
	}
	if err := l.holders.OpenHolder(ctx, a.ID, a.HolderID, a.HolderName, a.TaxID); err != nil {
		// The account was made a moment ago and has no entries: take it back, so a failed Open leaves nothing.
		if _, derr := l.pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, a.ID); derr != nil {
			return Account{}, errors.Join(err, derr)
		}
		return Account{}, err
	}
	return a, nil
}

func (l *Ledger) Account(ctx context.Context, accountID string) (Account, error) {
	var a Account
	err := l.pool.QueryRow(ctx, `
		SELECT id, branch, number, account_type, status, COALESCE(receive_limit_cents, 0), created_at FROM accounts WHERE id = $1`,
		strings.ToLower(accountID)).Scan(&a.ID, &a.Branch, &a.Number, &a.Type, &a.Status, &a.ReceiveLimitCents, &a.OpenedAt)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return a, err
	}
	return l.withHolder(ctx, a)
}

// NotActive lists the accounts that are blocked or closed, without their holders.
func (l *Ledger) NotActive(ctx context.Context) ([]Account, error) {
	rows, err := l.pool.Query(ctx, `SELECT id::text, branch, number, status FROM accounts WHERE status <> $1 ORDER BY branch, number`, Active)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (a Account, err error) {
		return a, row.Scan(&a.ID, &a.Branch, &a.Number, &a.Status)
	})
}

func (l *Ledger) SetStatus(ctx context.Context, accountID string, status AccountStatus) error {
	tag, err := l.pool.Exec(ctx, `UPDATE accounts SET status = $2,
		closed_at = CASE WHEN $2 = 'CLOSED' THEN COALESCE(closed_at, $3) END WHERE id = $1`, strings.ToLower(accountID), status, clock.Now())
	if isCode(err, "22P02") || (err == nil && tag.RowsAffected() == 0) {
		return ErrAccountNotFound
	}
	return err
}

// 0 removes the limit.
func (l *Ledger) SetReceiveLimit(ctx context.Context, accountID string, cents int64) error {
	if cents < 0 {
		return ErrInvalidAmount
	}
	var limit *int64
	if cents > 0 {
		limit = &cents
	}
	tag, err := l.pool.Exec(ctx, `UPDATE accounts SET receive_limit_cents = $2 WHERE id = $1`, strings.ToLower(accountID), limit)
	if isCode(err, "22P02") || (err == nil && tag.RowsAffected() == 0) {
		return ErrAccountNotFound
	}
	return err
}

func notSpendable(ctx context.Context, tx pgx.Tx, accountID string) error {
	var status AccountStatus
	if err := tx.QueryRow(ctx, `SELECT status FROM accounts WHERE id = $1`, accountID).Scan(&status); err != nil {
		return err
	}
	if status != Active {
		return ErrAccountNotActive
	}
	return ErrInsufficientFunds
}

func (l *Ledger) AccountByNumber(ctx context.Context, branch, number string) (Account, error) {
	var a Account
	err := l.pool.QueryRow(ctx, `
		SELECT id, branch, number, account_type, status, COALESCE(receive_limit_cents, 0), created_at FROM accounts WHERE branch = $1 AND number = $2`,
		branch, number).Scan(&a.ID, &a.Branch, &a.Number, &a.Type, &a.Status, &a.ReceiveLimitCents, &a.OpenedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return a, err
	}
	return l.withHolder(ctx, a)
}

type MovementKind string

const (
	Credited MovementKind = "CREDITED"
	Debited  MovementKind = "DEBITED"
)

// A reservation and its release are not movements.
type Movement struct {
	ID          int64
	Kind        MovementKind
	AmountCents int64
	Reference   string
	CreatedAt   time.Time
}

// beforeID 0 means the newest.
// MovementFilter narrows the movements; a zero field does not.
type MovementFilter struct {
	From, To time.Time // From included, To not
	Kind     MovementKind
}

const movementsQuery = `
	SELECT id, kind, amount_cents, reference, created_at FROM ledger_entries
	WHERE account_id = $1 AND kind = ANY($4) AND ($2 = 0 OR id < $2)
		AND created_at >= $5 AND created_at < $6
	ORDER BY id DESC LIMIT $3`

// movementsArgs keeps the date bounds always present, so that the index on them serves the query.
func movementsArgs(accountID string, beforeID int64, limit int, filters []MovementFilter) []any {
	var f MovementFilter
	if len(filters) > 0 {
		f = filters[0]
	}
	kinds := []string{string(kindCredit), "DEBIT", string(kindSettle)}
	switch f.Kind {
	case Credited:
		kinds = kinds[:1]
	case Debited:
		kinds = kinds[1:]
	}
	if f.From.IsZero() {
		f.From = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if f.To.IsZero() {
		f.To = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return []any{strings.ToLower(accountID), beforeID, limit, kinds, f.From, f.To}
}

func (l *Ledger) Movements(ctx context.Context, accountID string, beforeID int64, limit int, filter ...MovementFilter) ([]Movement, error) {
	rows, err := l.pool.Query(ctx, movementsQuery, movementsArgs(accountID, beforeID, limit, filter)...)
	if err != nil {
		return nil, mapAccountErr(err)
	}
	defer rows.Close()
	var out []Movement
	for rows.Next() {
		var m Movement
		var kind string
		if err := rows.Scan(&m.ID, &kind, &m.AmountCents, &m.Reference, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Kind = Debited
		if kind == string(kindCredit) {
			m.Kind = Credited
		}
		out = append(out, m)
	}
	return out, mapAccountErr(rows.Err())
}

func (l *Ledger) Balance(ctx context.Context, accountID string) (Balance, error) {
	var b Balance
	err := l.pool.QueryRow(ctx, `SELECT available_cents, reserved_cents FROM accounts WHERE id = $1`,
		strings.ToLower(accountID)).Scan(&b.AvailableCents, &b.ReservedCents)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		return Balance{}, ErrAccountNotFound
	}
	return b, err
}

// Idempotent by reference.
func (l *Ledger) Credit(ctx context.Context, accountID string, cents int64, reference string) error {
	if cents <= 0 {
		return ErrInvalidAmount
	}
	if reference == "" {
		return ErrInvalidReference
	}
	accountID = strings.ToLower(accountID)
	return db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO ledger_entries (account_id, kind, amount_cents, reference) VALUES ($1, $2, $3, $4)
			ON CONFLICT (account_id, kind, reference) DO NOTHING`, accountID, kindCredit, cents, reference)
		if err != nil {
			return mapAccountErr(err)
		}
		if tag.RowsAffected() == 0 {
			return nil // already credited
		}
		_, err = tx.Exec(ctx, `UPDATE accounts SET available_cents = available_cents + $1 WHERE id = $2`, cents, accountID)
		return err
	})
}

// Idempotent by reference: the same reference, account and amount returns the existing reservation.
func (l *Ledger) Reserve(ctx context.Context, accountID string, cents int64, reference string, spend ...Spend) (Reservation, error) {
	if cents <= 0 {
		return Reservation{}, ErrInvalidAmount
	}
	if reference == "" {
		return Reservation{}, ErrInvalidReference
	}
	accountID = strings.ToLower(accountID)

	var r Reservation
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO reservations (account_id, amount_cents, reference, status) VALUES ($1, $2, $3, 'HELD')
			ON CONFLICT (reference) DO NOTHING
			RETURNING id, account_id, amount_cents, reference, status`, accountID, cents, reference).
			Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status)
		if errors.Is(err, pgx.ErrNoRows) { // already reserved: return it, as long as it is the same request
			err = tx.QueryRow(ctx, `SELECT id, account_id, amount_cents, reference, status FROM reservations WHERE reference = $1`,
				reference).Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status)
			if err != nil {
				return err
			}
			if r.AccountID != accountID || r.AmountCents != cents {
				return ErrReferenceConflict
			}
			return nil
		}
		if err != nil {
			return mapAccountErr(err)
		}

		// Atomic and conditional: two concurrent reservations can never spend the same money.
		tag, err := tx.Exec(ctx, `
			UPDATE accounts SET available_cents = available_cents - $1, reserved_cents = reserved_cents + $1
			WHERE id = $2 AND available_cents >= $1 AND status = 'ACTIVE'`, cents, accountID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notSpendable(ctx, tx, accountID) // rolls back the reservation row too
		}
		for _, sp := range spend {
			if err := l.spend(ctx, tx, accountID, cents, reference, sp); err != nil {
				return err
			}
		}
		return addEntry(ctx, tx, accountID, kindReserve, cents, reference)
	})
	if err != nil {
		return Reservation{}, err
	}
	return r, nil
}

// Idempotent by reference.
func (l *Ledger) Transfer(ctx context.Context, fromAccountID, toAccountID string, cents int64, reference string, spend ...Spend) error {
	if cents <= 0 {
		return ErrInvalidAmount
	}
	if reference == "" {
		return ErrInvalidReference
	}
	from, to := strings.ToLower(fromAccountID), strings.ToLower(toAccountID)
	if from == to {
		return ErrSameAccount
	}
	return db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO ledger_entries (account_id, kind, amount_cents, reference) VALUES ($1, $2, $3, $4)
			ON CONFLICT (account_id, kind, reference) DO NOTHING`, from, kindDebit, cents, reference)
		if err != nil {
			return mapAccountErr(err)
		}
		if tag.RowsAffected() == 0 { // already transferred: the same one, or a reference reused for something else
			var done int64
			if err := tx.QueryRow(ctx, `SELECT amount_cents FROM ledger_entries WHERE account_id = $1 AND kind = $2 AND reference = $3`,
				from, kindDebit, reference).Scan(&done); err != nil {
				return err
			}
			if done != cents {
				return ErrReferenceConflict
			}
			return nil
		}

		for _, sp := range spend {
			if err := l.spend(ctx, tx, from, cents, reference, sp); err != nil {
				return err
			}
		}

		// the condition is what stops two transfers spending the same money
		tag, err = tx.Exec(ctx, `UPDATE accounts SET available_cents = available_cents - $1 WHERE id = $2 AND available_cents >= $1 AND status = 'ACTIVE'`, cents, from)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notSpendable(ctx, tx, from) // rolls back the entry too
		}
		var payee AccountStatus
		if err := tx.QueryRow(ctx, `SELECT status FROM accounts WHERE id = $1`, to).Scan(&payee); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAccountNotFound
			}
			return mapAccountErr(err)
		}
		if payee != Active {
			return ErrAccountNotActive
		}
		if err := addEntry(ctx, tx, to, kindCredit, cents, reference); err != nil {
			return mapAccountErr(err)
		}
		_, err = tx.Exec(ctx, `UPDATE accounts SET available_cents = available_cents + $1 WHERE id = $2`, cents, to)
		return err
	})
}

// Settling or releasing twice does nothing; the other way is ErrReservationClosed.
func (l *Ledger) Settle(ctx context.Context, reservationID string) error {
	return l.close(ctx, reservationID, Settled, kindSettle)
}

// Settling or releasing twice does nothing; the other way is ErrReservationClosed.
func (l *Ledger) Release(ctx context.Context, reservationID string) error {
	return l.close(ctx, reservationID, Released, kindRelease)
}

// Block holds up to upTo of the account's money for the MED (a cautionary block): what is available, when it is less.
// It holds even on a blocked account, and the sweep of orphan reservations leaves it alone. Release gives it back;
// ReserveFromBlock turns it into the reservation of a return. With nothing available it is ErrInsufficientFunds.
// Idempotent by reference.
func (l *Ledger) Block(ctx context.Context, accountID string, upTo int64, reference string) (Reservation, error) {
	if upTo <= 0 {
		return Reservation{}, ErrInvalidAmount
	}
	if reference == "" {
		return Reservation{}, ErrInvalidReference
	}
	accountID = strings.ToLower(accountID)
	var r Reservation
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		found, err := byReference(ctx, tx, reference, &r)
		if err != nil || found {
			if found && r.AccountID != accountID {
				return ErrReferenceConflict
			}
			return err
		}
		var available int64
		if err := tx.QueryRow(ctx, `SELECT available_cents FROM accounts WHERE id = $1 FOR UPDATE`, accountID).Scan(&available); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAccountNotFound
			}
			return mapAccountErr(err)
		}
		cents := min(upTo, available)
		if cents == 0 {
			return ErrInsufficientFunds
		}
		return hold(ctx, tx, accountID, cents, reference, "BLOCK", &r)
	})
	if err != nil {
		return Reservation{}, err
	}
	return r, nil
}

// ReserveFromBlock reserves cents for a return of the MED, giving back the block blockID (when not empty) in the same
// transaction, so the money blocked cannot be spent in between. It takes what is available, the block included, even on
// a blocked account: the MED returns what it must. Not enough is ErrInsufficientFunds, and the block stays.
// Idempotent by reference.
func (l *Ledger) ReserveFromBlock(ctx context.Context, accountID, blockID string, cents int64, reference string) (Reservation, error) {
	if cents <= 0 {
		return Reservation{}, ErrInvalidAmount
	}
	if reference == "" {
		return Reservation{}, ErrInvalidReference
	}
	accountID = strings.ToLower(accountID)
	var r Reservation
	err := db.InTx(ctx, l.pool, func(tx pgx.Tx) error {
		found, err := byReference(ctx, tx, reference, &r)
		if err != nil || found {
			if found && (r.AccountID != accountID || r.AmountCents != cents) {
				return ErrReferenceConflict
			}
			return err
		}
		if blockID != "" {
			var owner string
			err := tx.QueryRow(ctx, `SELECT account_id FROM reservations WHERE id = $1 AND purpose = 'BLOCK'`, strings.ToLower(blockID)).Scan(&owner)
			switch {
			case errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02"):
				return ErrReservationNotFound
			case err != nil:
				return err
			case owner != accountID:
				return ErrReferenceConflict
			}
			if err := closeIn(ctx, tx, strings.ToLower(blockID), Released, kindRelease); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `
			UPDATE accounts SET available_cents = available_cents - $1, reserved_cents = reserved_cents + $1
			WHERE id = $2 AND available_cents >= $1`, cents, accountID)
		if err != nil {
			return mapAccountErr(err)
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1)`, accountID).Scan(&exists); err != nil {
				return mapAccountErr(err)
			}
			if !exists {
				return ErrAccountNotFound
			}
			return ErrInsufficientFunds // rolls back the release of the block too
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO reservations (account_id, amount_cents, reference, status) VALUES ($1, $2, $3, 'HELD')
			RETURNING id, account_id, amount_cents, reference, status`, accountID, cents, reference).
			Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status); err != nil {
			return err
		}
		return addEntry(ctx, tx, accountID, kindReserve, cents, reference)
	})
	if err != nil {
		return Reservation{}, err
	}
	return r, nil
}

func byReference(ctx context.Context, tx pgx.Tx, reference string, r *Reservation) (bool, error) {
	err := tx.QueryRow(ctx, `SELECT id, account_id, amount_cents, reference, status FROM reservations WHERE reference = $1`,
		reference).Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// hold moves cents of an account whose row the transaction has locked from available to reserved.
func hold(ctx context.Context, tx pgx.Tx, accountID string, cents int64, reference, purpose string, r *Reservation) error {
	if err := tx.QueryRow(ctx, `
		INSERT INTO reservations (account_id, amount_cents, reference, status, purpose) VALUES ($1, $2, $3, 'HELD', $4)
		RETURNING id, account_id, amount_cents, reference, status`, accountID, cents, reference, purpose).
		Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE accounts SET available_cents = available_cents - $1, reserved_cents = reserved_cents + $1 WHERE id = $2`,
		cents, accountID); err != nil {
		return err
	}
	return addEntry(ctx, tx, accountID, kindReserve, cents, reference)
}

func (l *Ledger) HeldBefore(ctx context.Context, before time.Time, limit int) ([]Reservation, error) {
	rows, err := l.pool.Query(ctx, `
		SELECT id, account_id, amount_cents, reference, status, created_at FROM reservations
		WHERE status = 'HELD' AND purpose = 'PAYMENT' AND created_at < $1 ORDER BY created_at LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reservation
	for rows.Next() {
		var r Reservation
		if err := rows.Scan(&r.ID, &r.AccountID, &r.AmountCents, &r.Reference, &r.Status, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (l *Ledger) close(ctx context.Context, reservationID string, to ReservationStatus, kind entryKind) error {
	return db.InTx(ctx, l.pool, func(tx pgx.Tx) error { return closeIn(ctx, tx, strings.ToLower(reservationID), to, kind) })
}

func closeIn(ctx context.Context, tx pgx.Tx, reservationID string, to ReservationStatus, kind entryKind) error {
	var accountID, reference string
	var cents int64
	err := tx.QueryRow(ctx, `
		UPDATE reservations SET status = $2, updated_at = now() WHERE id = $1 AND status = 'HELD'
		RETURNING account_id, amount_cents, reference`, reservationID, to).Scan(&accountID, &cents, &reference)
	if errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02") {
		var current ReservationStatus
		err := tx.QueryRow(ctx, `SELECT status FROM reservations WHERE id = $1`, reservationID).Scan(&current)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || isCode(err, "22P02"):
			return ErrReservationNotFound
		case err != nil:
			return err
		case current == to:
			return nil // already done
		default:
			return ErrReservationClosed
		}
	}
	if err != nil {
		return err
	}

	back := int64(0)
	if to == Released {
		if _, err := tx.Exec(ctx, `DELETE FROM limit_usage WHERE reference = $1`, reference); err != nil {
			return err
		}
		back = cents
	}
	if _, err := tx.Exec(ctx, `
		UPDATE accounts SET reserved_cents = reserved_cents - $1, available_cents = available_cents + $2 WHERE id = $3`,
		cents, back, accountID); err != nil {
		return err
	}
	return addEntry(ctx, tx, accountID, kind, cents, reference)
}

func addEntry(ctx context.Context, tx pgx.Tx, accountID string, kind entryKind, cents int64, reference string) error {
	_, err := tx.Exec(ctx, `INSERT INTO ledger_entries (account_id, kind, amount_cents, reference) VALUES ($1, $2, $3, $4)`,
		accountID, kind, cents, reference)
	return err
}

func isCode(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

// An account that does not exist shows up as a foreign key violation or a malformed UUID.
func mapAccountErr(err error) error {
	if isCode(err, "23503") || isCode(err, "22P02") {
		return ErrAccountNotFound
	}
	return err
}
