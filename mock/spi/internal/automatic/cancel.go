package automatic

import (
	"context"
	"errors"
	"fmt"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/pix"
)

// The simulated bank cancelling one charge, and answering the payer's PSP that does (Manual de Fluxos 5.2.3 and 5.2.4).

// Status of the cancellation of an instruction.
const (
	CancellationPending  = "PENDING" // the bank asked, no camt.029 yet
	CancellationAccepted = "ACCEPTED"
	CancellationRejected = "REJECTED"
)

var cancellationReasons = map[string]bool{"SLCR": true, "ACCT": true, "BLCK": true, "OTHR": true}

// CancelInstruction has the bank ask the payer's PSP to cancel a charge (camt.055); the charge is cancelled when it
// accepts. The deadline (22:00 of the day before the due date) is the payer's PSP's to enforce. Asking again while
// there is no answer sends the same request.
func (s *Service) CancelInstruction(ctx context.Context, endToEndID, reason string) (Instruction, error) {
	if reason == "" {
		reason = "SLCR"
	}
	if !cancellationReasons[reason] {
		return Instruction{}, fmt.Errorf("%w: reason is SLCR, ACCT, BLCK or OTHR", ErrInvalid)
	}
	asked := false
	in, err := s.store.UpdateInstruction(ctx, endToEndID, func(in *Instruction) bool {
		if in.Status != InstructionSent && in.Status != InstructionScheduled {
			return false
		}
		asked = true
		if in.CancellationStatus == CancellationPending {
			return false
		}
		in.CancellationID = s.dated("CA", in.Participant)
		in.CancellationBy, in.CancellationReason, in.CancellationStatus = "RECEIVER", reason, CancellationPending
		in.CancellationRejection, in.UpdatedAt = "", s.now()
		return true
	})
	if err != nil {
		return Instruction{}, err
	}
	if !asked {
		return in, fmt.Errorf("%w: the instruction is %s", ErrConflict, in.Status)
	}
	r, err := s.store.Recurrence(ctx, in.MandateID)
	if err != nil {
		return in, err
	}
	now := iso.FormatTime(s.now())
	c := iso.NewPaymentCancellation(in.CancellationID, in.TxID, in.EndToEndID, r.CreditorTaxID, in.CancellationReason,
		iso.RequestedByReceiverPSP, now)
	body, err := iso.NewCamt055(r.Participant, pix.SPIISPB, msgID(r.Participant), now, r.Participant, r.PayerISPB, c).Marshal()
	return in, s.send(ctx, r.Participant, body, err)
}

// onPaymentCancellation answers a camt.055 the bank got: the payer's PSP informing it cancelled a charge, or the
// receiver's asking the bank, as the payer's, to cancel one.
func (s *Service) onPaymentCancellation(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParseCamt055(body)
	if err != nil {
		return err
	}
	c, from := m.Cancellation(), m.Assignment().From()
	rejection := "FF08"
	if c.Type() == iso.CancelledByPayerPSP {
		in, err := s.store.Instruction(ctx, c.TxInf.OrgnlEndToEnd)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return err
		case in.Participant == bank:
			if rejection, err = s.payerCancelled(ctx, from, in, c); err != nil {
				return err
			}
		}
	} else if rejection, err = s.receiverCancels(ctx, bank, from, c); err != nil {
		return err
	}
	now := iso.FormatTime(s.now())
	answer, err := iso.NewCamt029(bank, pix.SPIISPB, msgID(bank), now, bank, from, iso.NewCancellationStatus(c, rejection)).Marshal()
	return s.send(ctx, bank, answer, err)
}

// receiverCancels drops a scheduled charge of a customer of the bank, up to 22:00 of the day before its date, or returns
// the code that rejects it.
func (s *Service) receiverCancels(ctx context.Context, bank, from string, c iso.PaymentCancellation) (string, error) {
	ch, err := s.store.PayerCharge(ctx, c.TxInf.OrgnlEndToEnd)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && ch.Participant != bank):
		return "FF08", nil
	case err != nil:
		return "", err
	case ch.ReceiverISPB != from:
		return "CRNC", nil
	case ch.TxID != c.OrgnlPmtInfID:
		return "CH16", nil
	}
	date, err := time.ParseInLocation(time.DateOnly, ch.Date, s.loc)
	if err != nil {
		return "", err
	}
	late := s.now().After(date.Add(-2 * time.Hour))
	rejection := ""
	_, err = s.store.UpdatePayerCharge(ctx, ch.EndToEndID, func(ch *Charge) bool {
		switch {
		case ch.Status == ChargeSent || ch.Status == ChargePaid:
			rejection = "PRJL"
		case ch.Status != ChargeScheduled: // nothing left to debit
		case late:
			rejection = "FBRD"
		default:
			ch.Status, ch.Reason, ch.UpdatedAt = ChargeCancelled, c.CxlRsnInf.Rsn.Prtry, s.now()
			return true
		}
		return false
	})
	return rejection, err
}

func (s *Service) payerCancelled(ctx context.Context, from string, in Instruction, c iso.PaymentCancellation) (string, error) {
	r, err := s.store.Recurrence(ctx, in.MandateID)
	if err != nil {
		return "", err
	}
	switch {
	case r.PayerISPB != from:
		return "DENC", nil
	case c.OrgnlPmtInfID != in.TxID:
		return "CH16", nil
	}
	rejection := ""
	_, err = s.store.UpdateInstruction(ctx, in.EndToEndID, func(in *Instruction) bool {
		if in.Status == InstructionPaid {
			rejection = "PRJL"
			return false
		}
		if in.CancellationID == c.PmtCxlID {
			return false
		}
		in.Status, in.UpdatedAt = InstructionCancelled, s.now()
		in.CancellationID, in.CancellationBy, in.CancellationReason = c.PmtCxlID, "PAYER", c.CxlRsnInf.Rsn.Prtry
		in.CancellationStatus, in.CancellationRejection = CancellationAccepted, ""
		return true
	})
	return rejection, err
}

// onCancellationStatus reads the camt.029 that answers a CancelInstruction.
func (s *Service) onCancellationStatus(ctx context.Context, bank string, body []byte) error {
	m, err := iso.ParseCamt029(body)
	if err != nil {
		return err
	}
	st := m.Status()
	_, err = s.store.UpdateInstruction(ctx, st.TxInfAndSts.OrgnlEndToEnd, func(in *Instruction) bool {
		if in.Participant != bank || in.CancellationID != st.OrgnlPmtInfCxlID || in.CancellationStatus != CancellationPending {
			return false
		}
		in.CancellationStatus, in.CancellationRejection, in.UpdatedAt = CancellationAccepted, st.Rejection(), s.now()
		if in.CancellationRejection != "" {
			in.CancellationStatus = CancellationRejected
		} else if in.Status != InstructionPaid {
			in.Status = InstructionCancelled
		}
		return true
	})
	if errors.Is(err, ErrNotFound) {
		s.log.WarnContext(ctx, "camt.029 of an unknown instruction", "end_to_end_id", st.TxInfAndSts.OrgnlEndToEnd)
		return nil
	}
	return err
}
