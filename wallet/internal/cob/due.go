package cob

import (
	"context"
	"fmt"
	"time"

	"pixfake/wallet/internal/pix"
)

// DueInput is a charge with a due date as the receiver asks for it (CobVSolicitada). LocationID 0 makes a new location.
type DueInput struct {
	DueDate          time.Time // a civil date
	ValidityAfterDue *int      // nil means pix.DefaultValidityAfterDue
	Debtor           *pix.Devedor
	Key              string
	AmountCents      int64
	Terms            pix.DueTerms
	PayerRequest     string
	Info             []pix.InfoAdicional
	LocationID       int64
}

// CreateDue makes a charge with a due date (PUT /cobv/{txid}).
func (s *Service) CreateDue(ctx context.Context, accountID, txID string, in DueInput) (Charge, error) {
	if !txIDPattern.MatchString(txID) {
		return Charge{}, fmt.Errorf("%w: txid has 26 to 35 letters and digits", ErrInvalid)
	}
	validity := pix.DefaultValidityAfterDue
	if in.ValidityAfterDue != nil {
		validity = *in.ValidityAfterDue
	}
	c := Charge{
		Kind: KindCobV, AccountID: accountID, TxID: txID, Status: pix.CobActive, Key: in.Key, AmountCents: in.AmountCents,
		PayerRequest: in.PayerRequest, Info: in.Info, Debtor: in.Debtor, DueDate: in.DueDate, ValidityAfterDue: validity,
		Terms: in.Terms, CreatedAt: s.now().UTC().Truncate(time.Millisecond),
	}
	return s.insert(ctx, c, in.LocationID)
}

// DueRevision is what PATCH /cobv/{txid} changes; nil leaves a field as it is. Each term of valor replaces the one
// stored.
type DueRevision struct {
	Remove           bool
	DueDate          *time.Time
	ValidityAfterDue *int
	Debtor           *pix.Devedor
	Key              *string
	AmountCents      *int64
	Multa            *pix.DueTerm
	Juros            *pix.DueTerm
	Abatimento       *pix.DueTerm
	Desconto         *pix.Discount
	PayerRequest     *string
	Info             *[]pix.InfoAdicional
	LocationID       *int64
}

// ReviseDue changes an active charge with a due date that was not paid, and counts a revision.
func (s *Service) ReviseDue(ctx context.Context, accountID, txID string, r DueRevision) (Charge, error) {
	c, err := s.GetDue(ctx, accountID, txID)
	if err != nil {
		return Charge{}, err
	}
	if c.Status != pix.CobActive {
		return Charge{}, fmt.Errorf("%w: the charge is %s", ErrInvalid, c.Status)
	}
	set(&c.DueDate, r.DueDate)
	set(&c.ValidityAfterDue, r.ValidityAfterDue)
	if r.Debtor != nil {
		c.Debtor = r.Debtor
	}
	set(&c.Key, r.Key)
	set(&c.AmountCents, r.AmountCents)
	if r.Multa != nil {
		c.Terms.Multa = r.Multa
	}
	if r.Juros != nil {
		c.Terms.Juros = r.Juros
	}
	if r.Abatimento != nil {
		c.Terms.Abatimento = r.Abatimento
	}
	if r.Desconto != nil {
		c.Terms.Desconto = r.Desconto
	}
	set(&c.PayerRequest, r.PayerRequest)
	set(&c.Info, r.Info)
	return s.update(ctx, c, r.Remove, r.LocationID)
}

// GetDue reads a charge with a due date with the payments received for it; one settled payment concludes it.
func (s *Service) GetDue(ctx context.Context, accountID, txID string) (Charge, error) {
	return s.get(ctx, KindCobV, accountID, txID)
}

// GetDueRevision reads a charge with a due date as the given revision left it (GET /cobv/{txid}?revisao=N).
func (s *Service) GetDueRevision(ctx context.Context, accountID, txID string, revision int) (Charge, error) {
	return s.getRevision(ctx, KindCobV, accountID, txID, revision)
}

// DueAmount is valor.final of c, and how it is reached, if paid on day.
func (s *Service) DueAmount(c Charge, day time.Time) pix.DueAmount {
	return c.Terms.Amount(c.AmountCents, c.DueDate, day)
}

// checkDue applies the rules of CobVSolicitada that a cob does not have.
func (s *Service) checkDue(c Charge) error {
	d := c.Debtor
	switch {
	case c.DueDate.IsZero():
		return fmt.Errorf("%w: calendario.dataDeVencimento required", ErrInvalid)
	case !s.pastDue && c.DueDate.Before(pix.Today(c.CreatedAt)):
		return fmt.Errorf("%w: calendario.dataDeVencimento before the day the charge was made", ErrInvalid)
	case c.ValidityAfterDue < 0:
		return fmt.Errorf("%w: calendario.validadeAposVencimento from 0", ErrInvalid)
	case d == nil || d.Nome == "" || (d.CPF == "" && d.CNPJ == ""):
		return fmt.Errorf("%w: devedor required, with nome and a cpf or a cnpj", ErrInvalid)
	case c.Editable:
		return fmt.Errorf("%w: a cobv has no modalidadeAlteracao", ErrInvalid)
	case c.AmountCents <= 0:
		return fmt.Errorf("%w: valor.original must be above zero", ErrInvalid)
	}
	if err := c.Terms.Check(c.AmountCents, c.DueDate); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// DuePayload is the signed payload of the cobv at the location with token (GET /qr/v2/cobv/{token}), computed for the
// payment date dpp ("YYYY-MM-DD") of a payer of the municipality codMun. Without dpp it is the due date while it has not
// passed, and today after (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.7.1.2). ErrPaymentDate when dpp is
// not a date, is before today or after the last day the charge can be paid, or codMun is not an IBGE code.
func (s *Service) DuePayload(ctx context.Context, token, dpp, codMun string) (string, error) {
	l, found, err := s.store.LocationByToken(ctx, token)
	if err != nil {
		return "", err
	}
	if !found || l.TxID == "" || l.Kind != KindCobV {
		return "", ErrLocationNotFound
	}
	c, err := s.GetDue(ctx, l.AccountID, l.TxID)
	if err != nil {
		return "", err
	}
	day, err := s.paymentDate(c, dpp, codMun)
	if err != nil {
		return "", err
	}
	p, err := s.duePayloadOf(ctx, c, day)
	if err != nil {
		return "", err
	}
	body, err := jsonOf(p)
	if err != nil {
		return "", err
	}
	return s.signer.Sign(body)
}

func (s *Service) paymentDate(c Charge, dpp, codMun string) (time.Time, error) {
	if codMun != "" && !pix.ValidMunicipality(codMun) {
		return time.Time{}, fmt.Errorf("%w: codMun %q is not a code of the IBGE table", ErrPaymentDate, codMun)
	}
	today := pix.Today(s.now())
	day := today
	if dpp == "" {
		if !today.After(c.DueDate) {
			day = c.DueDate
		}
	} else {
		var err error
		if day, err = pix.ParseDate(dpp); err != nil {
			return time.Time{}, fmt.Errorf("%w: DPP: %v", ErrPaymentDate, err)
		}
		if day.Before(today) {
			return time.Time{}, fmt.Errorf("%w: DPP before today", ErrPaymentDate)
		}
	}
	if last := pix.LastPayableDay(c.DueDate, c.ValidityAfterDue); day.After(last) {
		return time.Time{}, fmt.Errorf("%w: the charge can be paid up to %s", ErrPaymentDate, pix.FormatDate(last))
	}
	return day, nil
}

func (s *Service) duePayloadOf(ctx context.Context, c Charge, day time.Time) (pix.CobVPayload, error) {
	rec, err := s.Receiver(ctx, c)
	if err != nil {
		return pix.CobVPayload{}, err
	}
	var p pix.CobVPayload
	p.Revisao = c.Revision
	p.Calendario.Criacao, p.Calendario.Apresentacao = c.CreatedAt, s.now().UTC()
	p.Calendario.DataDeVencimento, p.Calendario.ValidadeAposVencimento = pix.FormatDate(c.DueDate), c.ValidityAfterDue
	p.Devedor = c.Debtor
	p.Recebedor = &rec
	amt := s.DueAmount(c, day)
	p.Valor.Original, p.Valor.Final = Amount(amt.Original), Amount(amt.Final)
	p.Valor.Multa, p.Valor.Juros = nonZero(amt.Fine), nonZero(amt.Interest)
	p.Valor.Abatimento, p.Valor.Desconto = nonZero(amt.Rebate), nonZero(amt.Discount)
	p.Chave, p.TxID, p.SolicitacaoPagador, p.InfoAdicionais, p.Status = c.Key, c.TxID, c.PayerRequest, c.Info, c.Status
	return p, nil
}

// Receiver is the holder of the charge's account, as recebedor of a cobv. The wallet keeps no address of its customers:
// only the city of its QR codes goes.
func (s *Service) Receiver(ctx context.Context, c Charge) (pix.Recebedor, error) {
	a, err := s.accounts.Account(ctx, c.AccountID)
	if err != nil {
		return pix.Recebedor{}, err
	}
	r := pix.Recebedor{Nome: a.HolderName, Cidade: s.city}
	if len(a.TaxID) == 11 {
		r.CPF = a.TaxID
	} else {
		r.CNPJ = a.TaxID
	}
	return r, nil
}

// nonZero writes an amount of the payload, left out when zero: the manual shows the payer only the components there are.
func nonZero(cents int64) string {
	if cents == 0 {
		return ""
	}
	return Amount(cents)
}
