package charge

import (
	"context"
	"errors"

	"pixfake/mock/spi/internal/pix"
)

// Responder is how a simulated bank answers the payment of one of its dynamic QR codes: it checks the charge, then
// leaves the account to Next. A charge that passes is held for the payment until it settles (Service.OnSettled concludes
// it) or is rejected (Service.OnRejected releases it), so two payments in flight cannot both pay it. In this order:
//
//	charge unknown, removed, expired (a cobv: past its last day), or of another key or account  -> BE17
//	charge already concluded, or held by another payment in flight                             -> DUPL
//	fixed amount (a cobv: valor.final of the day) differs from the payment                      -> INDT
//	a saque or troco paid otherwise (purpose, agent, facilitator, purchase, cash), or the reverse -> INDT
//	anything else                                                    -> Next
type Responder struct {
	Charges *Service
	Next    pix.Responder
}

func (r Responder) Decide(ctx context.Context, p pix.Payment) pix.Decision {
	s := r.Charges
	if p.Kind != pix.KindPayment || p.Initiation != "QRDN" || !s.participants.Simulated(p.PayeeISPB) {
		return r.Next.Decide(ctx, p)
	}
	c, err := s.store.Charge(ctx, p.PayeeISPB, p.TxID)
	switch {
	case errors.Is(err, ErrNotFound):
		return reject("BE17", "no charge with this txid")
	case err != nil:
		return reject("ED05", "could not read the charge")
	case c.Status == Removed:
		return reject("BE17", "charge removed by the receiver")
	case c.Status == Concluded:
		return reject("DUPL", "charge already paid")
	case !s.payable(c):
		return reject("BE17", "charge expired")
	case c.Key != p.PayeeKey:
		return reject("BE17", "key differs from the charge")
	case c.Account != p.PayeeAccount:
		return reject("BE17", "account differs from the charge")
	case c.Due() && p.AmountCents != c.DueAmount(Today(s.now())).Final:
		return reject("INDT", "amount differs from the final amount of the charge today")
	case withdrawalMismatch(c, p) != "":
		return reject("INDT", withdrawalMismatch(c, p))
	case !c.Due() && !c.Editable && !c.Withdrawal.Present() && p.AmountCents != c.AmountCents:
		return reject("INDT", "amount differs from the charge")
	}
	held, err := s.store.ReserveCharge(ctx, p.PayeeISPB, p.TxID, p.EndToEndID)
	switch {
	case err != nil:
		return reject("ED05", "could not hold the charge")
	case !held:
		if c, err := s.store.Charge(ctx, p.PayeeISPB, p.TxID); err == nil && c.Status == Removed {
			return reject("BE17", "charge removed by the receiver")
		}
		return reject("DUPL", "charge already paid or being paid")
	}
	return r.Next.Decide(ctx, p)
}

func reject(code, detail string) pix.Decision { return pix.Decision{ReasonCode: code, Detail: detail} }
