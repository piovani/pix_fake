package automatic

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

const offerColumns = `id::text, account_id::text, journey, terms, jws, COALESCE(resolution_id::text, ''), charge_cents, status,
	max_cents, amount_cents, message, authorized_at, COALESCE(payment_id::text, ''), reason, expires_at, created_at, updated_at`

var offerID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func scanOffer(row pgx.Row) (Offer, bool, error) {
	var o Offer
	var terms []byte
	var authorized *time.Time
	err := row.Scan(&o.ID, &o.AccountID, &o.Journey, &terms, &o.JWS, &o.ResolutionID, &o.ChargeCents, &o.Status, &o.MaxCents,
		&o.AmountCents, &o.Message, &authorized, &o.PaymentID, &o.Reason, &o.ExpiresAt, &o.CreatedAt, &o.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Offer{}, false, nil
	}
	if err != nil {
		return Offer{}, false, err
	}
	o.AuthorizedAt = deref(authorized)
	if err := json.Unmarshal(terms, &o.Terms); err != nil {
		return Offer{}, false, err
	}
	return o, true, nil
}

func (p *Postgres) SaveOffer(ctx context.Context, o Offer) (Offer, error) {
	terms, err := json.Marshal(o.Terms)
	if err != nil {
		return Offer{}, err
	}
	err = p.pool.QueryRow(ctx, `INSERT INTO automatic_offers (account_id, journey, terms, jws, resolution_id, charge_cents,
		status, max_cents, amount_cents, message, reason, expires_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id::text`,
		o.AccountID, o.Journey, terms, o.JWS, nullable(o.ResolutionID), o.ChargeCents, o.Status, o.MaxCents, o.AmountCents,
		o.Message, o.Reason, o.ExpiresAt, o.CreatedAt, o.UpdatedAt).Scan(&o.ID)
	return o, err
}

func (p *Postgres) Offer(ctx context.Context, id string) (Offer, bool, error) {
	if !offerID.MatchString(id) {
		return Offer{}, false, nil
	}
	return scanOffer(p.pool.QueryRow(ctx, `SELECT `+offerColumns+` FROM automatic_offers WHERE id = $1`, id))
}

func (p *Postgres) UpdateOffer(ctx context.Context, id string, change func(*Offer) bool) (Offer, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Offer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	o, found, err := scanOffer(tx.QueryRow(ctx, `SELECT `+offerColumns+` FROM automatic_offers WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return Offer{}, err
	}
	if !found {
		return Offer{}, ErrOfferNotFound
	}
	if before := o; !change(&o) {
		return before, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE automatic_offers SET status = $2, max_cents = $3, amount_cents = $4, message = $5,
		authorized_at = $6, payment_id = $7, reason = $8, updated_at = $9 WHERE id = $1`,
		id, o.Status, o.MaxCents, o.AmountCents, o.Message, nullTime(o.AuthorizedAt), nullable(o.PaymentID), o.Reason,
		o.UpdatedAt); err != nil {
		return Offer{}, err
	}
	return o, tx.Commit(ctx)
}

func (p *Postgres) AcceptedOffers(ctx context.Context, limit int) ([]Offer, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+offerColumns+` FROM automatic_offers WHERE status = 'ACCEPTED'
		ORDER BY updated_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Offer
	for rows.Next() {
		o, _, err := scanOffer(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, o)
	}
	return list, rows.Err()
}
