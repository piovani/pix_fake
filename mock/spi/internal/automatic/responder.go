package automatic

import (
	"context"
	"errors"

	"pixfake/mock/spi/internal/pix"
)

// Responder is how a simulated bank answers the payment of a charge of the Pix Automático: it checks the order against
// the instruction (pain.013) it pays, then leaves the account to Next. In this order:
//
//	no instruction with that EndToEndId, the recurrence not approved, or the instruction cancelled  -> UPAY
//	TxId, amount, payer or receiving account differ from the instruction                            -> INDT
//	anything else                                                                                   -> Next
type Responder struct {
	Automatic *Service
	Next      pix.Responder
}

func (r Responder) Decide(ctx context.Context, p pix.Payment) pix.Decision {
	s := r.Automatic
	if p.Kind != pix.KindPayment || p.Initiation != "AUTO" || !s.participants.Simulated(p.PayeeISPB) {
		return r.Next.Decide(ctx, p)
	}
	in, err := s.store.Instruction(ctx, p.EndToEndID)
	if errors.Is(err, ErrNotFound) || (err == nil && in.Participant != p.PayeeISPB) {
		return reject("UPAY", "no instruction of a recurrence with this EndToEndId")
	}
	if err != nil {
		return reject("ED05", "could not read the instruction")
	}
	rec, err := s.store.Recurrence(ctx, in.MandateID)
	switch {
	case err != nil:
		return reject("ED05", "could not read the recurrence")
	case rec.Status != Approved || in.Status == InstructionCancelled || in.Status == InstructionRefused:
		return reject("UPAY", "the recurrence is not active or the instruction was cancelled")
	case p.TxID != in.TxID || p.AmountCents != in.AmountCents:
		return reject("INDT", "txid or amount differs from the instruction")
	case p.PayerISPB != rec.PayerISPB || p.PayerTaxID != rec.PayerTaxID:
		return reject("INDT", "payer differs from the recurrence")
	case p.PayeeAccount != rec.Account || p.PayeeTaxID != rec.CreditorTaxID:
		return reject("INDT", "receiving account differs from the recurrence")
	}
	return r.Next.Decide(ctx, p)
}

func reject(code, detail string) pix.Decision { return pix.Decision{ReasonCode: code, Detail: detail} }

// OnSettled marks paid the instruction, or the charge of a simulated payer, a settled payment of the Pix Automático
// paid. Meant for pix.Processor.OnSettled.
func (s *Service) OnSettled(ctx context.Context, p pix.Payment) error {
	if err := s.payerSettled(ctx, p, ChargePaid, ""); err != nil {
		return err
	}
	if p.Kind != pix.KindPayment || p.Initiation != "AUTO" || !s.participants.Simulated(p.PayeeISPB) {
		return nil
	}
	_, err := s.store.UpdateInstruction(ctx, p.EndToEndID, func(in *Instruction) bool {
		if in.Status == InstructionPaid {
			return false
		}
		in.Status, in.UpdatedAt = InstructionPaid, s.now()
		return true
	})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
