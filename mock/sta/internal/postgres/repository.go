package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/sta/internal/sta"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

const certColumns = `serial, ca, ispb, file_code, subject, not_before, not_after, status, public_key, key_hash, pem,
	accepted_at, activate_at, activated_at, deactivated_at, deactivation_reason, changed_at`

func scanCert(row pgx.Row) (sta.Certificate, error) {
	var c sta.Certificate
	var status string
	err := row.Scan(&c.Serial, &c.CA, &c.ISPB, &c.FileCode, &c.Subject, &c.NotBefore, &c.NotAfter, &status, &c.PublicKey,
		&c.KeyHash, &c.PEM, &c.AcceptedAt, &c.ActivateAt, &c.ActivatedAt, &c.DeactivatedAt, &c.DeactivationReason, &c.ChangedAt)
	c.Status = sta.Status(status)
	return c, err
}

func (r *Repository) InsertCertificate(ctx context.Context, c sta.Certificate) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO certificates (`+certColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		c.Serial, c.CA, c.ISPB, c.FileCode, c.Subject, c.NotBefore, c.NotAfter, string(c.Status), c.PublicKey,
		c.KeyHash, c.PEM, c.AcceptedAt, c.ActivateAt, c.ActivatedAt, c.DeactivatedAt, c.DeactivationReason, c.ChangedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		var keyTaken bool
		if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM certificates WHERE key_hash = $1)`, c.KeyHash).Scan(&keyTaken); err != nil {
			return err
		}
		if keyTaken {
			return sta.ErrDuplicateKey
		}
		return sta.ErrDuplicateSerial
	}
	return err
}

func (r *Repository) GetCertificate(ctx context.Context, serial string) (sta.Certificate, error) {
	c, err := scanCert(r.pool.QueryRow(ctx, `SELECT `+certColumns+` FROM certificates WHERE serial = $1`, serial))
	if errors.Is(err, pgx.ErrNoRows) {
		return sta.Certificate{}, sta.ErrNotFound
	}
	return c, err
}

func (r *Repository) ListCertificates(ctx context.Context) ([]sta.Certificate, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+certColumns+` FROM certificates ORDER BY accepted_at, serial`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sta.Certificate
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repository) UpdateCertificate(ctx context.Context, c sta.Certificate) error {
	tag, err := r.pool.Exec(ctx, `UPDATE certificates SET status=$2, activated_at=$3, deactivated_at=$4,
		deactivation_reason=$5, changed_at=$6 WHERE serial=$1`,
		c.Serial, string(c.Status), c.ActivatedAt, c.DeactivatedAt, c.DeactivationReason, c.ChangedAt)
	if err == nil && tag.RowsAffected() == 0 {
		return sta.ErrNotFound
	}
	return err
}

func (r *Repository) AddIP(ctx context.Context, ispb, ip string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `INSERT INTO allowed_ips (ispb, ip) VALUES ($1, $2) ON CONFLICT DO NOTHING`, ispb, ip)
	return tag.RowsAffected() == 1, err
}

func (r *Repository) RemoveIP(ctx context.Context, ispb, ip string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM allowed_ips WHERE ispb = $1 AND ip = $2`, ispb, ip)
	return tag.RowsAffected() == 1, err
}

func (r *Repository) ListIPs(ctx context.Context, ispb string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT ip FROM allowed_ips WHERE ispb = $1 ORDER BY ip`, ispb)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		out = append(out, ip)
	}
	return out, rows.Err()
}

const proposalColumns = `id, serial, ispb, proponent, justification, status, created_at, decided_by, decided_at`

func scanProposal(row pgx.Row) (sta.Proposal, error) {
	var p sta.Proposal
	err := row.Scan(&p.ID, &p.Serial, &p.ISPB, &p.Proponent, &p.Justification, &p.Status, &p.CreatedAt, &p.DecidedBy, &p.DecidedAt)
	return p, err
}

func (r *Repository) InsertProposal(ctx context.Context, p sta.Proposal) (sta.Proposal, error) {
	err := r.pool.QueryRow(ctx, `INSERT INTO proposals (serial, ispb, proponent, justification, status, created_at)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, p.Serial, p.ISPB, p.Proponent, p.Justification, p.Status, p.CreatedAt).Scan(&p.ID)
	return p, err
}

func (r *Repository) GetProposal(ctx context.Context, id int64) (sta.Proposal, error) {
	p, err := scanProposal(r.pool.QueryRow(ctx, `SELECT `+proposalColumns+` FROM proposals WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return sta.Proposal{}, sta.ErrNotFound
	}
	return p, err
}

func (r *Repository) UpdateProposal(ctx context.Context, p sta.Proposal) error {
	tag, err := r.pool.Exec(ctx, `UPDATE proposals SET status=$2, decided_by=$3, decided_at=$4 WHERE id=$1`,
		p.ID, p.Status, p.DecidedBy, p.DecidedAt)
	if err == nil && tag.RowsAffected() == 0 {
		return sta.ErrNotFound
	}
	return err
}

func (r *Repository) ListProposals(ctx context.Context) ([]sta.Proposal, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+proposalColumns+` FROM proposals ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sta.Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repository) AppendAudit(ctx context.Context, e sta.AuditEntry) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO audit_log (at, kind, action, actor, ispb, subject, detail)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, e.At, e.Kind, e.Action, e.Actor, e.ISPB, e.Subject, e.Detail)
	return err
}

func (r *Repository) ListAudit(ctx context.Context) ([]sta.AuditEntry, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, at, kind, action, actor, ispb, subject, detail FROM audit_log ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sta.AuditEntry
	for rows.Next() {
		var e sta.AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Action, &e.Actor, &e.ISPB, &e.Subject, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *Repository) SetCRL(ctx context.Context, pem []byte) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO crl (id, pem) VALUES (1, $1) ON CONFLICT (id) DO UPDATE SET pem = $1`, pem)
	return err
}

func (r *Repository) GetCRL(ctx context.Context) ([]byte, error) {
	var pem []byte
	err := r.pool.QueryRow(ctx, `SELECT pem FROM crl WHERE id = 1`).Scan(&pem)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, sta.ErrNotFound
	}
	return pem, err
}

func (r *Repository) Reset(ctx context.Context) error {
	_, err := r.pool.Exec(ctx, `TRUNCATE certificates, allowed_ips, proposals, audit_log, crl RESTART IDENTITY`)
	return err
}
