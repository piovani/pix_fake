package automatic

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

// The simulated bank's side, as the receiver's PSP (Manual de Fluxos 5.1.1, 5.1.5, 5.1.6 and 5.2.1).

// A recurrence must be confirmed within this time unless told otherwise.
const DefaultExpiration = 24 * time.Hour

var (
	frequencies = map[string]bool{"WEEK": true, "MNTH": true, "QURT": true, "MIAN": true, "YEAR": true}
	purposes    = map[string]bool{iso.PurposeSchedule: true, iso.PurposeRetry: true, iso.PurposeResend: true}
	txIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]{26,35}$`)
	taxIDs      = regexp.MustCompile(`^([0-9]{11}|[0-9A-Z]{14})$`)
)

type RecurrenceInput struct {
	Participant  string // the simulated bank
	Account      string // of its customer, a company
	PayerISPB    string
	PayerBranch  string
	PayerAccount string
	PayerTaxID   string
	Frequency    string // MNTH when empty
	FirstDate    string
	FinalDate    string
	AmountCents  int64 // fixed amount, or
	FloorCents   int64 // the lowest maximum the payer may set
	Contract     string
	Description  string
	Retries      bool          // allows new tries after a due date (RR...), or not (RN...)
	Expiration   time.Duration // of the request; DefaultExpiration when zero
}

// CreateRecurrence has the bank store a recurrence and ask the payer's PSP to confirm it (pain.009).
func (s *Service) CreateRecurrence(ctx context.Context, in RecurrenceInput) (Recurrence, error) {
	switch {
	case !s.participants.Known(in.PayerISPB) || in.PayerISPB == in.Participant:
		return Recurrence{}, fmt.Errorf("%w: payer ISPB must be another registered participant", ErrInvalid)
	case in.PayerAccount == "" || !taxIDs.MatchString(in.PayerTaxID):
		return Recurrence{}, fmt.Errorf("%w: payer account and CPF or CNPJ required", ErrInvalid)
	}
	r, err := s.newRecurrence(ctx, in)
	if err != nil {
		return Recurrence{}, err
	}
	r.RequestID = s.dated("SC", in.Participant)
	r.PayerISPB, r.PayerBranch, r.PayerAccount, r.PayerTaxID = in.PayerISPB, in.PayerBranch, in.PayerAccount, in.PayerTaxID
	now := r.CreatedAt
	if err := s.store.CreateRecurrence(ctx, r); err != nil {
		return Recurrence{}, err
	}
	req := iso.MandateRequest{Mandate: mandateOf(r, r.RequestID), SplmtryData: *iso.NewSupplement("",
		"CRTN", iso.FormatTime(r.CreatedAt), "CRAT", iso.FormatTime(now), "EXPR", iso.FormatTime(r.ExpiresAt))}
	if amount := r.FloorCents; amount > 0 {
		req.Adjstmnt = &struct {
			DtAdjstmntRuleInd string     `xml:"DtAdjstmntRuleInd"`
			Amt               iso.Amount `xml:"Amt"`
		}{DtAdjstmntRuleInd: "true", Amt: iso.Amount{Ccy: "BRL", Value: money(amount)}}
	}
	body, err := iso.NewPain009(r.Participant, pix.SPIISPB, msgID(r.Participant), iso.FormatTime(now), req).Marshal()
	return r, s.send(ctx, r.Participant, body, err)
}

// newRecurrence checks the terms of a recurrence and makes it, without the payer.
func (s *Service) newRecurrence(ctx context.Context, in RecurrenceInput) (Recurrence, error) {
	if in.Frequency == "" {
		in.Frequency = "MNTH"
	}
	if in.Expiration == 0 {
		in.Expiration = DefaultExpiration
	}
	first, errFirst := time.Parse(time.DateOnly, in.FirstDate)
	var final time.Time
	var errFinal error
	if in.FinalDate != "" {
		final, errFinal = time.Parse(time.DateOnly, in.FinalDate)
	}
	switch {
	case !s.participants.Simulated(in.Participant):
		return Recurrence{}, fmt.Errorf("%w: participant must be a simulated bank", ErrInvalid)
	case !frequencies[in.Frequency]:
		return Recurrence{}, fmt.Errorf("%w: frequency is WEEK, MNTH, QURT, MIAN or YEAR", ErrInvalid)
	case errFirst != nil || errFinal != nil:
		return Recurrence{}, fmt.Errorf("%w: dates are YYYY-MM-DD", ErrInvalid)
	case in.FinalDate != "" && final.Before(first):
		return Recurrence{}, fmt.Errorf("%w: final date before the first", ErrInvalid)
	case in.AmountCents < 0 || in.FloorCents < 0 || (in.AmountCents > 0 && in.FloorCents > 0):
		return Recurrence{}, fmt.Errorf("%w: a fixed amount or a floor for the maximum, not both", ErrInvalid)
	case len(in.Contract) > 35 || len(in.Description) > 35:
		return Recurrence{}, fmt.Errorf("%w: contract and description up to 35 characters", ErrInvalid)
	case in.Expiration < 0:
		return Recurrence{}, fmt.Errorf("%w: expiration must be positive", ErrInvalid)
	}
	acct, err := s.accounts.GetAccount(ctx, in.Participant, in.Account)
	if errors.Is(err, pix.ErrAccountNotFound) {
		return Recurrence{}, fmt.Errorf("%w: account not in the seed of the bank", ErrInvalid)
	}
	if err != nil {
		return Recurrence{}, err
	}
	if len(acct.HolderTaxID) != 14 {
		return Recurrence{}, fmt.Errorf("%w: the receiver of a Pix Automático is a company (CNPJ)", ErrInvalid)
	}
	if in.Contract == "" {
		in.Contract = "CT" + randomText(10)
	}
	kind := "RN"
	if in.Retries {
		kind = "RR"
	}
	now := s.now().UTC().Truncate(time.Millisecond)
	return Recurrence{
		ID: s.dated(kind, in.Participant), Participant: in.Participant,
		Account: acct.Number, Branch: acct.Branch, AccountType: acct.Type, CreditorName: acct.HolderName,
		CreditorTaxID: acct.HolderTaxID, Frequency: in.Frequency, FirstDate: in.FirstDate, FinalDate: in.FinalDate,
		AmountCents: in.AmountCents, FloorCents: in.FloorCents, Contract: in.Contract, Description: in.Description,
		Status: Sent, CreatedAt: now, ExpiresAt: now.Add(in.Expiration), UpdatedAt: now,
	}, nil
}

func mandateOf(r Recurrence, reqID string) iso.Mandate {
	var m iso.Mandate
	m.MndtID, m.MndtReqID = r.ID, reqID
	m.Ocrncs.SeqTp, m.Ocrncs.Frqcy.Tp, m.Ocrncs.FrstColltnDt, m.Ocrncs.FnlColltnDt = "RCUR", r.Frequency, r.FirstDate, r.FinalDate
	m.TrckgInd = "false"
	if r.AmountCents > 0 {
		m.ColltnAmt = &iso.Amount{Ccy: "BRL", Value: money(r.AmountCents)}
	}
	m.SetCreditor(r.CreditorName, r.CreditorTaxID, r.Participant)
	m.SetDebtor(r.PayerTaxID, r.PayerISPB, r.PayerBranch, r.PayerAccount)
	if r.DebtorTaxID != "" && r.DebtorTaxID != r.PayerTaxID {
		m.SetUltimateDebtor(r.DebtorName, r.DebtorTaxID)
	}
	m.RfrdDoc.Nb, m.RfrdDoc.CdtrRef = r.Contract, r.Description
	return m
}

func (s *Service) Recurrence(ctx context.Context, id string) (Recurrence, error) {
	return s.store.Recurrence(ctx, id)
}

// CancelRecurrence has the bank cancel a recurrence: a request still waiting (ERSL) or an approved one (SLCR).
func (s *Service) CancelRecurrence(ctx context.Context, id string) (Recurrence, error) {
	var reason string
	offer := false
	r, err := s.store.UpdateRecurrence(ctx, id, func(r *Recurrence) bool {
		offer = r.Status == Offered
		switch r.Status {
		case Offered, Sent, Received:
			reason = "ERSL"
		case Approved:
			reason = "SLCR"
		default:
			return false
		}
		r.Status, r.Reason, r.CancelledBy, r.UpdatedAt = Cancelled, reason, "RECEIVER", s.now()
		return true
	})
	if err != nil {
		return Recurrence{}, err
	}
	if reason == "" {
		return r, ErrConflict
	}
	if offer {
		return r, nil // nobody to tell
	}
	s.cancelInstructions(ctx, r.ID)
	now := iso.FormatTime(s.now())
	c := iso.NewCancellation(mandateOf(r, s.dated("IC", r.Participant)), r.CreditorTaxID, reason,
		iso.NewSupplement("", "CRTN", iso.FormatTime(r.CreatedAt), "CLTN", now))
	body, err := iso.NewPain011(r.Participant, pix.SPIISPB, msgID(r.Participant), now, r.Participant, c).Marshal()
	return r, s.send(ctx, r.Participant, body, err)
}

func (s *Service) cancelInstructions(ctx context.Context, mandateID string) {
	list, err := s.store.Instructions(ctx, mandateID)
	if err != nil {
		s.log.ErrorContext(ctx, "list instructions", "mandate", mandateID, "error", err)
		return
	}
	for _, in := range list {
		if in.Status != InstructionSent && in.Status != InstructionScheduled {
			continue
		}
		if _, err := s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
			if i.Status != InstructionSent && i.Status != InstructionScheduled {
				return false
			}
			i.Status, i.UpdatedAt = InstructionCancelled, s.now()
			return true
		}); err != nil {
			s.log.ErrorContext(ctx, "cancel instruction", "end_to_end_id", in.EndToEndID, "error", err)
		}
	}
}

type InstructionInput struct {
	MandateID   string
	Date        string // due date, YYYY-MM-DD
	AmountCents int64
	TxID        string // empty makes one; a new try (NTAG, RIFL) repeats the charge's
	Purpose     string // AGND when empty
	Message     string
}

// SendInstruction has the bank send a charge of an approved recurrence for the payer's PSP to schedule (pain.013).
func (s *Service) SendInstruction(ctx context.Context, in InstructionInput) (Instruction, error) {
	if in.Purpose == "" {
		in.Purpose = iso.PurposeSchedule
	}
	date, err := time.Parse(time.DateOnly, in.Date)
	switch {
	case err != nil:
		return Instruction{}, fmt.Errorf("%w: date is YYYY-MM-DD", ErrInvalid)
	case in.AmountCents <= 0:
		return Instruction{}, fmt.Errorf("%w: amount must be positive", ErrInvalid)
	case !purposes[in.Purpose]:
		return Instruction{}, fmt.Errorf("%w: purpose is AGND, NTAG or RIFL", ErrInvalid)
	case in.TxID == "" && in.Purpose != iso.PurposeSchedule:
		return Instruction{}, fmt.Errorf("%w: a new try repeats the txid of the charge", ErrInvalid)
	case in.TxID != "" && !txIDPattern.MatchString(in.TxID):
		return Instruction{}, fmt.Errorf("%w: txid has 26 to 35 letters and digits", ErrInvalid)
	case len([]rune(in.Message)) > 140:
		return Instruction{}, fmt.Errorf("%w: message up to 140 characters", ErrInvalid)
	}
	r, err := s.store.Recurrence(ctx, in.MandateID)
	if err != nil {
		return Instruction{}, err
	}
	if r.Status != Approved {
		return Instruction{}, fmt.Errorf("%w: the recurrence is %s", ErrConflict, r.Status)
	}
	if in.TxID == "" {
		in.TxID = randomText(32)
	}
	now := s.now().UTC().Truncate(time.Millisecond)
	// The EndToEndId carries when the payment is due to be sent; noon in Brasília keeps the whole day within the
	// 12 hours the SPI accepts.
	e2e := "E" + r.Participant + date.Add(15*time.Hour).Format("200601021504") + randomText(11)
	instr := Instruction{
		EndToEndID: e2e, Participant: r.Participant, TxID: in.TxID, MandateID: r.ID, Date: in.Date, AmountCents: in.AmountCents,
		Purpose: in.Purpose, Message: in.Message, Status: InstructionSent, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreateInstruction(ctx, instr); err != nil {
		return Instruction{}, err
	}
	p := iso.NewPaymentInstruction(instr.TxID, e2e, r.ID, in.Date, money(in.AmountCents), in.Purpose)
	if in.Purpose == iso.PurposeSchedule {
		p.ReqdExctnDt = &struct {
			DtTm string `xml:"DtTm"`
		}{DtTm: iso.FormatTime(now)}
	}
	p.SetDebtor(r.PayerTaxID, r.PayerISPB)
	p.SetCreditor(r.CreditorTaxID, r.Participant, r.Branch, r.Account, r.AccountType)
	if in.Message != "" {
		p.CdtTrfTx.RmtInf = &struct {
			Ustrd string `xml:"Ustrd"`
		}{Ustrd: in.Message}
	}
	body, err := iso.NewPain013(r.Participant, pix.SPIISPB, msgID(r.Participant), iso.FormatTime(now), p).Marshal()
	return instr, s.send(ctx, r.Participant, body, err)
}

func (s *Service) Instruction(ctx context.Context, endToEndID string) (Instruction, error) {
	return s.store.Instruction(ctx, endToEndID)
}

func (s *Service) Instructions(ctx context.Context, mandateID string) ([]Instruction, error) {
	return s.store.Instructions(ctx, mandateID)
}

// receive is a simulated bank reading a message the SPI forwarded to it.
func (s *Service) receive(ctx context.Context, bank, def string, body []byte) {
	var err error
	switch def {
	case iso.Pain012ID:
		err = s.onReport(ctx, bank, body)
	case iso.Pain011ID:
		err = s.onCancellation(ctx, bank, body)
	case iso.Pain014ID:
		err = s.onInstructionStatus(ctx, body)
	case iso.Pain009ID:
		err = s.refuseRequest(ctx, bank, body)
	case iso.Pain013ID:
		err = s.refuseInstruction(ctx, bank, body)
	}
	if err != nil {
		s.log.ErrorContext(ctx, "simulated bank could not handle a pain message", "bank", bank, "type", def, "error", err)
	}
}

// onReport handles a pain.012 of the payer's PSP: the answer to the pain.009 (PDNG or a refusal), the payer's decision
// (CFDB or a refusal), or the answer to a pain.011. The payer's confirmation is confirmed back (Manual de Fluxos 5.1.1,
// steps 9 to 12): AP07 when the request expired or was cancelled meanwhile.
func (s *Service) onReport(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain012(body)
	if err != nil {
		return err
	}
	for _, a := range m.Reports() {
		mndt := a.OrgnlMndt.OrgnlMndt
		r, err := s.store.Recurrence(ctx, mndt.MndtID)
		if errors.Is(err, ErrNotFound) || (err == nil && r.Participant != bank) {
			s.log.WarnContext(ctx, "pain.012 of an unknown recurrence", "bank", bank, "mandate", mndt.MndtID)
			continue
		}
		if err != nil {
			return err
		}
		switch {
		case !a.AccptncRslt.Accptd:
			_, err = s.store.UpdateRecurrence(ctx, r.ID, func(r *Recurrence) bool {
				if r.Status != Sent && r.Status != Received {
					return false // the answer to a pain.011 of the bank: the cancellation stands
				}
				r.Status, r.Reason, r.UpdatedAt = Rejected, a.Reason(), s.now()
				return true
			})
		case a.Status() == iso.MandatePending:
			_, err = s.store.UpdateRecurrence(ctx, r.ID, func(r *Recurrence) bool {
				if r.Status != Sent {
					return false
				}
				r.Status, r.UpdatedAt = Received, s.now()
				return true
			})
		case a.Status() == iso.MandateConfirmed:
			err = s.confirm(ctx, r.ID, mndt, a)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) confirm(ctx context.Context, id string, mndt iso.Mandate, a iso.MandateAcceptance) error {
	reason, refusal := "", "AP07"
	before, err := s.store.Recurrence(ctx, id)
	if err != nil {
		return err
	}
	if before.Journey != 0 && !(before.Status == Approved && before.ConfirmationID == mndt.MndtReqID) {
		if refusal, err = s.refusalOfQR(ctx, before, mndt, a); err != nil {
			return err
		}
	}
	r, err := s.store.UpdateRecurrence(ctx, id, func(r *Recurrence) bool {
		switch {
		case r.Status == Approved && r.ConfirmationID == mndt.MndtReqID:
			return false // the same confirmation again: answered the same way
		case (r.Status == Sent || r.Status == Received) && s.now().Before(r.ExpiresAt):
			r.Status, r.ConfirmationID, r.UpdatedAt = Approved, mndt.MndtReqID, s.now()
			if mndt.Dbtr.PstlAdr != nil {
				r.PayerCity = mndt.Dbtr.PstlAdr.TwnNm
			}
			return true
		case r.Status == Offered && refusal == "":
			r.Status, r.ConfirmationID, r.UpdatedAt = Approved, mndt.MndtReqID, s.now()
			r.PayerISPB, r.PayerTaxID = mndt.DbtrAgt.ISPB(), mndt.Dbtr.ID.TaxID()
			r.PayerAccount, r.PayerBranch = mndt.DbtrAcct.ID.Othr.Number, mndt.DbtrAcct.ID.Othr.Branch
			if mndt.Dbtr.PstlAdr != nil {
				r.PayerCity = mndt.Dbtr.PstlAdr.TwnNm
			}
			return true
		}
		reason = refusal
		if reason == "" {
			reason = "AP07"
		}
		return false
	})
	if err != nil {
		return err
	}
	now := iso.FormatTime(s.now())
	answer := mandateOf(r, s.dated("IS", r.Participant))
	answer.MndtRef = mndt.MndtReqID
	var report iso.MandateAcceptance
	if reason != "" {
		if r.Journey != 0 { // the payer of the recurrence is not the one refused: answer what came
			reqID := answer.MndtReqID
			answer = mndt
			answer.MndtReqID, answer.MndtRef = reqID, mndt.MndtReqID
		}
		report = iso.Refused(answer, reason)
	} else {
		answer.Dbtr.PstlAdr = mndt.Dbtr.PstlAdr
		journey := fmt.Sprintf("AUT%d", max(r.Journey, 1))
		authorized := a.SplmtryData.At(journey)
		if authorized == "" {
			authorized = now
		}
		report = iso.Accepted(answer, iso.NewSupplement(iso.MandateConfirmed, "CRTN", iso.FormatTime(r.CreatedAt), "UPDT", now, journey, authorized))
	}
	body, err := iso.NewPain012(r.Participant, pix.SPIISPB, msgID(r.Participant), now, r.Participant, report).Marshal()
	return s.send(ctx, r.Participant, body, err)
}

// onCancellation handles the payer's PSP cancelling an authorization (pain.011): the bank cancels the recurrence and
// confirms (CCLD), or answers MD01 when it does not know it.
func (s *Service) onCancellation(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain011(body)
	if err != nil {
		return err
	}
	for _, c := range m.Cancellations() {
		mndt := c.OrgnlMndt.OrgnlMndt
		cancelled := false
		r, err := s.store.UpdateRecurrence(ctx, mndt.MndtID, func(r *Recurrence) bool {
			if r.Participant != bank || r.Status == Cancelled || r.Status == Rejected {
				return false
			}
			r.Status, r.Reason, r.CancelledBy, r.UpdatedAt = Cancelled, c.CxlRsn.Rsn.Prtry, "PAYER", s.now()
			cancelled = true
			return true
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		now := iso.FormatTime(s.now())
		var report iso.MandateAcceptance
		if !cancelled {
			answer := mndt
			answer.MndtReqID, answer.MndtRef = s.dated("IS", bank), mndt.MndtReqID
			report = iso.Refused(answer, "MD01")
		} else {
			s.cancelInstructions(ctx, r.ID)
			answer := mandateOf(r, s.dated("IS", bank))
			answer.MndtRef = mndt.MndtReqID
			report = iso.Accepted(answer, iso.NewSupplement(iso.MandateCancelled, "CRTN", iso.FormatTime(r.CreatedAt), "UPDT", now))
		}
		body, err := iso.NewPain012(bank, pix.SPIISPB, msgID(bank), now, bank, report).Marshal()
		if err := s.send(ctx, bank, body, err); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) onInstructionStatus(ctx context.Context, body []byte) error {
	m, err := iso.ParsePain014(body)
	if err != nil {
		return err
	}
	for _, st := range m.Statuses() {
		_, err := s.store.UpdateInstruction(ctx, st.TxInfAndSts.OrgnlEndToEnd, func(in *Instruction) bool {
			if in.Status != InstructionSent {
				return false
			}
			in.Status, in.Reason, in.UpdatedAt = InstructionScheduled, st.Reason(), s.now()
			if in.Reason != "" {
				in.Status = InstructionRefused
			}
			return true
		})
		if errors.Is(err, ErrNotFound) {
			s.log.WarnContext(ctx, "pain.014 of an unknown instruction", "end_to_end_id", st.TxInfAndSts.OrgnlEndToEnd)
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// A simulated bank does not offer the Pix Automático to its customers as payers (AP15).
func (s *Service) refuseRequest(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain009(body)
	if err != nil {
		return err
	}
	for _, r := range m.Mandates() {
		answer := r.Mandate
		answer.MndtReqID, answer.MndtRef = s.dated("IS", bank), r.MndtReqID
		now := iso.FormatTime(s.now())
		body, err := iso.NewPain012(bank, pix.SPIISPB, msgID(bank), now, bank, iso.Refused(answer, "AP15")).Marshal()
		if err := s.send(ctx, bank, body, err); err != nil {
			return err
		}
	}
	return nil
}

// ...nor does it know any authorization of a payer (MIDI).
func (s *Service) refuseInstruction(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParsePain013(body)
	if err != nil {
		return err
	}
	for _, p := range m.Instructions() {
		now := iso.FormatTime(s.now())
		body, err := iso.NewPain014(bank, pix.SPIISPB, msgID(bank), now, iso.NewInstructionStatus(p, "MIDI", now)).Marshal()
		if err := s.send(ctx, bank, body, err); err != nil {
			return err
		}
	}
	return nil
}
