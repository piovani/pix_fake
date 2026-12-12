package automatic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/schedule"
)

// OnRequest handles a pain.009: the wallet stores the request for its customer and acknowledges it (pain.012 PDNG), or
// refuses it when the account cannot take it. The same request again gets the same answer.
func (s *Service) OnRequest(ctx context.Context, r pix.Mandate) error {
	if r.PayerISPB != s.ispb {
		slog.WarnContext(ctx, "skip pain.009 of another payer's PSP", "mandate", r.ID, "ispb", r.PayerISPB)
		return nil
	}
	if existing, found, err := s.store.Mandate(ctx, r.ID); err != nil {
		return err
	} else if found {
		if existing.RequestID != r.RequestID || existing.Status != Pending {
			return s.refuseRequest(ctx, r, "AM05")
		}
		return s.acknowledge(ctx, existing)
	}
	acct, reason, err := s.payerAccount(ctx, r.PayerBranch, r.PayerAccount, r.PayerTaxID)
	if err != nil {
		return err
	}
	switch {
	case reason != "":
	case !frequencies[r.Frequency] || r.ID == "" || r.CreditorTaxID == "" || r.CreditorISPB == "":
		reason = "CH16"
	case r.AmountCents > 0 && r.FloorCents > 0:
		reason = "CH16"
	}
	if reason != "" {
		return s.refuseRequest(ctx, r, reason)
	}
	now := s.now()
	expires := r.At("EXPR")
	m, created, err := s.store.CreateMandate(ctx, Mandate{
		ID: r.ID, AccountID: acct.ID, RequestID: r.RequestID, Status: Pending, CreditorName: r.CreditorName,
		CreditorTaxID: r.CreditorTaxID, CreditorISPB: r.CreditorISPB, PayerTaxID: r.PayerTaxID, PayerBranch: acct.Branch,
		PayerAccount: acct.Number, Frequency: r.Frequency, FirstDate: r.FirstDate, FinalDate: r.FinalDate,
		AmountCents: r.AmountCents, FloorCents: r.FloorCents, Contract: r.Contract, Description: r.Description,
		Retries: r.Retries(), ExpiresAt: expires, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return err
	}
	if !created && m.RequestID != r.RequestID {
		return s.refuseRequest(ctx, r, "AM05")
	}
	return s.acknowledge(ctx, m)
}

var frequencies = map[string]bool{"WEEK": true, "MNTH": true, "QURT": true, "MIAN": true, "YEAR": true}

// payerAccount finds the customer's account, or the reason (pain.012) it cannot be charged.
func (s *Service) payerAccount(ctx context.Context, branch, number, taxID string) (ledger.Account, string, error) {
	acct, err := s.accounts.AccountByNumber(ctx, branch, number)
	switch {
	case errors.Is(err, ledger.ErrAccountNotFound):
		return acct, "AC01", nil
	case err != nil:
		return acct, "", err
	case acct.Status == ledger.Closed:
		return acct, "AC04", nil
	case acct.Status == ledger.Blocked:
		return acct, "AC06", nil
	case acct.Type == string(pix.AccountSalary):
		return acct, "SA01", nil
	case acct.TaxID != taxID:
		return acct, "AP02", nil
	}
	return acct, "", nil
}

func (s *Service) mandateOf(m Mandate, requestID, ref string, events ...pix.MandateEvent) pix.Mandate {
	return pix.Mandate{
		ID: m.ID, RequestID: requestID, Ref: ref, Frequency: m.Frequency, FirstDate: m.FirstDate, FinalDate: m.FinalDate,
		AmountCents: m.AmountCents, CreditorName: m.CreditorName, CreditorTaxID: m.CreditorTaxID, CreditorISPB: m.CreditorISPB,
		PayerTaxID: m.PayerTaxID, PayerISPB: s.ispb, PayerBranch: m.PayerBranch, PayerAccount: m.PayerAccount,
		Contract: m.Contract, Description: m.Description, DebtorName: m.DebtorName, DebtorTaxID: m.DebtorTaxID,
		Events: events,
	}
}

// created is the CRTN of a recurrence: the receiver's, when a QR code told it.
func (m Mandate) created() pix.MandateEvent {
	at := m.RecCreatedAt
	if at.IsZero() {
		at = m.CreatedAt
	}
	return pix.MandateEvent{Type: "CRTN", At: at}
}

func (s *Service) acknowledge(ctx context.Context, m Mandate) error {
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	ack := s.mandateOf(m, reqID, m.RequestID, pix.MandateEvent{Type: "CRTN", At: m.CreatedAt}, pix.MandateEvent{Type: "UPDT", At: now})
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Accepted: true, Status: pix.MandatePending, Mandate: ack}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

func (s *Service) refuseRequest(ctx context.Context, r pix.Mandate, reason string) error {
	slog.InfoContext(ctx, "refuse pain.009", "mandate", r.ID, "reason", reason)
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	answer := r
	answer.RequestID, answer.Ref, answer.FloorCents, answer.Events = reqID, r.RequestID, 0, nil
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Reason: reason, Mandate: answer}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

// Get returns an authorization of the account.
func (s *Service) Get(ctx context.Context, accountID, id string) (Mandate, error) {
	m, found, err := s.store.Mandate(ctx, id)
	if err != nil {
		return Mandate{}, err
	}
	if !found || m.AccountID != accountID {
		return Mandate{}, ErrNotFound
	}
	return s.view(m), nil
}

// List returns the authorizations of the account, requests included, newest first.
func (s *Service) List(ctx context.Context, accountID string) ([]Mandate, error) {
	if accountID == "" {
		return nil, fmt.Errorf("%w: account required", ErrInvalid)
	}
	list, err := s.store.Mandates(ctx, accountID)
	for i := range list {
		list[i] = s.view(list[i])
	}
	return list, err
}

// Instructions returns the charges of an authorization of the account.
func (s *Service) Instructions(ctx context.Context, accountID, id string) ([]Instruction, error) {
	if _, err := s.Get(ctx, accountID, id); err != nil {
		return nil, err
	}
	return s.store.Instructions(ctx, id)
}

// Accept has the customer authorize a pending request, with an optional maximum for each charge (not with a fixed
// amount, and at least the receiver's floor). The wallet confirms it to the receiver's PSP (pain.012 CFDB) and opens the
// series its charges are scheduled in.
func (s *Service) Accept(ctx context.Context, accountID, id string, maxCents int64) (Mandate, error) {
	m, err := s.Get(ctx, accountID, id)
	if err != nil {
		return Mandate{}, err
	}
	switch {
	case m.Status == Expired:
		return m, ErrExpired
	case m.Status == Active && m.MaxCents == maxCents:
		return m, s.confirm(ctx, m) // repeated: confirmed again, the receiver answers the same
	case m.Status != Pending:
		return m, ErrStatus
	case maxCents < 0 || (maxCents > 0 && m.AmountCents > 0):
		return m, fmt.Errorf("%w: a maximum only for a recurrence of varying amount", ErrInvalid)
	case maxCents > 0 && maxCents < m.FloorCents:
		return m, fmt.Errorf("%w: the maximum must be at least %d cents, the receiver's floor", ErrInvalid, m.FloorCents)
	}
	if _, reason, err := s.payerAccount(ctx, m.PayerBranch, m.PayerAccount, m.PayerTaxID); err != nil {
		return m, err
	} else if reason != "" {
		return m, fmt.Errorf("%w: the account cannot be charged (%s)", ErrInvalid, reason)
	}
	series, err := s.schedules.CreateSeries(ctx, schedule.SeriesInput{AccountID: accountID, Kind: Kind, Reference: m.ID})
	if err != nil {
		return m, err
	}
	confirmation, err := pix.NewMandateID("IS", s.ispb, s.now())
	if err != nil {
		return m, err
	}
	changed := false
	m, err = s.store.UpdateMandate(ctx, id, func(m *Mandate) bool {
		if m.Status != Pending {
			return false
		}
		m.Status, m.MaxCents, m.ScheduleID, m.ConfirmationID, m.UpdatedAt = Active, maxCents, series.ID, confirmation, s.now()
		m.Journey, m.AuthorizedAt = 1, m.UpdatedAt
		changed = true
		return true
	})
	if err != nil {
		return Mandate{}, err
	}
	if !changed {
		if _, err := s.schedules.Cancel(ctx, series.ID); err != nil {
			slog.WarnContext(ctx, "cancel series of a request taken meanwhile", "schedule", series.ID, "err", err)
		}
		return s.view(m), ErrStatus
	}
	return m, s.confirm(ctx, m)
}

func (s *Service) confirm(ctx context.Context, m Mandate) error {
	now := s.now()
	authorized := m.AuthorizedAt
	if authorized.IsZero() {
		authorized = m.UpdatedAt
	}
	c := s.mandateOf(m, m.ConfirmationID, "", m.created(), pix.MandateEvent{Type: "UPDT", At: m.UpdatedAt},
		pix.MandateEvent{Type: fmt.Sprintf("AUT%d", max(m.Journey, 1)), At: authorized})
	c.PayerCity = s.city
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: c}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

// Reject has the customer refuse a pending request: AP13 when the customer does not know the receiver, AP14 otherwise.
func (s *Service) Reject(ctx context.Context, accountID, id string, unknownReceiver bool) (Mandate, error) {
	m, err := s.Get(ctx, accountID, id)
	if err != nil {
		return Mandate{}, err
	}
	reason := "AP14"
	if unknownReceiver {
		reason = "AP13"
	}
	switch {
	case m.Status == Rejected && m.Reason == reason:
	case m.Status == Expired:
		return m, ErrExpired
	case m.Status != Pending:
		return m, ErrStatus
	default:
		changed := false
		m, err = s.store.UpdateMandate(ctx, id, func(m *Mandate) bool {
			if m.Status != Pending {
				return false
			}
			m.Status, m.Reason, m.CancelledBy, m.UpdatedAt = Rejected, reason, "PAYER", s.now()
			changed = true
			return true
		})
		if err != nil {
			return Mandate{}, err
		}
		if !changed {
			return s.view(m), ErrStatus
		}
	}
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return m, err
	}
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Reason: reason, Mandate: s.mandateOf(m, reqID, m.RequestID)}, now)
	return m, s.send(ctx, pix.KindPain012, body, err)
}

// Cancel has the customer cancel an authorization (pain.011 SLDB): the charges not yet paid are dropped.
func (s *Service) Cancel(ctx context.Context, accountID, id string) (Mandate, error) {
	m, err := s.Get(ctx, accountID, id)
	if err != nil {
		return Mandate{}, err
	}
	if !(m.Status == Active || (m.Status == Cancelled && m.CancelledBy == "PAYER")) {
		return m, ErrStatus
	}
	m, err = s.cancel(ctx, id, "SLDB", "PAYER")
	if err != nil {
		return m, err
	}
	now := s.now()
	reqID, err := pix.NewMandateID("IC", s.ispb, now)
	if err != nil {
		return m, err
	}
	c := s.mandateOf(m, reqID, "", m.created(), pix.MandateEvent{Type: "CLTN", At: m.UpdatedAt})
	_, body, err := pix.NewPain011(s.ispb, pix.MandateCancellation{Originator: m.PayerTaxID, Reason: "SLDB", Mandate: c}, now)
	return m, s.send(ctx, pix.KindPain011, body, err)
}

// cancel ends an active or pending authorization and drops its charges not yet paid; one already cancelled is returned.
func (s *Service) cancel(ctx context.Context, id, reason, by string) (Mandate, error) {
	m, err := s.store.UpdateMandate(ctx, id, func(m *Mandate) bool {
		if m.Status != Active && m.Status != Pending {
			return false
		}
		m.Status, m.Reason, m.CancelledBy, m.UpdatedAt = Cancelled, reason, by, s.now()
		return true
	})
	if err != nil || m.Status != Cancelled {
		return m, err
	}
	if m.ScheduleID != "" {
		if _, err := s.schedules.Cancel(ctx, m.ScheduleID); err != nil && !errors.Is(err, schedule.ErrNotFound) {
			return m, err
		}
	}
	list, err := s.store.Instructions(ctx, id)
	if err != nil {
		return m, err
	}
	for _, in := range list {
		if in.Status != Scheduled || in.PaymentID != "" {
			continue // a payment already made is followed to its end
		}
		if _, asked, err := s.payerCancellation(ctx, in.EndToEndID); err != nil {
			return m, err
		} else if !asked {
			if _, err := s.newPayerCancellation(ctx, m, in, CancelMandateEnded); err != nil {
				return m, err
			}
		}
		if _, err := s.drop(ctx, in.EndToEndID, ReasonMandateCancelled); err != nil {
			return m, err
		}
	}
	return m, s.informMandateEnded(ctx, list)
}

// OnCancellation handles the receiver's PSP cancelling an authorization or a pending request (pain.011): the wallet
// cancels it and confirms (pain.012 CCLD), or answers MD01 (no such authorization) or AP09 (no such request).
func (s *Service) OnCancellation(ctx context.Context, c pix.MandateCancellation) error {
	r := c.Mandate
	if r.PayerISPB != s.ispb {
		return nil
	}
	m, found, err := s.store.Mandate(ctx, r.ID)
	if err != nil {
		return err
	}
	reason := ""
	switch {
	case !found && c.Reason == "ERSL" || !found && c.Reason == "NRES" || !found && c.Reason == "PCFD":
		reason = "AP09"
	case !found:
		reason = "MD01"
	case m.CreditorISPB != r.CreditorISPB:
		reason = "AP12"
	case m.Status == Rejected || (m.Status == Cancelled && m.CancelledBy == "PAYER"):
		reason = "MD01"
	case s.view(m).Status == Expired:
		reason = "MD20"
	}
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	if reason != "" {
		answer := r
		answer.RequestID, answer.Ref, answer.Events = reqID, r.RequestID, nil
		_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Reason: reason, Mandate: answer}, now)
		return s.send(ctx, pix.KindPain012, body, err)
	}
	if m, err = s.cancel(ctx, m.ID, c.Reason, "RECEIVER"); err != nil {
		return err
	}
	answer := s.mandateOf(m, reqID, r.RequestID, m.created(), pix.MandateEvent{Type: "UPDT", At: now})
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Accepted: true, Status: pix.MandateCancelled, Mandate: answer}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

// OnReport handles the receiver's PSP answering the wallet: its confirmation of the customer's (CFDB), a refusal of it
// (AP07: the request had expired or been cancelled), or the answer to the customer's cancellation.
func (s *Service) OnReport(ctx context.Context, r pix.MandateReport) error {
	if r.Mandate.PayerISPB != s.ispb {
		return nil
	}
	m, found, err := s.store.Mandate(ctx, r.Mandate.ID)
	if err != nil || !found {
		if !found {
			slog.WarnContext(ctx, "pain.012 of an unknown authorization", "mandate", r.Mandate.ID)
		}
		return err
	}
	switch {
	case r.Mandate.Ref != "" && r.Mandate.Ref == m.ConfirmationID && r.Accepted:
		_, err = s.store.UpdateMandate(ctx, m.ID, func(m *Mandate) bool {
			if !m.ConfirmedAt.IsZero() {
				return false
			}
			m.ConfirmedAt = s.now()
			return true
		})
	case r.Mandate.Ref != "" && r.Mandate.Ref == m.ConfirmationID:
		slog.WarnContext(ctx, "receiver refused the confirmation", "mandate", m.ID, "reason", r.Reason)
		if m, err = s.cancel(ctx, m.ID, r.Reason, "RECEIVER"); err == nil && m.Status == Cancelled {
			_, err = s.store.UpdateMandate(ctx, m.ID, func(m *Mandate) bool {
				m.Status = Rejected
				return true
			})
		}
	case r.Status == pix.MandateCancelled:
		slog.InfoContext(ctx, "receiver confirmed the cancellation", "mandate", m.ID)
	case !r.Accepted:
		slog.WarnContext(ctx, "receiver refused a message of the wallet", "mandate", m.ID, "reason", r.Reason, "ref", r.Mandate.Ref)
	}
	return err
}

// OnInstruction handles a charge (pain.013): checked against the authorization, it is scheduled for its date (pain.014
// ACSP) or refused (pain.014 RJCT). The same charge again gets the same answer.
func (s *Service) OnInstruction(ctx context.Context, p pix.Instruction) error {
	if p.PayerISPB != s.ispb {
		return nil
	}
	in, found, err := s.store.Instruction(ctx, p.EndToEndID)
	if err != nil {
		return err
	}
	if !found {
		date, _ := time.Parse(time.DateOnly, p.Date)
		in = Instruction{
			EndToEndID: p.EndToEndID, MandateID: p.MandateID, TxID: p.TxID, Date: date, AmountCents: p.AmountCents,
			Purpose: p.Purpose, Message: p.Message, Receiver: p.Receiver, Status: Scheduled, ReceivedAt: s.now(), UpdatedAt: s.now(),
		}
		m, found, err := s.store.Mandate(ctx, p.MandateID)
		if err != nil {
			return err
		}
		if found {
			in.AccountID = m.AccountID
		}
		reason, err := s.check(ctx, p, m, found)
		if err != nil {
			return err
		}
		if reason != "" {
			in.Status, in.Reason = Refused, reason
		}
		if in.AccountID == "" { // unknown authorization: nothing to store it under
			return s.answer(ctx, p, in)
		}
		if in, _, err = s.store.CreateInstruction(ctx, in); err != nil {
			return err
		}
	}
	if in.Status == Scheduled && in.OccurrenceID == "" {
		if in, err = s.schedule(ctx, in); err != nil {
			return err
		}
	}
	return s.answer(ctx, p, in)
}

func (s *Service) schedule(ctx context.Context, in Instruction) (Instruction, error) {
	m, _, err := s.store.Mandate(ctx, in.MandateID)
	if err != nil {
		return in, err
	}
	o, err := s.schedules.AddOccurrence(ctx, schedule.OccurrenceInput{
		ScheduleID: m.ScheduleID, Date: in.Date, AmountCents: in.AmountCents, ExternalID: in.EndToEndID,
	})
	if errors.Is(err, schedule.ErrCancelled) || errors.Is(err, schedule.ErrNotFound) {
		return s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
			i.Status, i.Reason, i.UpdatedAt = Refused, "MSUC", s.now()
			return true
		})
	}
	if err != nil {
		return in, err
	}
	return s.store.UpdateInstruction(ctx, in.EndToEndID, func(i *Instruction) bool {
		i.OccurrenceID, i.UpdatedAt = o.ID, s.now()
		return true
	})
}

func (s *Service) answer(ctx context.Context, p pix.Instruction, in Instruction) error {
	reason := in.Reason
	if in.Status != Refused {
		reason = ""
	}
	_, body, err := pix.NewPain014(s.ispb, pix.InstructionStatus{
		TxID: p.TxID, EndToEndID: p.EndToEndID, Reason: reason, DecidedAt: in.ReceivedAt, ReceiverISPB: p.Receiver.ISPB,
		ReceiverTaxID: p.Receiver.TaxID,
	}, s.now())
	return s.send(ctx, pix.KindPain014, body, err)
}

// Days a charge may come before its date (FCD1, FCD2), and after it for a new try (DTNT, QUNT).
const (
	maxDaysAhead  = 10
	minDaysAhead  = 2
	retryDays     = 7
	maxNewRetries = 3
)

// check gives the pain.014 code that refuses p, or "" to schedule it.
func (s *Service) check(ctx context.Context, p pix.Instruction, m Mandate, found bool) (string, error) {
	if !found || m.CreditorISPB != p.Receiver.ISPB {
		return "MIDI", nil
	}
	if m.Status != Active {
		return "MSUC", nil
	}
	switch {
	case p.PayerTaxID != m.PayerTaxID:
		return "DENC", nil
	case p.Receiver.TaxID != m.CreditorTaxID:
		return "CRNC", nil
	}
	acct, err := s.accounts.Account(ctx, m.AccountID)
	if err != nil {
		return "", err
	}
	switch {
	case acct.Status == ledger.Closed:
		return "AC05", nil
	case acct.Status == ledger.Blocked:
		return "AC06", nil
	case m.AmountCents > 0 && p.AmountCents != m.AmountCents:
		return "AM09", nil
	case m.MaxCents > 0 && p.AmountCents > m.MaxCents:
		return "AM02", nil
	}
	date, err := time.Parse(time.DateOnly, p.Date)
	if err != nil || p.Date < m.FirstDate || (m.FinalDate != "" && p.Date > m.FinalDate) {
		return "DTED", nil
	}
	days := int(date.Sub(s.today()).Hours() / 24)
	if p.Purpose == pix.PurposeSchedule {
		switch {
		case days > maxDaysAhead:
			return "FCD1", nil
		case days < minDaysAhead && !(s.allowToday && days >= 0):
			return "FCD2", nil
		}
		return "", nil
	}
	if p.Purpose != pix.PurposeRetry && p.Purpose != pix.PurposeResend {
		return "GRER", nil
	}
	if p.Purpose == pix.PurposeRetry && !m.Retries {
		return "IRNT", nil
	}
	list, err := s.store.Instructions(ctx, m.ID)
	if err != nil {
		return "", err
	}
	var first *Instruction
	tries := 0
	for i := range list {
		in := list[i]
		if in.TxID != p.TxID || in.Status == Refused { // a refused instruction was never a charge
			continue
		}
		switch in.Status {
		case Paid:
			return "NIPA", nil
		case Scheduled:
			return "NIEC", nil
		case Dropped:
			c, asked, err := s.payerCancellation(ctx, in.EndToEndID)
			if err != nil {
				return "", err
			}
			if asked && c.Reason == CancelByPayerRequest {
				return "NITX", nil // no code says "cancelled by the payer": the charge takes no new tries
			}
		}
		if in.Purpose == pix.PurposeSchedule && first == nil {
			first = &list[i]
		}
		if in.Purpose == pix.PurposeRetry {
			tries++
		}
	}
	switch {
	case first == nil:
		return "NITX", nil
	case p.Purpose == pix.PurposeResend:
		return "", nil
	case date.Sub(first.Date) > retryDays*24*time.Hour || days < 0:
		return "DTNT", nil
	case tries >= maxNewRetries:
		return "QUNT", nil
	}
	return "", nil
}
