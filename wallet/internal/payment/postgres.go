package payment

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/platform/audit"
	"pixfake/wallet/internal/platform/db"
	"pixfake/wallet/internal/risk"
)

// Postgres is the Store in the wallet's database.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

type payeeJSON struct {
	Name          string `json:"name"`
	TaxID         string `json:"tax_id"`
	Participant   string `json:"participant"`
	Branch        string `json:"branch"`
	AccountNumber string `json:"account_number"`
	AccountType   string `json:"account_type"`
	Key           string `json:"key"`
}

func marshalPayee(p Payee) ([]byte, error) {
	return json.Marshal(payeeJSON{p.Name, p.TaxID, p.Participant, p.Branch, p.AccountNumber, string(p.AccountType), p.Key})
}

func unmarshalPayee(raw []byte) (Payee, error) {
	var j payeeJSON
	if err := json.Unmarshal(raw, &j); err != nil {
		return Payee{}, err
	}
	return Payee{j.Name, j.TaxID, j.Participant, j.Branch, j.AccountNumber, pix.AccountType(j.AccountType), j.Key}, nil
}

func (p *Postgres) SaveResolution(ctx context.Context, r Resolution) (Resolution, error) {
	payee, err := marshalPayee(r.Payee)
	if err != nil {
		return Resolution{}, err
	}
	withdrawal, err := marshalWithdrawal(r.Withdrawal)
	if err != nil {
		return Resolution{}, err
	}
	err = p.pool.QueryRow(ctx, `
		INSERT INTO resolutions (account_id, key, end_to_end_id, payee, expires_at, book_transfer, payee_account_id,
			initiation, tx_id, amount_cents, charge_jws, charge_revision, withdrawal, cash_editable, signals)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		RETURNING id`, r.AccountID, r.Key, r.EndToEndID, payee, r.ExpiresAt, r.BookTransfer, nullable(r.PayeeAccountID),
		r.Initiation, r.TxID, r.AmountCents, r.ChargeJWS, r.ChargeRevision, withdrawal, r.CashEditable, r.Signals).Scan(&r.ID)
	return r, err
}

func (p *Postgres) Resolution(ctx context.Context, id string) (Resolution, bool, error) {
	var r Resolution
	var payee, withdrawal []byte
	var payeeAccount *string
	err := p.pool.QueryRow(ctx, `
		SELECT id, account_id, key, end_to_end_id, payee, expires_at, book_transfer, payee_account_id, initiation, tx_id,
			amount_cents, charge_jws, charge_revision, withdrawal, cash_editable, signals
		FROM resolutions WHERE id = $1`, id).
		Scan(&r.ID, &r.AccountID, &r.Key, &r.EndToEndID, &payee, &r.ExpiresAt, &r.BookTransfer, &payeeAccount,
			&r.Initiation, &r.TxID, &r.AmountCents, &r.ChargeJWS, &r.ChargeRevision, &withdrawal, &r.CashEditable, &r.Signals)
	if errors.Is(err, pgx.ErrNoRows) || isBadInput(err) { // not found, or not a UUID
		return Resolution{}, false, nil
	}
	if err != nil {
		return Resolution{}, false, err
	}
	r.PayeeAccountID = deref(payeeAccount)
	if r.Withdrawal, err = unmarshalWithdrawal(withdrawal); err != nil {
		return Resolution{}, false, err
	}
	r.Payee, err = unmarshalPayee(payee)
	return r, err == nil, err
}

func marshalWithdrawal(w *pix.Withdrawal) ([]byte, error) {
	if w == nil {
		return nil, nil
	}
	return json.Marshal(w)
}

func unmarshalWithdrawal(raw []byte) (*pix.Withdrawal, error) {
	if raw == nil {
		return nil, nil
	}
	var w pix.Withdrawal
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

const columns = `id, account_id, direction, type, status, amount_cents, end_to_end_id, resolution_id, reservation_id,
	counterparty, message, reject_code, reject_reason, resource_id, submitted_at, created_at, finished_at,
	report_status, report_sent_at, report_reason, original_payment_id, request_id, return_reason, initiation, tx_id,
	received_key, withdrawal, client_id, (SELECT COALESCE(SUM(r.amount_cents), 0)::bigint FROM payments r
	 WHERE r.original_payment_id = payments.id AND r.status <> 'REJECTED')`

func scan(row pgx.Row) (Payment, error) {
	var p Payment
	var direction, typ, status string
	var resolution, reservation, resource, original, request, client *string
	var counterparty, withdrawal []byte
	var submitted, finished, reportSent *time.Time
	err := row.Scan(&p.ID, &p.AccountID, &direction, &typ, &status, &p.AmountCents, &p.EndToEndID, &resolution, &reservation,
		&counterparty, &p.Message, &p.RejectCode, &p.RejectReason, &resource, &submitted, &p.CreatedAt, &finished,
		&p.ReportStatus, &reportSent, &p.ReportReason, &original, &request, &p.ReturnReason, &p.Initiation, &p.TxID, &p.ReceivedKey,
		&withdrawal, &client, &p.ReturnedCents)
	if err != nil {
		return Payment{}, err
	}
	if p.Withdrawal, err = unmarshalWithdrawal(withdrawal); err != nil {
		return Payment{}, err
	}
	p.Direction, p.Type, p.Status = Direction(direction), Type(typ), Status(status)
	p.ResolutionID, p.ReservationID, p.ResourceID = deref(resolution), deref(reservation), deref(resource)
	p.OriginalPaymentID, p.RequestID, p.ClientID = deref(original), deref(request), deref(client)
	if submitted != nil {
		p.SubmittedAt = *submitted
	}
	if finished != nil {
		p.FinishedAt = *finished
	}
	if reportSent != nil {
		p.ReportSentAt = *reportSent
	}
	p.Counterparty, err = unmarshalPayee(counterparty)
	return p, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (p *Postgres) Insert(ctx context.Context, in Payment) (Payment, bool, error) {
	cp, err := marshalPayee(in.Counterparty)
	if err != nil {
		return Payment{}, false, err
	}
	withdrawal, err := marshalWithdrawal(in.Withdrawal)
	if err != nil {
		return Payment{}, false, err
	}
	var stored Payment
	err = db.InTx(ctx, p.pool, func(tx pgx.Tx) (err error) {
		if stored, err = scan(tx.QueryRow(ctx, `
		INSERT INTO payments (account_id, direction, type, status, amount_cents, end_to_end_id, resolution_id, reservation_id,
			counterparty, message, created_at, finished_at, original_payment_id, return_reason, initiation, tx_id, received_key,
			withdrawal)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		ON CONFLICT DO NOTHING
		RETURNING `+columns,
			in.AccountID, string(in.Direction), string(in.Type), string(in.Status), in.AmountCents, in.EndToEndID,
			nullable(in.ResolutionID), nullable(in.ReservationID), cp, in.Message, in.CreatedAt, nullTime(in.FinishedAt),
			nullable(in.OriginalPaymentID), in.ReturnReason, in.Initiation, in.TxID, in.ReceivedKey, withdrawal)); err != nil {
			return err
		}
		if stored.Direction != Outbound {
			return nil
		}
		return auditCreated(ctx, tx, stored)
	})
	if errors.Is(err, pgx.ErrNoRows) { // the resolution already made a payment, or the EndToEndId already has one in this direction
		existing, found, err := p.existingOf(ctx, in)
		if err == nil && !found {
			err = pgx.ErrNoRows
		}
		return existing, false, err
	}
	return stored, err == nil, err
}

func (p *Postgres) existingOf(ctx context.Context, in Payment) (Payment, bool, error) {
	if in.ResolutionID != "" {
		if existing, found, err := p.ByResolution(ctx, in.ResolutionID); err != nil || found {
			return existing, found, err
		}
	}
	return p.ByEndToEnd(ctx, in.EndToEndID, in.Direction)
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (p *Postgres) Discard(ctx context.Context, id string) error {
	return db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		var accountID string
		err := tx.QueryRow(ctx, `DELETE FROM payments WHERE id = $1 AND status = 'PENDING' RETURNING account_id::text`, id).Scan(&accountID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, accountID, audit.PaymentDiscarded, id, nil)
	})
}

func (p *Postgres) one(ctx context.Context, where string, args ...any) (Payment, bool, error) {
	got, err := scan(p.pool.QueryRow(ctx, `SELECT `+columns+` FROM payments WHERE `+where, args...))
	if errors.Is(err, pgx.ErrNoRows) || isBadInput(err) {
		return Payment{}, false, nil
	}
	return got, err == nil, err
}

func (p *Postgres) ByID(ctx context.Context, id string) (Payment, bool, error) {
	return p.one(ctx, `id = $1`, id)
}
func (p *Postgres) ByEndToEnd(ctx context.Context, e string, d Direction) (Payment, bool, error) {
	return p.one(ctx, `end_to_end_id = $1 AND direction = $2`, e, string(d))
}
func (p *Postgres) ByResolution(ctx context.Context, id string) (Payment, bool, error) {
	return p.one(ctx, `resolution_id = $1`, id)
}
func (p *Postgres) ByResource(ctx context.Context, id string) (Payment, bool, error) {
	return p.one(ctx, `resource_id = $1`, id)
}

func (p *Postgres) ByReservation(ctx context.Context, id string) (Payment, bool, error) {
	return p.one(ctx, `reservation_id = $1`, id)
}

func (p *Postgres) ByRequestID(ctx context.Context, id string) (Payment, bool, error) {
	return p.one(ctx, `request_id = $1`, id)
}

func (p *Postgres) ByReferences(ctx context.Context, accountID string, refs []string) ([]Payment, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	// a reference is an EndToEndId or a request id: compared as uuid, not as text, so that the index on it serves
	var ids []string
	for _, r := range refs {
		if isUUID(r) {
			ids = append(ids, r)
		}
	}
	return p.many(ctx, `
		SELECT `+columns+` FROM payments
		WHERE account_id = $1 AND (end_to_end_id = ANY($2::text[]) OR request_id = ANY($3::uuid[]))`, accountID, refs, ids)
}

func (p *Postgres) InsertReturn(ctx context.Context, in Payment) (Payment, bool, error) {
	cp, err := marshalPayee(in.Counterparty)
	if err != nil {
		return Payment{}, false, err
	}
	var stored Payment
	created := false
	err = db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		// the lock serializes the returns of one payment, so two of them cannot both fit in what is left
		var original, returned int64
		if err := tx.QueryRow(ctx, `SELECT amount_cents FROM payments WHERE id = $1 FOR UPDATE`, in.OriginalPaymentID).Scan(&original); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrPaymentNotFound
			}
			return err
		}
		existing, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM payments WHERE request_id = $1`, in.RequestID))
		if err == nil {
			stored = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(amount_cents), 0)::bigint FROM payments WHERE original_payment_id = $1 AND status <> 'REJECTED'`,
			in.OriginalPaymentID).Scan(&returned); err != nil {
			return err
		}
		if returned+in.AmountCents > original {
			return ErrReturnTooLarge
		}
		if in.NatureLimitCents > 0 {
			var ofReason int64
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(amount_cents), 0)::bigint FROM payments
				WHERE original_payment_id = $1 AND status <> 'REJECTED' AND return_reason = $2`,
				in.OriginalPaymentID, in.ReturnReason).Scan(&ofReason); err != nil {
				return err
			}
			if ofReason+in.AmountCents > in.NatureLimitCents {
				return ErrReturnTooLarge
			}
		}
		stored, err = scan(tx.QueryRow(ctx, `
			INSERT INTO payments (account_id, direction, type, status, amount_cents, end_to_end_id, reservation_id, counterparty,
				original_payment_id, request_id, return_reason, created_at, message, client_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING `+columns,
			in.AccountID, string(in.Direction), string(in.Type), string(in.Status), in.AmountCents, in.EndToEndID,
			nullable(in.ReservationID), cp, in.OriginalPaymentID, in.RequestID, in.ReturnReason, in.CreatedAt, in.Message, nullable(in.ClientID)))
		if err != nil {
			return err
		}
		created = true
		return auditCreated(ctx, tx, stored)
	})
	return stored, created, err
}

func (p *Postgres) MarkSubmitted(ctx context.Context, id, resourceID string, at time.Time) error {
	_, err := p.pool.Exec(ctx, `UPDATE payments SET resource_id = $2, submitted_at = $3 WHERE id = $1`,
		id, nullable(resourceID), at)
	return err
}

func (p *Postgres) Close(ctx context.Context, id string, status Status, code, reason string, at time.Time) (bool, error) {
	tag, err := p.pool.Exec(ctx, `
		UPDATE payments SET status = $2, reject_code = $3, reject_reason = $4, finished_at = $5
		WHERE id = $1 AND status = 'PENDING'`, id, string(status), code, reason, at)
	return tag.RowsAffected() == 1, err
}

func (p *Postgres) Unsent(ctx context.Context, before time.Time, limit int) ([]Payment, error) {
	return p.many(ctx, `
		SELECT `+columns+` FROM payments
		WHERE status = 'PENDING' AND submitted_at IS NULL AND direction = 'OUTBOUND' AND type IN ('PIX', 'RETURN') AND created_at < $1
		ORDER BY created_at LIMIT $2`, before, limit)
}

func (p *Postgres) PendingBookTransfers(ctx context.Context, before time.Time, limit int) ([]Payment, error) {
	return p.many(ctx, `
		SELECT `+columns+` FROM payments
		WHERE status = 'PENDING' AND type = 'BOOK_TRANSFER' AND direction = 'OUTBOUND' AND created_at < $1
		ORDER BY created_at LIMIT $2`, before, limit)
}

func (p *Postgres) UnreportedBookTransfers(ctx context.Context, before time.Time, limit int) ([]Payment, error) {
	return p.many(ctx, `
		SELECT `+columns+` FROM payments
		WHERE type = 'BOOK_TRANSFER' AND direction = 'OUTBOUND' AND status = 'SETTLED'
		  AND ((report_status = '' AND (report_sent_at IS NULL OR report_sent_at < $1))
		    OR (report_status = 'SENT' AND report_sent_at < $1))
		ORDER BY finished_at LIMIT $2`, before, limit)
}

func (p *Postgres) SetReport(ctx context.Context, id, status, reason string, at time.Time) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE payments SET report_status = $2, report_reason = $3, report_sent_at = $4
		WHERE id = $1 AND report_status <> 'ACCEPTED'`, id, status, reason, at)
	return err
}

func (p *Postgres) RejectedReports(ctx context.Context, limit int) ([]Payment, error) {
	return p.many(ctx, `
		SELECT `+columns+` FROM payments WHERE type = 'BOOK_TRANSFER' AND direction = 'OUTBOUND' AND report_status = 'REJECTED'
		ORDER BY report_sent_at LIMIT $1`, limit)
}

func (p *Postgres) ResetReport(ctx context.Context, id string) (bool, error) {
	reset := false
	err := db.InTx(ctx, p.pool, func(tx pgx.Tx) error {
		var account string
		err := tx.QueryRow(ctx, `
			UPDATE payments SET report_status = '', report_reason = '', report_sent_at = NULL
			WHERE id = $1 AND type = 'BOOK_TRANSFER' AND report_status = 'REJECTED' RETURNING account_id::text`, id).Scan(&account)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		reset = true
		return audit.Record(ctx, tx, account, audit.ReportResent, id, nil)
	})
	if isBadInput(err) {
		return false, nil
	}
	return reset && err == nil, err
}

func (p *Postgres) List(ctx context.Context, q Query) ([]Payment, error) {
	statuses := make([]string, len(q.Statuses))
	for i, s := range q.Statuses {
		statuses[i] = string(s)
	}
	var afterAt *time.Time
	var afterID *string
	if q.After != nil {
		afterAt, afterID = &q.After.CreatedAt, &q.After.ID
	}
	return p.many(ctx, `
		SELECT `+columns+` FROM payments
		WHERE account_id = $1
		  AND (cardinality($2::text[]) = 0 OR status = ANY($2::text[]))
		  AND ($3::timestamptz IS NULL OR (created_at, id) < ($3::timestamptz, $4::uuid))
		ORDER BY created_at DESC, id DESC LIMIT $5`, q.AccountID, statuses, afterAt, afterID, q.Limit)
}

func (p *Postgres) many(ctx context.Context, query string, args ...any) ([]Payment, error) {
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		got, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, rows.Err()
}

func isBadInput(err error) bool {
	return isCode(err, "22P02") || isCode(err, "22021")
}

func isCode(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

func (p *Postgres) Received(ctx context.Context, q ReceivedQuery) ([]Payment, int, error) {
	const where = `account_id = $1 AND direction = 'INBOUND' AND type IN ('PIX', 'BOOK_TRANSFER') AND status = ANY($5::text[])
		AND ($2::timestamptz IS NULL OR finished_at >= $2) AND ($3::timestamptz IS NULL OR finished_at < $3)
		AND ($4 = '' OR tx_id = $4) AND ($6 = '' OR counterparty->>'tax_id' = $6)
		AND ($7::boolean IS NULL OR (tx_id <> '') = $7)
		AND ($8::boolean IS NULL OR EXISTS (SELECT 1 FROM payments r WHERE r.original_payment_id = payments.id) = $8)`
	statuses := []string{string(Settled)}
	if len(q.Statuses) > 0 {
		statuses = make([]string, len(q.Statuses))
		for i, st := range q.Statuses {
			statuses[i] = string(st)
		}
	}
	args := []any{q.AccountID, nullTime(q.From), nullTime(q.To), q.TxID, statuses, q.PayerTaxID, q.TxIDPresent, q.ReturnPresent}
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM payments WHERE `+where, args...).Scan(&total); err != nil {
		if isBadInput(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	list, err := p.many(ctx, `SELECT `+columns+` FROM payments WHERE `+where+` ORDER BY finished_at, id LIMIT $9 OFFSET $10`,
		append(args, q.Limit, q.Offset)...)
	return list, total, err
}

func (p *Postgres) ReturnsOf(ctx context.Context, originalIDs []string) ([]Payment, error) {
	return p.many(ctx, `SELECT `+columns+` FROM payments WHERE original_payment_id = ANY($1) ORDER BY created_at, id`, originalIDs)
}

func auditCreated(ctx context.Context, tx pgx.Tx, p Payment) error {
	return audit.Record(ctx, tx, p.AccountID, audit.PaymentCreated, p.ID,
		map[string]any{"type": string(p.Type), "amount_cents": p.AmountCents, "end_to_end_id": p.EndToEndID})
}

func (p *Postgres) History(ctx context.Context, accountID string, since time.Time) (risk.History, error) {
	var h risk.History
	err := p.pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(avg(amount_cents), 0)::bigint FROM payments
		WHERE account_id = $1 AND direction = 'OUTBOUND' AND status = 'SETTLED' AND type <> 'RETURN' AND created_at >= $2`,
		accountID, since).Scan(&h.Count, &h.AverageCents)
	return h, err
}

var uuidForm = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidForm.MatchString(s) }
