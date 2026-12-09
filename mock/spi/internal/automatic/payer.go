package automatic

import (
	"context"
	"errors"
	"fmt"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

// The simulated bank's side as the payer's PSP (Manual de Fluxos 5.1.1, 5.2.1): it takes a request (pain.009) for one of
// its customers, acknowledges it (PDNG) and confirms it (CFDB) when the customer accepts, schedules or refuses each
// charge (pain.013 / pain.014), pays it on its date with a pacs.008 AUTO, and cancels with a pain.011.

// Status of an authorization at the payer's bank.
const (
	AuthPending   = "PENDING"
	AuthActive    = "ACTIVE"
	AuthRejected  = "REJECTED"
	AuthCancelled = "CANCELLED"
)

// Status of a charge the payer's bank got.
const (
	ChargeScheduled = "SCHEDULED"
	ChargeRefused   = "REFUSED"
	ChargeSent      = "SENT" // its pacs.008 is out
	ChargePaid      = "PAID"
	ChargeFailed    = "FAILED"
	ChargeCancelled = "CANCELLED"
)

// PayerCity is the codMun the simulated banks tell of their customers (São Paulo).
const PayerCity = "3550308"

// autoAccept are the customers who accept a request at once; any other waits for the control API.
var autoAccept = map[string]bool{"99000002/00456789": true} // Carlos Mendes, Banco Alfa

// Authorization is a recurrence a customer of a simulated bank was asked to authorize.
type Authorization struct {
	ID             string
	Participant    string // the simulated bank, the payer's PSP
	RequestID      string // the SC... of the pain.009
	ReceiverISPB   string
	CreditorName   string
	CreditorTaxID  string
	PayerBranch    string
	PayerAccount   string
	PayerTaxID     string
	Frequency      string
	FirstDate      string
	FinalDate      string
	AmountCents    int64
	FloorCents     int64
	MaxCents       int64 // the customer's maximum; 0 for none
	Contract       string
	Description    string
	Status         string
	Reason         string
	CancelledBy    string // PAYER or RECEIVER
	ConfirmationID string // the IS... of the bank's confirmation, which the receiver's refers to
	ConfirmedAt    time.Time
	ExpiresAt      time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Retries tells whether the receiver may try again after a due date (RR...).
func (a Authorization) Retries() bool { return len(a.ID) > 1 && a.ID[1] == 'R' }

// Charge is a charge (pain.013) a simulated bank got for one of its customers.
type Charge struct {
	EndToEndID          string
	Participant         string
	MandateID           string
	TxID                string
	Date                string // the day it is paid
	AmountCents         int64
	Purpose             string
	Message             string
	ReceiverISPB        string
	ReceiverTaxID       string
	ReceiverBranch      string
	ReceiverAccount     string
	ReceiverAccountType string
	Status              string
	Reason              string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type PayerStore interface {
	CreateAuthorization(ctx context.Context, a Authorization) error // ErrExists
	Authorization(ctx context.Context, id string) (Authorization, error)
	UpdateAuthorization(ctx context.Context, id string, change func(*Authorization) bool) (Authorization, error)
	CreatePayerCharge(ctx context.Context, c Charge) error // ErrExists
	PayerCharge(ctx context.Context, endToEndID string) (Charge, error)
	UpdatePayerCharge(ctx context.Context, endToEndID string, change func(*Charge) bool) (Charge, error)
	PayerCharges(ctx context.Context, mandateID string) ([]Charge, error)
	// DueCharges lists scheduled charges to be paid on or before date (YYYY-MM-DD).
	DuePayerCharges(ctx context.Context, date string, limit int) ([]Charge, error)
}

func (s *Service) today() string { return s.now().In(s.loc).Format(time.DateOnly) }

func (s *Service) report(ctx context.Context, bank string, a iso.MandateAcceptance) error {
	now := iso.FormatTime(s.now())
	body, err := iso.NewPain012(bank, pix.SPIISPB, msgID(bank), now, bank, a).Marshal()
	return s.send(ctx, bank, body, err)
}

func (s *Service) authMandate(a Authorization, reqID, ref string) iso.Mandate {
	m := mandateOf(Recurrence{
		ID: a.ID, Participant: a.ReceiverISPB, Frequency: a.Frequency, FirstDate: a.FirstDate, FinalDate: a.FinalDate,
		AmountCents: a.AmountCents, CreditorName: a.CreditorName, CreditorTaxID: a.CreditorTaxID, PayerTaxID: a.PayerTaxID,
		PayerISPB: a.Participant, PayerBranch: a.PayerBranch, PayerAccount: a.PayerAccount, Contract: a.Contract,
		Description: a.Description,
	}, reqID)
	m.MndtRef = ref
	return m
}

// onRequest handles a pain.009 for a customer of the bank: refused when the account cannot be charged, otherwise kept
// PENDING and acknowledged (PDNG); a customer of autoAccept accepts it at once.
func (s *Service) onRequest(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain009(body)
	if err != nil {
		return err
	}
	for _, r := range m.Mandates() {
		refuse := func(reason string) error {
			answer := r.Mandate
			answer.MndtReqID, answer.MndtRef, answer.Adjstmnt = s.dated("IS", bank), r.MndtReqID, nil
			return s.report(ctx, bank, iso.Refused(answer, reason))
		}
		number, branch, taxID := r.DbtrAcct.ID.Othr.Number, r.DbtrAcct.ID.Othr.Branch, r.Dbtr.ID.TaxID()
		acct, err := s.accounts.GetAccount(ctx, bank, number)
		reason := ""
		switch {
		case errors.Is(err, pix.ErrAccountNotFound) || (err == nil && branch != "" && branch != acct.Branch):
			reason = "AC01"
		case err != nil:
			return err
		case acct.Status == pix.AccountClosed:
			reason = "AC04"
		case acct.Status == pix.AccountBlocked:
			reason = "AC06"
		case acct.HolderTaxID != taxID:
			reason = "AP02"
		case !frequencies[r.Ocrncs.Frqcy.Tp]:
			reason = "CH16"
		}
		if reason != "" {
			if err := refuse(reason); err != nil {
				return err
			}
			continue
		}
		expires, _ := iso.ParseTime(r.SplmtryData.At("EXPR"))
		now := s.now().UTC().Truncate(time.Millisecond)
		a := Authorization{
			ID: r.MndtID, Participant: bank, RequestID: r.MndtReqID, ReceiverISPB: r.CdtrAgt.ISPB(), CreditorName: r.Cdtr.Nm,
			CreditorTaxID: r.Cdtr.ID.TaxID(), PayerBranch: acct.Branch, PayerAccount: acct.Number, PayerTaxID: taxID,
			Frequency: r.Ocrncs.Frqcy.Tp, FirstDate: r.Ocrncs.FrstColltnDt, FinalDate: r.Ocrncs.FnlColltnDt,
			Contract: r.RfrdDoc.Nb, Description: r.RfrdDoc.CdtrRef, Status: AuthPending, ExpiresAt: expires, CreatedAt: now,
			UpdatedAt: now,
		}
		if r.ColltnAmt != nil {
			a.AmountCents, _ = pix.ParseAmount(r.ColltnAmt.Value)
		}
		if r.Adjstmnt != nil {
			a.FloorCents, _ = pix.ParseAmount(r.Adjstmnt.Amt.Value)
		}
		if err := s.store.CreateAuthorization(ctx, a); errors.Is(err, ErrExists) {
			stored, err := s.store.Authorization(ctx, a.ID)
			if err != nil {
				return err
			}
			if stored.RequestID != a.RequestID || stored.Status != AuthPending {
				if err := refuse("AM05"); err != nil {
					return err
				}
				continue
			}
			a = stored
		} else if err != nil {
			return err
		}
		ack := iso.Accepted(s.authMandate(a, s.dated("IS", bank), a.RequestID),
			iso.NewSupplement(iso.MandatePending, "CRTN", iso.FormatTime(a.CreatedAt), "UPDT", iso.FormatTime(s.now())))
		if err := s.report(ctx, bank, ack); err != nil {
			return err
		}
		if autoAccept[bank+"/"+a.PayerAccount] {
			if _, err := s.AcceptAuthorization(ctx, a.ID, 0); err != nil && !errors.Is(err, ErrConflict) {
				return err
			}
		}
	}
	return nil
}

// AcceptAuthorization has the customer accept a pending request, with an optional maximum per charge (only when the
// amount varies, at least the receiver's floor): the bank confirms it (pain.012 CFDB with AUT1 and the municipality).
func (s *Service) AcceptAuthorization(ctx context.Context, id string, maxCents int64) (Authorization, error) {
	var why error
	a, err := s.store.UpdateAuthorization(ctx, id, func(a *Authorization) bool {
		switch {
		case a.Status != AuthPending:
			why = fmt.Errorf("%w: the authorization is %s", ErrConflict, a.Status)
		case !a.ExpiresAt.IsZero() && !s.now().Before(a.ExpiresAt):
			why = fmt.Errorf("%w: the request expired", ErrConflict)
		case maxCents < 0 || (maxCents > 0 && (a.AmountCents > 0 || maxCents < a.FloorCents)):
			why = fmt.Errorf("%w: a maximum only for a varying amount, and at least the receiver's floor", ErrInvalid)
		default:
			a.Status, a.MaxCents, a.ConfirmationID, a.UpdatedAt = AuthActive, maxCents, s.dated("IS", a.Participant), s.now()
			return true
		}
		return false
	})
	if err != nil || why != nil {
		return a, errors.Join(err, why)
	}
	now := iso.FormatTime(s.now())
	m := s.authMandate(a, a.ConfirmationID, "")
	m.Dbtr.PstlAdr = &struct {
		TwnNm string `xml:"TwnNm"`
	}{PayerCity}
	return a, s.report(ctx, a.Participant, iso.Accepted(m, iso.NewSupplement(iso.MandateConfirmed,
		"CRTN", iso.FormatTime(a.CreatedAt), "UPDT", now, "AUT1", now)))
}

// RejectAuthorization has the customer refuse a pending request: AP13 (does not know the receiver) or AP14.
func (s *Service) RejectAuthorization(ctx context.Context, id, reason string) (Authorization, error) {
	if reason == "" {
		reason = "AP14"
	}
	if reason != "AP13" && reason != "AP14" {
		return Authorization{}, fmt.Errorf("%w: reason is AP13 or AP14", ErrInvalid)
	}
	changed := false
	a, err := s.store.UpdateAuthorization(ctx, id, func(a *Authorization) bool {
		if a.Status != AuthPending {
			return false
		}
		a.Status, a.Reason, a.CancelledBy, a.UpdatedAt, changed = AuthRejected, reason, "PAYER", s.now(), true
		return true
	})
	if err != nil {
		return a, err
	}
	if !changed {
		return a, fmt.Errorf("%w: the authorization is %s", ErrConflict, a.Status)
	}
	return a, s.report(ctx, a.Participant, iso.Refused(s.authMandate(a, s.dated("IS", a.Participant), a.RequestID), reason))
}

// CancelAuthorization has the customer cancel an active authorization (pain.011 SLDB): its charges not yet paid are
// dropped.
func (s *Service) CancelAuthorization(ctx context.Context, id string) (Authorization, error) {
	a, changed, err := s.cancelAuthorization(ctx, id, "SLDB", "PAYER", AuthActive)
	if err != nil {
		return a, err
	}
	if !changed {
		return a, fmt.Errorf("%w: the authorization is %s", ErrConflict, a.Status)
	}
	now := iso.FormatTime(s.now())
	c := iso.NewCancellation(s.authMandate(a, s.dated("IC", a.Participant), ""), a.PayerTaxID, "SLDB",
		iso.NewSupplement("", "CRTN", iso.FormatTime(a.CreatedAt), "CLTN", now))
	body, err := iso.NewPain011(a.Participant, pix.SPIISPB, msgID(a.Participant), now, a.Participant, c).Marshal()
	return a, s.send(ctx, a.Participant, body, err)
}

func (s *Service) cancelAuthorization(ctx context.Context, id, reason, by string, from ...string) (Authorization, bool, error) {
	changed := false
	a, err := s.store.UpdateAuthorization(ctx, id, func(a *Authorization) bool {
		for _, st := range from {
			if a.Status == st {
				a.Status, a.Reason, a.CancelledBy, a.UpdatedAt, changed = AuthCancelled, reason, by, s.now(), true
				return true
			}
		}
		return false
	})
	if err != nil || !changed {
		return a, changed, err
	}
	list, err := s.store.PayerCharges(ctx, id)
	if err != nil {
		return a, true, err
	}
	for _, c := range list {
		if _, err := s.store.UpdatePayerCharge(ctx, c.EndToEndID, func(c *Charge) bool {
			if c.Status != ChargeScheduled {
				return false
			}
			c.Status, c.Reason, c.UpdatedAt = ChargeCancelled, "MANDATE_CANCELLED", s.now()
			return true
		}); err != nil {
			return a, true, err
		}
	}
	return a, true, nil
}

// onPayerCancellation handles the receiver's PSP cancelling a request or an authorization of a customer of the bank:
// confirmed with CCLD, or refused with MD01.
func (s *Service) onPayerCancellation(ctx context.Context, bank string, c iso.MandateCancellation) error {
	mndt := c.OrgnlMndt.OrgnlMndt
	a, changed, err := s.cancelAuthorization(ctx, mndt.MndtID, c.CxlRsn.Rsn.Prtry, "RECEIVER", AuthPending, AuthActive)
	if errors.Is(err, ErrNotFound) || (err == nil && a.Participant != bank) {
		changed, err = false, nil
	}
	if err != nil {
		return err
	}
	if !changed && !(a.Status == AuthCancelled && a.CancelledBy == "RECEIVER") {
		answer := mndt
		answer.MndtReqID, answer.MndtRef = s.dated("IS", bank), mndt.MndtReqID
		return s.report(ctx, bank, iso.Refused(answer, "MD01"))
	}
	return s.report(ctx, bank, iso.Accepted(s.authMandate(a, s.dated("IS", bank), mndt.MndtReqID),
		iso.NewSupplement(iso.MandateCancelled, "CRTN", iso.FormatTime(a.CreatedAt), "UPDT", iso.FormatTime(s.now()))))
}

// onPayerReport handles the receiver's PSP answering the bank as the payer's PSP: its confirmation of the customer's,
// or a refusal of it (AP07).
func (s *Service) onPayerReport(ctx context.Context, bank string, rep iso.MandateAcceptance) error {
	mndt := rep.OrgnlMndt.OrgnlMndt
	a, err := s.store.Authorization(ctx, mndt.MndtID)
	if errors.Is(err, ErrNotFound) || (err == nil && (a.Participant != bank || mndt.MndtRef != a.ConfirmationID)) {
		s.log.InfoContext(ctx, "pain.012 for the payer's bank", "bank", bank, "mandate", mndt.MndtID, "status", rep.Status(),
			"reason", rep.Reason())
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.store.UpdateAuthorization(ctx, a.ID, func(a *Authorization) bool {
		switch {
		case rep.AccptncRslt.Accptd && a.ConfirmedAt.IsZero():
			a.ConfirmedAt, a.UpdatedAt = s.now(), s.now()
		case !rep.AccptncRslt.Accptd && a.Status == AuthActive:
			a.Status, a.Reason, a.CancelledBy, a.UpdatedAt = AuthRejected, rep.Reason(), "RECEIVER", s.now()
		default:
			return false
		}
		return true
	})
	return err
}

// onInstruction handles a charge for a customer of the bank: scheduled (ACSP) or refused (RJCT). A charge due today is
// taken, which a real payer's PSP refuses (FCD2), so a test need not wait two days. The same charge again gets the same
// answer.
func (s *Service) onInstruction(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain013(body)
	if err != nil {
		return err
	}
	for _, p := range m.Instructions() {
		t := p.CdtTrfTx
		c, err := s.store.PayerCharge(ctx, t.PmtID.EndToEnd)
		if errors.Is(err, ErrNotFound) {
			cents, _ := pix.ParseAmount(t.Amt.InstdAmt.Value)
			now := s.now().UTC().Truncate(time.Millisecond)
			c = Charge{
				EndToEndID: t.PmtID.EndToEnd, Participant: bank, MandateID: t.MndtRltdInf.MndtID, TxID: p.PmtInfID,
				Date: p.XpryDt.Dt, AmountCents: cents, Purpose: t.Purp.Prtry, ReceiverISPB: t.CdtrAgt.ISPB(),
				ReceiverTaxID: t.Cdtr.ID.TaxID(), ReceiverBranch: t.CdtrAcct.Branch(), ReceiverAccount: t.CdtrAcct.Number(),
				ReceiverAccountType: t.CdtrAcct.Type(), Status: ChargeScheduled, CreatedAt: now, UpdatedAt: now,
			}
			if t.RmtInf != nil {
				c.Message = t.RmtInf.Ustrd
			}
			if c.Reason, err = s.check(ctx, bank, p, c); err != nil {
				return err
			}
			if c.Reason != "" {
				c.Status = ChargeRefused
			}
			if err := s.store.CreatePayerCharge(ctx, c); err != nil && !errors.Is(err, ErrExists) {
				return err
			}
		} else if err != nil {
			return err
		}
		reason := ""
		if c.Status == ChargeRefused {
			reason = c.Reason
		}
		now := iso.FormatTime(s.now())
		out, err := iso.NewPain014(bank, pix.SPIISPB, msgID(bank), now, iso.NewInstructionStatus(p, reason, now)).Marshal()
		if err := s.send(ctx, bank, out, err); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) check(ctx context.Context, bank string, p iso.PaymentInstruction, c Charge) (string, error) {
	a, err := s.store.Authorization(ctx, c.MandateID)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && (a.Participant != bank || a.ReceiverISPB != c.ReceiverISPB)):
		return "MIDI", nil
	case err != nil:
		return "", err
	case a.Status != AuthActive:
		return "MSUC", nil
	case p.Dbtr.ID.TaxID() != a.PayerTaxID:
		return "DENC", nil
	case c.ReceiverTaxID != a.CreditorTaxID:
		return "CRNC", nil
	}
	acct, err := s.accounts.GetAccount(ctx, bank, a.PayerAccount)
	if err != nil {
		return "", err
	}
	date, errDate := time.Parse(time.DateOnly, c.Date)
	today, _ := time.Parse(time.DateOnly, s.today())
	switch {
	case acct.Status == pix.AccountClosed:
		return "AC05", nil
	case acct.Status == pix.AccountBlocked:
		return "AC06", nil
	case a.AmountCents > 0 && c.AmountCents != a.AmountCents:
		return "AM09", nil
	case a.MaxCents > 0 && c.AmountCents > a.MaxCents:
		return "AM02", nil
	case errDate != nil || c.Date < a.FirstDate || (a.FinalDate != "" && c.Date > a.FinalDate):
		return "DTED", nil
	case date.Before(today):
		return "FCD2", nil
	case date.Sub(today) > 10*24*time.Hour:
		return "FCD1", nil
	case c.Purpose == iso.PurposeRetry && !a.Retries():
		return "IRNT", nil
	}
	return "", nil
}

// RunPayer pays, every tick, the charges due today; one whose day went by unpaid fails (PAST_DUE).
func (s *Service) RunPayer(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.PayDue(ctx); err != nil {
				s.log.ErrorContext(ctx, "pay the charges due", "error", err)
			}
		}
	}
}

// PayDue sends the pacs.008 of every scheduled charge due today.
func (s *Service) PayDue(ctx context.Context) error {
	today := s.today()
	list, err := s.store.DuePayerCharges(ctx, today, 100)
	if err != nil {
		return err
	}
	for _, c := range list {
		status := ChargeSent
		if c.Date < today {
			status = ChargeFailed
		}
		claimed := false
		c, err := s.store.UpdatePayerCharge(ctx, c.EndToEndID, func(c *Charge) bool {
			if c.Status != ChargeScheduled {
				return false
			}
			c.Status, c.UpdatedAt, claimed = status, s.now(), true
			if status == ChargeFailed {
				c.Reason = "PAST_DUE"
			}
			return true
		})
		if err != nil {
			return err
		}
		if !claimed || status == ChargeFailed {
			continue
		}
		if err := s.pay(ctx, c); err != nil {
			s.log.ErrorContext(ctx, "pay a charge", "end_to_end_id", c.EndToEndID, "error", err)
		}
	}
	return nil
}

func (s *Service) pay(ctx context.Context, c Charge) error {
	a, err := s.store.Authorization(ctx, c.MandateID)
	if err != nil {
		return err
	}
	payer, err := s.accounts.GetAccount(ctx, c.Participant, a.PayerAccount)
	if err != nil {
		return err
	}
	now := iso.FormatTime(s.now())
	tx := iso.NewCreditTransfer(c.EndToEndID, money(c.AmountCents), now)
	tx.SetDebtor(payer.HolderName, payer.HolderTaxID, c.Participant, payer.Branch, payer.Number, payer.Type)
	tx.SetCreditor(c.ReceiverTaxID, c.ReceiverISPB, c.ReceiverBranch, c.ReceiverAccount, c.ReceiverAccountType, "")
	tx.Mandate.Tp.LclInstrm.Prtry, tx.PmtID.TxID = "AUTO", c.TxID
	if c.Message != "" {
		tx.RmtInf = &iso.Remittance{Ustrd: c.Message}
	}
	body, err := iso.NewPacs008(c.Participant, pix.SPIISPB, msgID(c.Participant), now, "NORM", "PAGAGD", tx).Marshal()
	return s.send(ctx, c.Participant, body, err)
}

// payerSettled marks a charge of a simulated payer paid, or failed, when its pacs.008 ends.
func (s *Service) payerSettled(ctx context.Context, p pix.Payment, status, reason string) error {
	if p.Kind != pix.KindPayment || p.Initiation != "AUTO" || !s.participants.Simulated(p.PayerISPB) {
		return nil
	}
	_, err := s.store.UpdatePayerCharge(ctx, p.EndToEndID, func(c *Charge) bool {
		if c.Status != ChargeSent {
			return false
		}
		c.Status, c.Reason, c.UpdatedAt = status, reason, s.now()
		return true
	})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// OnRejected marks failed the charge a rejected payment of a simulated payer paid. Meant for pix.Processor.OnRejected.
func (s *Service) OnRejected(ctx context.Context, p pix.Payment) error {
	return s.payerSettled(ctx, p, ChargeFailed, p.ReasonCode)
}

// PayerCharge returns a charge a simulated bank got as the payer's PSP.
func (s *Service) PayerCharge(ctx context.Context, endToEndID string) (Charge, error) {
	return s.store.PayerCharge(ctx, endToEndID)
}
