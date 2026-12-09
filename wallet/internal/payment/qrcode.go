package payment

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pixfake/wallet/internal/brcode"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
)

var (
	ErrQRCodeInvalid     = errors.New("payment: invalid QR code")
	ErrQRCodeUnsupported = errors.New("payment: QR code not supported")
	// The charge of a dynamic QR code was paid, removed or expired, or its location does not know it.
	ErrChargeUnavailable = errors.New("payment: charge no longer payable")
	// The reasons a charge cannot be paid, all ErrChargeUnavailable: the payer is told which (manual, §6.5.2).
	ErrChargeConcluded = fmt.Errorf("%w: paid already", ErrChargeUnavailable)
	ErrChargeRemoved   = fmt.Errorf("%w: removed", ErrChargeUnavailable)
	ErrChargeExpired   = fmt.Errorf("%w: expired", ErrChargeUnavailable)
	ErrChargeNotFound  = fmt.Errorf("%w: unknown at the location", ErrChargeUnavailable)
)

// Charges reads the charge of a dynamic QR code at its location, signature checked, with the signed token as served: an
// immediate charge, or one with a due date computed for payment on dpp by a payer of the municipality codMun.
type Charges interface {
	ReadCharge(ctx context.Context, location string) (pix.CobPayload, string, error)
	ReadDueCharge(ctx context.Context, location string, dpp time.Time, codMun string) (pix.CobVPayload, string, error)
}

var (
	dynamicTxID = regexp.MustCompile(`^[a-zA-Z0-9]{26,35}$`)
	cobAmount   = regexp.MustCompile(`^[0-9]{1,10}\.[0-9]{2}$`)
)

// WithCharges lets the wallet pay dynamic QR codes; without it they are ErrQRCodeUnsupported.
func (s *Service) WithCharges(c Charges) *Service {
	s.charges = c
	return s
}

// WithMunicipality sets the IBGE code of the municipality (codMun) the wallet tells the receiver of a charge with a due
// date its payers are in; the default is pix.DefaultMunicipality. The wallet keeps no address of its customers.
func (s *Service) WithMunicipality(codMun string) *Service {
	if codMun != "" {
		s.codMun = codMun
	}
	return s
}

const (
	InitiationStatic  = "QRES"
	InitiationDynamic = "QRDN"

	DefaultCity = "SAO PAULO"
)

type StaticQRInput struct {
	AccountID   string
	Key         string
	AmountCents int64  // 0 lets the payer choose
	TxID        string // up to 25 letters and digits; empty for none
	Info        string
	// Withdrawal makes a code of Pix Saque: the account is an agent of the wallet, the withdrawal service facilitator.
	Withdrawal bool
}

// StaticQRCode makes the BR Code ("Pix Copia e Cola") of a static QR code for a key of the account. Nothing is stored: the
// payment comes back with the txid.
func (s *Service) StaticQRCode(ctx context.Context, in StaticQRInput) (string, error) {
	if in.AccountID == "" || in.Key == "" {
		return "", fmt.Errorf("%w: account and key required", ErrInvalid)
	}
	acct, err := s.accounts.Account(ctx, in.AccountID)
	if err != nil {
		return "", err
	}
	if acct.Status != ledger.Active {
		return "", fmt.Errorf("%w: account not active", ErrInvalid)
	}
	owner, found, err := s.keys.AccountOf(ctx, in.Key)
	if err != nil {
		return "", err
	}
	if !found || owner != acct.ID {
		return "", fmt.Errorf("%w: the key is not of the account", ErrInvalid)
	}
	code := brcode.Code{
		Key: in.Key, Info: in.Info, AmountCents: in.AmountCents, TxID: in.TxID, Name: brcode.Name(acct.HolderName), City: s.city,
	}
	if in.Withdrawal {
		code.FSS = s.ispb
	}
	payload, err := brcode.Encode(code)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return payload, nil
}

// QRResolution is a resolution of a QR code, with what the payer is shown besides the payee. The embedded AmountCents
// is the amount the payment must have; when it is 0 the payer chooses, and SuggestedCents may propose one.
type QRResolution struct {
	Resolution
	Info           string
	PayerRequest   string // solicitacaoPagador: what the payer is asked to write in the message
	SuggestedCents int64
	ExpiresAt      time.Time // of the charge of a dynamic QR code; zero for a static one

	// Of a charge with a due date (cobv): its due date, a civil date, and how the amount was reached for today.
	DueDate time.Time
	Due     *pix.DueAmount

	// Of a composite code: the recurrence offered.
	Recurrence *RecurrenceOffer
}

// ResolveQRCode reads a BR Code and resolves its key as ResolveKey does; the payment then carries the code's txid and
// amount.
func (s *Service) ResolveQRCode(ctx context.Context, accountID, payload string) (QRResolution, error) {
	code, err := brcode.Parse(payload)
	switch {
	case err != nil:
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeInvalid, err)
	case code.Composite():
		return s.resolveComposite(ctx, accountID, code)
	}
	return s.resolveCode(ctx, accountID, code)
}

// resolveCode resolves what a code pays.
func (s *Service) resolveCode(ctx context.Context, accountID string, code brcode.Code) (QRResolution, error) {
	switch {
	case code.Dynamic():
		return s.resolveCharge(ctx, accountID, code.URL)
	case code.FSS != "":
		return s.resolveStaticWithdrawal(ctx, accountID, code)
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: code.Key, Initiation: InitiationStatic, TxID: code.TxID, AmountCents: code.AmountCents,
	})
	if err != nil {
		return QRResolution{}, err
	}
	return QRResolution{Resolution: res, Info: code.Info}, nil
}

// resolveCharge reads the charge at location. The BR Code's amount and txid are ignored: the payload's prevail.
func (s *Service) resolveCharge(ctx context.Context, accountID, location string) (QRResolution, error) {
	if s.charges == nil {
		return QRResolution{}, fmt.Errorf("%w: dynamic QR codes", ErrQRCodeUnsupported)
	}
	if dueDate(location) {
		return s.resolveDueCharge(ctx, accountID, location)
	}
	p, token, err := s.charges.ReadCharge(ctx, location)
	switch {
	case errors.Is(err, pix.ErrChargeNotFound):
		return QRResolution{}, ErrChargeNotFound
	case errors.Is(err, pix.ErrChargeInvalid):
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeInvalid, err)
	case err != nil:
		return QRResolution{}, err
	case p.Status == pix.CobConcluded:
		return QRResolution{}, ErrChargeConcluded
	case p.Status == pix.CobRemovedByUser, p.Status == pix.CobRemovedByPSP:
		return QRResolution{}, fmt.Errorf("%w (%s)", ErrChargeRemoved, p.Status)
	case p.Status != pix.CobActive:
		return QRResolution{}, fmt.Errorf("%w: status %s", ErrChargeUnavailable, p.Status)
	case !s.now().Before(p.ExpiresAt()):
		return QRResolution{}, fmt.Errorf("%w at %s", ErrChargeExpired, p.ExpiresAt().Format(time.RFC3339))
	case !dynamicTxID.MatchString(p.TxID):
		return QRResolution{}, fmt.Errorf("%w: txid of a charge has 26 to 35 letters and digits", ErrQRCodeInvalid)
	case p.Valor.Retirada != nil:
		return s.resolveWithdrawal(ctx, accountID, p, token)
	case !cobAmount.MatchString(p.Valor.Original):
		return QRResolution{}, fmt.Errorf("%w: valor.original %q", ErrQRCodeInvalid, p.Valor.Original)
	}
	cents, _ := strconv.ParseInt(strings.Replace(p.Valor.Original, ".", "", 1), 10, 64)
	editable := p.Valor.ModalidadeAlteracao == 1
	if cents == 0 && !editable {
		return QRResolution{}, fmt.Errorf("%w: a charge of zero that the payer cannot change", ErrQRCodeInvalid)
	}
	fixed := cents
	if editable {
		fixed = 0
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: p.Chave, Initiation: InitiationDynamic, TxID: p.TxID, AmountCents: fixed,
		ChargeJWS: token, ChargeRevision: p.Revisao,
	})
	if err != nil {
		return QRResolution{}, err
	}
	info := make([]string, len(p.InfoAdicionais))
	for i, a := range p.InfoAdicionais {
		info[i] = a.Nome + ": " + a.Valor
	}
	out := QRResolution{
		Resolution: res, Info: strings.Join(info, "; "), PayerRequest: p.SolicitacaoPagador, ExpiresAt: p.ExpiresAt(),
	}
	if editable {
		out.SuggestedCents = cents
	}
	return out, nil
}

// resolveDueCharge reads the charge with a due date at location, computed for payment today in Brasília (Manual de
// Padrões para Iniciação do Pix 2.10.0, section 2.7.1.2). The payment must have valor.final, which the payer cannot change.
func (s *Service) resolveDueCharge(ctx context.Context, accountID, location string) (QRResolution, error) {
	today := pix.Today(s.now())
	p, token, err := s.charges.ReadDueCharge(ctx, location, today, s.codMun)
	switch {
	case errors.Is(err, pix.ErrChargeNotFound):
		return QRResolution{}, ErrChargeNotFound
	case errors.Is(err, pix.ErrChargeDateRefused):
		return QRResolution{}, fmt.Errorf("%w: the receiver refused payment today", ErrChargeExpired)
	case errors.Is(err, pix.ErrChargeInvalid):
		return QRResolution{}, fmt.Errorf("%w: %v", ErrQRCodeInvalid, err)
	case err != nil:
		return QRResolution{}, err
	case p.Status == pix.CobConcluded:
		return QRResolution{}, ErrChargeConcluded
	case p.Status == pix.CobRemovedByUser, p.Status == pix.CobRemovedByPSP:
		return QRResolution{}, fmt.Errorf("%w (%s)", ErrChargeRemoved, p.Status)
	case p.Status != pix.CobActive:
		return QRResolution{}, fmt.Errorf("%w: status %s", ErrChargeUnavailable, p.Status)
	case !dynamicTxID.MatchString(p.TxID):
		return QRResolution{}, fmt.Errorf("%w: txid of a charge has 26 to 35 letters and digits", ErrQRCodeInvalid)
	}
	due, err := pix.ParseDate(p.Calendario.DataDeVencimento)
	if err != nil || p.Calendario.ValidadeAposVencimento < 0 {
		return QRResolution{}, fmt.Errorf("%w: calendario of a charge with a due date", ErrQRCodeInvalid)
	}
	last := pix.LastPayableDay(due, p.Calendario.ValidadeAposVencimento)
	if today.After(last) {
		return QRResolution{}, fmt.Errorf("%w: payable up to %s", ErrChargeExpired, pix.FormatDate(last))
	}
	var amount pix.DueAmount
	for _, f := range []struct {
		v   string
		dst *int64
	}{{p.Valor.Original, &amount.Original}, {p.Valor.Multa, &amount.Fine}, {p.Valor.Juros, &amount.Interest},
		{p.Valor.Abatimento, &amount.Rebate}, {p.Valor.Desconto, &amount.Discount}, {p.Valor.Final, &amount.Final}} {
		if f.v == "" {
			continue
		}
		n, ok := pix.Cents(f.v)
		if !ok {
			return QRResolution{}, fmt.Errorf("%w: valor %q", ErrQRCodeInvalid, f.v)
		}
		*f.dst = n
	}
	if amount.Final <= 0 {
		return QRResolution{}, fmt.Errorf("%w: valor.final must be above zero", ErrQRCodeInvalid)
	}
	res, err := s.resolve(ctx, Resolution{
		AccountID: accountID, Key: p.Chave, Initiation: InitiationDynamic, TxID: p.TxID, AmountCents: amount.Final,
		ChargeJWS: token, ChargeRevision: p.Revisao,
	})
	if err != nil {
		return QRResolution{}, err
	}
	info := make([]string, len(p.InfoAdicionais))
	for i, a := range p.InfoAdicionais {
		info[i] = a.Nome + ": " + a.Valor
	}
	return QRResolution{
		Resolution: res, Info: strings.Join(info, "; "), PayerRequest: p.SolicitacaoPagador, ExpiresAt: pix.EndOfDay(last),
		DueDate: due, Due: &amount,
	}, nil
}

// dueDate tells a location of a charge with a due date (/cobv/), whose amount is valor.final. The host is not part of
// the path.
func dueDate(location string) bool {
	_, path, _ := strings.Cut(location, "/")
	for _, seg := range strings.Split(path, "/") {
		if seg == "cobv" {
			return true
		}
	}
	return false
}
