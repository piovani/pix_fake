package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"pixfake/mock/dict/internal/dict"
)

// claimTx keeps the claim whole in data; the other columns are what it is searched by.
type claimTx struct{ tx pgx.Tx }

func (r *Repository) InClaimTx(ctx context.Context, fn func(dict.ClaimTx) error) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return fn(claimTx{tx}) })
}

func scanClaim(row pgx.Row) (dict.Claim, error) {
	var raw []byte
	var c dict.Claim
	err := row.Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, dict.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func (t claimTx) Claim(ctx context.Context, id string) (dict.Claim, error) {
	return scanClaim(t.tx.QueryRow(ctx, `SELECT data FROM claims WHERE id::text = $1 FOR UPDATE`, id))
}

func (t claimTx) OpenClaim(ctx context.Context, key string) (dict.Claim, bool, error) {
	c, err := scanClaim(t.tx.QueryRow(ctx, `SELECT data FROM claims WHERE key = $1 AND status NOT IN ('CANCELLED', 'COMPLETED')`, key))
	if errors.Is(err, dict.ErrNotFound) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (t claimTx) SaveClaim(ctx context.Context, c dict.Claim) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(ctx, `
		INSERT INTO claims (id, key, type, donor, claimer, status, last_modified, data) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET status = $6, last_modified = $7, data = $8`,
		c.ID, c.Key, c.Type, c.DonorParticipant, c.ClaimerAccount.Participant, c.Status, c.LastModified, raw)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return dict.ErrClaimExists
	}
	return err
}

func (t claimTx) Entry(ctx context.Context, key string) (dict.Entry, error) {
	return scanEntry(t.tx.QueryRow(ctx, `SELECT `+selectColumns+` FROM entries WHERE key = $1 FOR UPDATE`, key))
}

func (t claimTx) AddEntry(ctx context.Context, e dict.Entry, requestID string) error {
	return insertEntry(ctx, t.tx, e, requestID)
}

func (t claimTx) RemoveEntry(ctx context.Context, key string) error {
	return deleteEntry(ctx, t.tx, key)
}

func (r *Repository) Claims(ctx context.Context, f dict.ClaimFilter) ([]dict.Claim, error) {
	status := make([]string, len(f.Status))
	for i, s := range f.Status {
		status[i] = string(s)
	}
	optional := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	rows, err := r.pool.Query(ctx, `
		SELECT data FROM claims
		WHERE (($2 AND donor = $1) OR ($3 AND claimer = $1))
			AND (cardinality($4::text[]) = 0 OR status = ANY($4))
			AND ($5 = '' OR type = $5)
			AND ($6::timestamptz IS NULL OR last_modified >= $6)
			AND ($7::timestamptz IS NULL OR last_modified <= $7)
		ORDER BY last_modified, id LIMIT $8`,
		f.Participant, f.Donor, f.Claimer, status, string(f.Type), optional(f.ModifiedAfter), optional(f.ModifiedBefore), f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (dict.Claim, error) { return scanClaim(row) })
}
