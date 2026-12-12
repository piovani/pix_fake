package automatic

import (
	"context"
	"log/slog"

	"pixfake/wallet/internal/pix"
)

// The codes the payer's PSP refuses a request with that are the payer's own decision: the recurrence ends REJEITADA.
// Any other (an account it cannot charge, AM05...) ends only the request, and another may be sent.
var payerRefusals = map[string]bool{"AP13": true, "AP14": true, "AP15": true}

// OnReport handles a pain.012 of the payer's PSP about a recurrence of the wallet: the acknowledgement of a request
// (PDNG), the payer's confirmation (CFDB), which the wallet confirms back, a refusal, or the answer to a cancellation.
func (s *Receiver) OnReport(ctx context.Context, r pix.MandateReport) error {
	rec, found, err := s.store.Recurrence(ctx, r.Mandate.ID)
	if err != nil {
		return err
	}
	if !found {
		slog.WarnContext(ctx, "pain.012 of an unknown recurrence", "recurrence", r.Mandate.ID)
		return nil
	}
	switch {
	case r.Accepted && r.Status == pix.MandatePending:
		return s.received(ctx, r.Mandate.Ref)
	case r.Accepted && r.Status == pix.MandateConfirmed:
		return s.confirmed(ctx, rec, r.Mandate)
	case r.Accepted && r.Status == pix.MandateCancelled:
		slog.InfoContext(ctx, "the payer's PSP confirmed the cancellation", "recurrence", rec.ID)
		return nil
	case !r.Accepted:
		req, found, err := s.store.Request(ctx, r.Mandate.Ref)
		if err != nil {
			return err
		}
		if !found || req.RecurrenceID != rec.ID {
			slog.WarnContext(ctx, "the payer's PSP refused a message of the wallet", "recurrence", rec.ID, "reason", r.Reason,
				"ref", r.Mandate.Ref)
			return nil
		}
		return s.refused(ctx, rec, req, r.Reason)
	}
	return nil
}

// received is a request acknowledged by the payer's PSP: it waits for its user.
func (s *Receiver) received(ctx context.Context, requestID string) error {
	_, found, err := s.store.Request(ctx, requestID)
	if err != nil || !found {
		return err
	}
	_, err = s.store.UpdateRequest(ctx, requestID, func(r *RecurrenceRequest) bool {
		if r.Status != ReqCreated && r.Status != ReqSent {
			return false
		}
		now := s.stamp()
		if r.Status == ReqCreated { // answered before the wallet recorded it as sent
			r.History = append(r.History, Update{ReqSent, now})
		}
		r.Status, r.UpdatedAt = ReqReceived, now
		r.History = append(r.History, Update{ReqReceived, now})
		return true
	})
	return err
}

// refused ends a request the payer's PSP refused; the payer's own refusal ends the recurrence too.
func (s *Receiver) refused(ctx context.Context, rec Recurrence, req RecurrenceRequest, reason string) error {
	if _, err := s.store.UpdateRequest(ctx, req.ID, func(r *RecurrenceRequest) bool {
		if !open(*r) {
			return false
		}
		r.Status, r.Reason, r.UpdatedAt = ReqRejected, reason, s.stamp()
		r.History = append(r.History, Update{ReqRejected, r.UpdatedAt})
		return true
	}); err != nil {
		return err
	}
	if !payerRefusals[reason] {
		return nil
	}
	_, err := s.store.UpdateRecurrence(ctx, rec.ID, func(r *Recurrence) bool {
		if r.Status != RecCreated {
			return false
		}
		r.PayerISPB, r.PayerTaxID, r.PayerBranch, r.PayerAccount = req.PayerISPB, req.PayerTaxID, req.PayerBranch, req.PayerAccount
		s.close(r, RecRejected, &Closing{Rejection: true, Code: reason, Detail: describe(reason)})
		return true
	})
	return err
}

// confirmed handles the payer's confirmation: a recurrence CRIADA with a request waiting is approved (Jornada 1), and
// one without is left to the journeys of a QR code; the wallet confirms back (CFDB) referring to the payer's, or refuses
// it with AP07. The same confirmation again is confirmed again.
func (s *Receiver) confirmed(ctx context.Context, rec Recurrence, m pix.Mandate) error {
	if rec.Status == RecApproved && rec.ConfirmationRef == m.RequestID {
		return s.confirmBack(ctx, rec, m)
	}
	var req RecurrenceRequest
	if rec.Status == RecCreated {
		list, err := s.store.Requests(ctx, rec.ID)
		if err != nil {
			return err
		}
		for _, r := range list {
			if v := s.viewRequest(r); open(v) && r.PayerISPB == m.PayerISPB {
				req = r
			}
		}
	}
	journey, txID := Journey1, ""
	if rec.Status == RecCreated && req.ID == "" && s.journeys != nil {
		var ok bool
		var err error
		if journey, txID, ok, err = s.journeys.Journey(ctx, rec, m); err != nil {
			return err
		} else if !ok {
			journey = ""
		}
	}
	if rec.Status != RecCreated || (req.ID == "" && (s.journeys == nil || journey == "")) {
		slog.WarnContext(ctx, "refuse a confirmation", "recurrence", rec.ID, "status", rec.Status)
		return s.refuseConfirmation(ctx, m, "AP07")
	}
	approved := false
	rec, err := s.store.UpdateRecurrence(ctx, rec.ID, func(r *Recurrence) bool {
		if r.Status != RecCreated {
			return false
		}
		r.PayerISPB, r.PayerTaxID, r.PayerBranch, r.PayerAccount = m.PayerISPB, m.PayerTaxID, m.PayerBranch, m.PayerAccount
		r.PayerCity, r.ConfirmationRef, r.Journey, r.JourneyTxID = m.PayerCity, m.RequestID, journey, txID
		r.Status, r.UpdatedAt = RecApproved, s.stamp()
		r.History = append(r.History, Update{RecApproved, r.UpdatedAt})
		approved = true
		return true
	})
	if err != nil {
		return err
	}
	if !approved {
		return s.refuseConfirmation(ctx, m, "AP07")
	}
	if req.ID != "" {
		if _, err := s.store.UpdateRequest(ctx, req.ID, func(r *RecurrenceRequest) bool {
			if !open(*r) {
				return false
			}
			r.Status, r.UpdatedAt = ReqAccepted, s.stamp()
			r.History = append(r.History, Update{ReqAccepted, r.UpdatedAt})
			return true
		}); err != nil {
			return err
		}
	}
	return s.confirmBack(ctx, rec, m)
}

// confirmBack is the wallet's own confirmation of the payer's (Manual de Fluxos 5.1.1, steps 9 to 12).
func (s *Receiver) confirmBack(ctx context.Context, rec Recurrence, m pix.Mandate) error {
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	authorized := m.At("AUT1")
	if authorized.IsZero() {
		authorized = rec.UpdatedAt
	}
	answer := s.mandateOf(rec, reqID, m.RequestID, pix.MandateEvent{Type: "CRTN", At: rec.CreatedAt},
		pix.MandateEvent{Type: "UPDT", At: now}, pix.MandateEvent{Type: "AUT1", At: authorized})
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Accepted: true, Status: pix.MandateConfirmed, Mandate: answer}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

func (s *Receiver) refuseConfirmation(ctx context.Context, m pix.Mandate, reason string) error {
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	answer := m
	answer.RequestID, answer.Ref, answer.Events, answer.FloorCents = reqID, m.RequestID, nil, 0
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Reason: reason, Mandate: answer}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

// OnCancellation handles the payer's PSP cancelling a recurrence (pain.011): an approved one is cancelled, with its
// charges not yet paid, and the wallet confirms (pain.012 CCLD); MD01 when it has no such recurrence active. The same
// cancellation again is confirmed again.
func (s *Receiver) OnCancellation(ctx context.Context, c pix.MandateCancellation) error {
	r := c.Mandate
	by := ByPayerPSP
	if c.Reason == "SLDB" {
		by = ByPayer
	}
	rec, found, err := s.store.Recurrence(ctx, r.ID)
	if err != nil {
		return err
	}
	again := found && rec.Status == RecCancelled && rec.Closing != nil && rec.Closing.By == by && rec.Closing.Code == c.Reason
	if !found || (rec.Status != RecApproved && !again) || rec.PayerISPB != r.PayerISPB {
		return s.refuseCancellation(ctx, r, "MD01")
	}
	if !again {
		changed := false
		if rec, err = s.store.UpdateRecurrence(ctx, rec.ID, func(x *Recurrence) bool {
			if x.Status != RecApproved {
				return false
			}
			s.close(x, RecCancelled, &Closing{By: by, Code: c.Reason, Detail: describe(c.Reason)})
			changed = true
			return true
		}); err != nil {
			return err
		}
		if !changed {
			return s.refuseCancellation(ctx, r, "MD01")
		}
	}
	if err := s.afterCancel(ctx, rec, c.Reason, by); err != nil {
		return err
	}
	now := s.now()
	reqID, err := pix.NewMandateID("IS", s.ispb, now)
	if err != nil {
		return err
	}
	answer := s.mandateOf(rec, reqID, r.RequestID, pix.MandateEvent{Type: "CRTN", At: rec.CreatedAt},
		pix.MandateEvent{Type: "UPDT", At: now})
	_, body, err := pix.NewPain012(s.ispb, pix.MandateReport{Accepted: true, Status: pix.MandateCancelled, Mandate: answer}, now)
	return s.send(ctx, pix.KindPain012, body, err)
}

func (s *Receiver) refuseCancellation(ctx context.Context, m pix.Mandate, reason string) error {
	slog.InfoContext(ctx, "refuse pain.011", "recurrence", m.ID, "reason", reason)
	return s.refuseConfirmation(ctx, m, reason)
}
