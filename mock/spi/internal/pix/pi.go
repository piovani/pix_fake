package pix

import (
	"context"
	"errors"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/spi"
)

// The PI accounts (Conta PI) of Resolução BCB 195: the SPI settles each order on its own, at once (real-time gross
// settlement, every hour of every day), blocking the funds when it accepts the order. An order the available balance
// does not cover is refused for good: there is no queue and no netting.

// DefaultPICents is the balance of a participant nobody set one for, large enough to never run out.
const DefaultPICents int64 = 10_000_000_000_000

// PIPosition is what the payments say about a participant's PI account.
type PIPosition struct {
	// Set says a balance was set for it.
	Set bool
	// BaseCents plus what settled in, minus what settled out, is the balance.
	BaseCents int64
	InCents   int64
	OutCents  int64
	// BlockedCents is in orders accepted and not yet settled or rejected.
	BlockedCents int64
}

// Total is the balance: what is available and what is blocked.
func (p PIPosition) Total() int64 { return p.BaseCents + p.InCents - p.OutCents }

// Available is what a new order can use.
func (p PIPosition) Available() int64 { return p.Total() - p.BlockedCents }

// PIStore reads and sets the PI accounts.
type PIStore interface {
	// SetPIBalance makes cents the participant's balance now.
	SetPIBalance(ctx context.Context, ispb string, members []string, cents int64) error
	// members are the ISPBs that settle in the account of ispb; what goes between two of them moves nothing.
	// PIPosition sums the settlements up to until (zero: all of them). Without a balance set, its base is DefaultPICents.
	PIPosition(ctx context.Context, ispb string, members []string, until time.Time) (PIPosition, error)
}

// createPayment stores an accepted order or return, blocking its amount in the payer's PI account. The lock makes the
// check and the block one step: the mock is one process.
func (p *Processor) createPayment(ctx context.Context, pay Payment) (existing Payment, created bool, refused *rejection, err error) {
	p.piMu.Lock()
	defer p.piMu.Unlock()
	// A copy of an order already stored must not be judged by the funds its first copy blocked.
	existing, err = p.payments.GetPayment(ctx, pay.ID)
	if !errors.Is(err, ErrPaymentNotFound) {
		return existing, false, nil, err
	}
	account := p.participants.Direct(pay.PayerISPB)
	pos, err := p.payments.PIPosition(ctx, account, p.participants.Members(account), time.Time{})
	if err != nil {
		return Payment{}, false, nil, err
	}
	if pos.Set && pos.Available() < pay.AmountCents && p.participants.Direct(pay.PayeeISPB) != account {
		return Payment{}, false, reject("AM04", "insufficient funds in the payer participant's PI account"), nil
	}
	existing, created, err = p.payments.CreatePayment(ctx, pay)
	return existing, created, nil, err
}

var brasilia = time.FixedZone("BRT", -3*3600)

// handleCamt060 answers the request for the balance of the sender's PI account, now or at the end of a previous day,
// with a camt.053. The other reports of the catalog are not supported.
func (p *Processor) handleCamt060(ctx context.Context, sender string, m spi.Message) {
	req, err := iso.ParseCamt060(m.Body)
	if err != nil {
		p.sendError(ctx, sender, m, "XML inválido", "Document", err.Error())
		return
	}
	now := p.now()
	var until time.Time
	day := req.Day()
	switch {
	case !msgIDPattern.MatchString(req.MsgID()):
		p.sendError(ctx, sender, m, "Identificador de mensagem inválido", "GrpHdr/MsgId", "invalid MsgId")
		return
	case req.Requested() != "camt.053" || req.Balance() != "CSA":
		p.sendError(ctx, sender, m, "Consulta não suportada", "RptgReq", "the mock answers balance requests (camt.053, CSA) only")
		return
	case req.Owner() != sender:
		p.sendError(ctx, sender, m, "Participante inválido", "AcctOwnr", "a participant asks for its own account")
		return
	case day != "":
		d, err := time.ParseInLocation(time.DateOnly, day, brasilia)
		until = d.AddDate(0, 0, 1)
		if err != nil || until.After(now) {
			p.sendError(ctx, sender, m, "Data inválida", "RptgPrd/FrToDt/FrDt", "a day that has ended")
			return
		}
	}

	pos, err := p.payments.PIPosition(ctx, sender, p.participants.Members(sender), until)
	if err != nil {
		p.log.ErrorContext(ctx, "pi position", "participant", sender, "error", err)
		return
	}
	at, available, blocked := now, pos.Available(), pos.BlockedCents
	if !until.IsZero() {
		// nothing stays blocked overnight in the answer: the balance of a past day is what had settled
		at, available, blocked = until.Add(-time.Millisecond), pos.Total(), 0
	}
	body, err := iso.NewCamt053(SPIISPB, sender, newMsgID(), iso.FormatTime(now), req.MsgID(), iso.FormatTime(at),
		FormatAmount(available), FormatAmount(blocked)).Marshal()
	if err != nil {
		p.log.ErrorContext(ctx, "encode camt.053", "error", err)
		return
	}
	if _, err := p.svc.Deliver(ctx, sender, body); err != nil {
		p.log.ErrorContext(ctx, "deliver camt.053", "error", err)
	}
}
