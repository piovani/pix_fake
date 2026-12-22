package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNoCustomer = errors.New("lifecycle: no such customer")

type export struct {
	Customer customerData  `json:"customer"`
	Accounts []accountData `json:"accounts"`
}

type customerData struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Name  string    `json:"name"`
	TaxID string    `json:"taxId"`
	Since time.Time `json:"since"`
}

type accountData struct {
	ID       string        `json:"id"`
	Branch   string        `json:"branch"`
	Number   string        `json:"number"`
	Status   string        `json:"status"`
	Keys     []keyData     `json:"keys"`
	Contacts []contactData `json:"contacts"`
	Payments []paymentData `json:"payments"`
	// payments from accounts the customer holds elsewhere, initiated here
	Initiations []initiationData `json:"openFinance,omitempty"`
}

type initiationData struct {
	EndToEndID  string    `json:"endToEndId"`
	At          time.Time `json:"at"`
	Status      string    `json:"status"`
	AmountCents int64     `json:"amountCents"`
	Key         string    `json:"key,omitempty"` // masked, like the name and the tax id: they may be another person's
	Description string    `json:"description,omitempty"`
	OtherName   string    `json:"otherName,omitempty"`
	OtherTaxID  string    `json:"otherTaxId,omitempty"`
}

type keyData struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

type contactData struct {
	Nickname string `json:"nickname"`
	KeyType  string `json:"keyType"`
	Key      string `json:"key"` // masked: it is another person's
}

type paymentData struct {
	EndToEndID  string    `json:"endToEndId"`
	At          time.Time `json:"at"`
	Direction   string    `json:"direction"`
	Status      string    `json:"status"`
	AmountCents int64     `json:"amountCents"`
	Message     string    `json:"message,omitempty"`
	OtherName   string    `json:"otherName,omitempty"`
	OtherTaxID  string    `json:"otherTaxId,omitempty"`
}

// Export writes, as JSON, the customer's own data: the accounts they hold (not those they only may use), with the
// keys, contacts and payments of each. The other party of a payment is masked.
func Export(ctx context.Context, pool *pgxpool.Pool, customerID string, w io.Writer) error {
	var out export
	c := &out.Customer
	err := pool.QueryRow(ctx, `SELECT id::text, kind, name, tax_id, created_at FROM customers WHERE id::text = lower($1)`, customerID).
		Scan(&c.ID, &c.Kind, &c.Name, &c.TaxID, &c.Since)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoCustomer
	}
	if err != nil {
		return err
	}
	c.Since = c.Since.UTC()
	out.Accounts, err = collect(ctx, pool, `SELECT a.id::text, a.branch, a.number, a.status FROM accounts a
		JOIN account_access x ON x.account_id = a.id AND x.is_holder WHERE x.customer_id = $1 ORDER BY a.branch, a.number`, c.ID,
		func(row pgx.CollectableRow) (a accountData, err error) {
			return a, row.Scan(&a.ID, &a.Branch, &a.Number, &a.Status)
		})
	if err != nil {
		return err
	}
	for i := range out.Accounts {
		a := &out.Accounts[i]
		if a.Keys, err = collect(ctx, pool, `SELECT key_type, key FROM pix_keys WHERE account_id = $1 ORDER BY key`, a.ID,
			func(row pgx.CollectableRow) (k keyData, err error) { return k, row.Scan(&k.Type, &k.Key) }); err != nil {
			return err
		}
		if a.Contacts, err = collect(ctx, pool, `SELECT nickname, key_type, key FROM contacts WHERE account_id = $1 ORDER BY nickname, id`, a.ID,
			func(row pgx.CollectableRow) (k contactData, err error) {
				err = row.Scan(&k.Nickname, &k.KeyType, &k.Key)
				k.Key = maskKey(k.Key)
				return k, err
			}); err != nil {
			return err
		}
		if a.Payments, err = collect(ctx, pool, `SELECT end_to_end_id, created_at, direction, status, amount_cents, message,
			COALESCE(counterparty->>'name', ''), COALESCE(counterparty->>'tax_id', '') FROM payments WHERE account_id = $1
			ORDER BY created_at, id`, a.ID,
			func(row pgx.CollectableRow) (p paymentData, err error) {
				err = row.Scan(&p.EndToEndID, &p.At, &p.Direction, &p.Status, &p.AmountCents, &p.Message, &p.OtherName, &p.OtherTaxID)
				p.At, p.OtherName, p.OtherTaxID = p.At.UTC(), maskName(p.OtherName), maskTaxID(p.OtherTaxID)
				return p, err
			}); err != nil {
			return err
		}
		if a.Initiations, err = collect(ctx, pool, `SELECT end_to_end_id, created_at, COALESCE(NULLIF(payment_status, ''), consent_status),
			amount_cents, key, description, COALESCE(creditor->>'name', ''), COALESCE(creditor->>'taxId', '')
			FROM openfinance_initiations WHERE account_id = $1 ORDER BY created_at, id`, a.ID,
			func(row pgx.CollectableRow) (p initiationData, err error) {
				err = row.Scan(&p.EndToEndID, &p.At, &p.Status, &p.AmountCents, &p.Key, &p.Description, &p.OtherName, &p.OtherTaxID)
				if p.Key != "" {
					p.Key = maskKey(p.Key)
				}
				p.At, p.OtherName, p.OtherTaxID = p.At.UTC(), maskName(p.OtherName), maskTaxID(p.OtherTaxID)
				return p, err
			}); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func collect[T any](ctx context.Context, pool *pgxpool.Pool, sql, arg string, scan func(pgx.CollectableRow) (T, error)) ([]T, error) {
	rows, err := pool.Query(ctx, sql, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// maskName keeps the first name and the initials.
func maskName(name string) string {
	parts := strings.Fields(name)
	for i := 1; i < len(parts); i++ {
		parts[i] = string([]rune(parts[i])[:1]) + "."
	}
	return strings.Join(parts, " ")
}

// maskTaxID shows a CPF in part, as a receipt does; a company's CNPJ is public.
func maskTaxID(id string) string {
	if len(id) != 11 {
		return id
	}
	return "***." + id[3:6] + "." + id[6:9] + "-**"
}

func maskKey(key string) string {
	r := []rune(key)
	if len(r) <= 4 {
		return "****"
	}
	return string(r[:2]) + "****" + string(r[len(r)-2:])
}
