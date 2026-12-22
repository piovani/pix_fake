package payment

import (
	"context"
	"time"
)

// Party is one side of a receipt.
type Party struct {
	Name        string
	TaxID       string // a CPF is shown only in part, as the Bacen shows it
	Participant string
}

type Receipt struct {
	Payment      Payment
	Payer, Payee Party
}

// maskTaxID shows a CPF as ***.123.456-**; a company's CNPJ is public.
func maskTaxID(id string) string {
	if len(id) != 11 {
		return id
	}
	return "***." + id[3:6] + "." + id[6:9] + "-**"
}

// Receipt describes a payment of an account to whoever may read that account.
func (s *Service) Receipt(ctx context.Context, paymentID string) (Receipt, error) {
	p, err := s.Get(ctx, paymentID)
	if err != nil {
		return Receipt{}, err
	}
	acct, err := s.accounts.Account(ctx, p.AccountID)
	if err != nil {
		return Receipt{}, err
	}
	mine := Party{Name: acct.HolderName, TaxID: maskTaxID(acct.TaxID), Participant: s.ispb}
	other := Party{Name: p.Counterparty.Name, TaxID: maskTaxID(p.Counterparty.TaxID), Participant: p.Counterparty.Participant}
	p.FinishedAt = p.FinishedAt.Truncate(time.Millisecond)
	if p.Direction == Inbound {
		return Receipt{Payment: p, Payer: other, Payee: mine}, nil
	}
	return Receipt{Payment: p, Payer: mine, Payee: other}, nil
}
