package pixkey

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (p *Postgres) SaveClaim(ctx context.Context, claimID, accountID string) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO key_claims (claim_id, account_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		claimID, accountID)
	return err
}

func (p *Postgres) ClaimsOf(ctx context.Context, accountID string) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT claim_id::text FROM key_claims WHERE account_id::text = $1 ORDER BY created_at`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
