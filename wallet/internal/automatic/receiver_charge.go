package automatic

import (
	"context"
	"errors"
	"fmt"
	"time"

	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

// ChargeInput is a charge of a recurrence (cobr) as the customer gives it.
type ChargeInput struct {
	RecurrenceID      string
	DueDate           string
	AmountCents       int64
	Info              string
	BusinessDayAdjust bool
	Debtor            ChargeDebtor
	// the account the money goes to: the customer's own (branch optional; type CACC, SVGS or TRAN)
	ReceiverBranch      string
	ReceiverAccount     string
	ReceiverAccountType string
}

// The days a charge goes before its date (the payer's PSP refuses it with FCD1 and FCD2 outside them).
const (
	chargeMaxDaysAhead = 10
	chargeMinDaysAhead = 2
)

// CreateCharge makes a charge of an approved recurrence and sends it to the payer's PSP (pain.013) at once, with an
// EndToEndId of noon in Brasília of the day it is to be paid: so its due date must be 2 to 10 days ahead (0 to 10 with
// WithAllowToday). txID empty makes one. One charge per cycle of the recurrence (week, month...), rejected and
// cancelled ones aside.
func (s *Receiver) CreateCharge(ctx context.Context, accountID, txID string, in ChargeInput) (RecurringCharge, error) {
	if txID == "" {
		txID = newTxID()
	}
	due, errDue := time.Parse(time.DateOnly, in.DueDate)
	switch {
	case !txIDRe.MatchString(txID):
		return RecurringCharge{}, invalid("txid has 26 to 35 letters and digits")
	case errDue != nil:
		return RecurringCharge{}, invalid("calendario.dataDeVencimento is YYYY-MM-DD")
	case in.AmountCents <= 0:
		return RecurringCharge{}, invalid("valor.original must be above zero")
	case len([]rune(in.Info)) > 140:
		return RecurringCharge{}, invalid("infoAdicional up to 140 characters")
	case in.ReceiverAccount == "":
		return RecurringCharge{}, invalid("recebedor.conta and recebedor.tipoConta are required")
	}
	rec, _, err := s.Recurrence(ctx, accountID, in.RecurrenceID)
	if err != nil {
		return RecurringCharge{}, err
	}
	if rec.Status != RecApproved {
		return RecurringCharge{}, fmt.Errorf("%w: the recurrence is %s, a charge needs it APROVADA", ErrStatus, rec.Status)
	}
	acct, err := s.holder(ctx, accountID)
	if err != nil {
		return RecurringCharge{}, err
	}
	if in.ReceiverAccount != acct.Number || (in.ReceiverBranch != "" && in.ReceiverBranch != acct.Branch) ||
		in.ReceiverAccountType != acct.Type {
		return RecurringCharge{}, invalid("recebedor.conta, agencia and tipoConta are not an account of this receiver")
	}
	pay := due
	if in.BusinessDayAdjust {
		pay = pix.NextBusinessDay(due)
	}
	payDate := pay.Format(time.DateOnly)
	days := int(pay.Sub(s.today()).Hours() / 24)
	minDays := chargeMinDaysAhead
	if s.allowToday {
		minDays = 0
	}
	switch {
	case in.DueDate < s.today().Format(time.DateOnly):
		return RecurringCharge{}, invalid("calendario.dataDeVencimento is before today")
	case days < minDays || days > chargeMaxDaysAhead:
		return RecurringCharge{}, invalid("the charge is sent at once: it is paid %d to %d days ahead", minDays, chargeMaxDaysAhead)
	case payDate < rec.FirstDate || (rec.FinalDate != "" && payDate > rec.FinalDate):
		return RecurringCharge{}, invalid("calendario.dataDeVencimento is outside the recurrence's dates")
	case rec.AmountCents > 0 && in.AmountCents != rec.AmountCents:
		return RecurringCharge{}, invalid("valor.original must be the recurrence's valorRec, %s", amount(rec.AmountCents))
	}
	others, _, err := s.store.Charges(ctx, ChargeQuery{AccountID: accountID, RecurrenceID: rec.ID})
	if err != nil {
		return RecurringCharge{}, err
	}
	for _, o := range others {
		if o.Status == ChargeRejected || o.Status == ChargeCancelled {
			continue
		}
		od, _ := time.Parse(time.DateOnly, o.DueDate)
		if cycleOf(rec, od) == cycleOf(rec, due) {
			return RecurringCharge{}, invalid("the recurrence has a charge in this cycle already (%s)", o.TxID)
		}
	}
	e2e, err := pix.NewEndToEndID(s.ispb, pay.Add(15*time.Hour)) // noon in Brasília: the SPI takes it all that day
	if err != nil {
		return RecurringCharge{}, err
	}
	now := s.stamp()
	c := RecurringCharge{
		TxID: txID, RecurrenceID: rec.ID, AccountID: accountID, Status: ChargeCreated, DueDate: in.DueDate,
		AmountCents: in.AmountCents, Info: in.Info, BusinessDayAdjust: in.BusinessDayAdjust, Debtor: in.Debtor,
		Receiver: pix.Party{
			ISPB: s.ispb, Name: acct.HolderName, TaxID: acct.TaxID, Branch: acct.Branch, Account: acct.Number,
			AccountType: pix.AccountType(acct.Type),
		},
		RetryPolicy: rec.RetryPolicy, DebtorTaxID: rec.DebtorTaxID, Agreement: rec.Agreement,
		Attempts: []Attempt{{EndToEndID: e2e, Date: payDate, Kind: pix.PurposeSchedule, Status: TryRequested,
			History: []Update{{TryRequested, now}}}},
		History: []Update{{ChargeCreated, now}}, CreatedAt: now, UpdatedAt: now,
	}
	created, err := s.store.CreateCharge(ctx, c)
	if err != nil {
		return RecurringCharge{}, err
	}
	if !created {
		return RecurringCharge{}, invalid("txid %s is in use", txID)
	}
	_, body, err := pix.NewPain013(s.ispb, pix.Instruction{
		TxID: txID, EndToEndID: e2e, MandateID: rec.ID, Date: payDate, RequestedAt: now, AmountCents: c.AmountCents,
		Purpose: pix.PurposeSchedule, PayerTaxID: rec.PayerTaxID, PayerISPB: rec.PayerISPB, Receiver: c.Receiver,
		Message: c.Info,
	}, now)
	if err := s.send(ctx, pix.KindPain013, body, err); err != nil {
		// never sent: the charge does not hold its cycle
		if _, uerr := s.store.UpdateCharge(ctx, txID, func(c *RecurringCharge) bool {
			s.markCancelled(c, &Closing{By: ByReceiverPSP, Code: "FAIL", Detail: "the SPI did not take the pain.013"})
			return true
		}); uerr != nil {
			err = errors.Join(err, uerr)
		}
		return RecurringCharge{}, err
	}
	return s.Charge(ctx, accountID, txID)
}

// cycleOf numbers the cycle of the recurrence d falls in: weeks counted from its first date, calendar months, quarters,
// semesters and years.
func cycleOf(r Recurrence, d time.Time) int {
	months := d.Year()*12 + int(d.Month()) - 1
	switch r.Frequency {
	case "SEMANAL":
		first, _ := time.Parse(time.DateOnly, r.FirstDate)
		return int(d.Sub(first).Hours()/24) / 7
	case "TRIMESTRAL":
		return months / 3
	case "SEMESTRAL":
		return months / 6
	case "ANUAL":
		return d.Year()
	}
	return months
}

func amount(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

// Charge is a charge of the account as it stands: a try whose payment settled is PAGA and concludes it; a try still
// scheduled past its date is EXPIRADA, and so is the charge.
func (s *Receiver) Charge(ctx context.Context, accountID, txID string) (RecurringCharge, error) {
	c, found, err := s.store.Charge(ctx, txID)
	if err != nil {
		return RecurringCharge{}, err
	}
	if !found || c.AccountID != accountID {
		return RecurringCharge{}, ErrChargeNotFound
	}
	return s.view(ctx, c)
}

// Charges lists the charges of an account made in [From, To), oldest first, with the total that match.
func (s *Receiver) Charges(ctx context.Context, q ChargeQuery) ([]RecurringCharge, int, error) {
	if q.AccountID == "" || q.Limit <= 0 || !q.From.Before(q.To) {
		return nil, 0, invalid("account, window and page required")
	}
	list, total, err := s.store.Charges(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		if list[i], err = s.view(ctx, list[i]); err != nil {
			return nil, 0, err
		}
	}
	return list, total, nil
}

func (s *Receiver) view(ctx context.Context, c RecurringCharge) (RecurringCharge, error) {
	for _, a := range c.Attempts {
		if a.Status != TryRequested && a.Status != TryScheduled && a.Status != TryPaid {
			continue
		}
		p, err := s.payments.ReceivedByEndToEnd(ctx, c.AccountID, a.EndToEndID)
		if errors.Is(err, payment.ErrPaymentNotFound) {
			continue
		}
		if err != nil {
			return c, err
		}
		c.Paid = append(c.Paid, p)
		if a.Status != TryPaid {
			paid := p
			if c, err = s.store.UpdateCharge(ctx, c.TxID, func(c *RecurringCharge) bool { return s.conclude(c, paid) }); err != nil {
				return c, err
			}
			c.Paid = []payment.Payment{p}
		}
	}
	today := s.today().Format(time.DateOnly)
	if c.Status == ChargeCreated || c.Status == ChargeActive {
		expired := false
		for i := range c.Attempts {
			if a := &c.Attempts[i]; (a.Status == TryRequested || a.Status == TryScheduled) && a.Date < today {
				a.Status, expired = TryExpired, true
				a.History = append(a.History, Update{TryExpired, s.endOf(a.Date)})
			}
		}
		if expired {
			c.Status = ChargeExpired
			c.History = append(c.History, Update{ChargeExpired, s.endOf(c.Attempts[len(c.Attempts)-1].Date)})
		}
	}
	return c, nil
}

// conclude marks paid the try of p and the charge.
func (s *Receiver) conclude(c *RecurringCharge, p payment.Payment) bool {
	at := p.FinishedAt.UTC()
	if at.IsZero() {
		at = s.stamp()
	}
	changed := false
	for i := range c.Attempts {
		if a := &c.Attempts[i]; a.EndToEndID == p.EndToEndID && a.Status != TryPaid {
			a.Status, changed = TryPaid, true
			a.History = append(a.History, Update{TryPaid, at})
		}
	}
	if changed && c.Status != ChargeConcluded {
		c.Status, c.Closing, c.UpdatedAt = ChargeConcluded, nil, s.stamp()
		c.History = append(c.History, Update{ChargeConcluded, at})
	}
	return changed
}

func (s *Receiver) endOf(date string) time.Time {
	d, _ := time.Parse(time.DateOnly, date)
	return time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, s.loc).UTC()
}

// paid tells whether a try of c has a settled payment.
func (s *Receiver) paid(ctx context.Context, c RecurringCharge) (bool, error) {
	for _, a := range c.Attempts {
		_, err := s.payments.ReceivedByEndToEnd(ctx, c.AccountID, a.EndToEndID)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, payment.ErrPaymentNotFound) {
			return false, err
		}
	}
	return false, nil
}

// OnInstructionStatus handles the payer's PSP answering a charge (pain.014): scheduled, the try is AGENDADA and the
// charge ATIVA; refused, both are REJEITADA with its code.
func (s *Receiver) OnInstructionStatus(ctx context.Context, st pix.InstructionStatus) error {
	c, found, err := s.store.ChargeByEndToEnd(ctx, st.EndToEndID)
	if err != nil {
		return err
	}
	if !found {
		// the pain.013 is stored before it is sent, so this is not a charge of the wallet
		return nil
	}
	_, err = s.store.UpdateCharge(ctx, c.TxID, func(c *RecurringCharge) bool {
		for i := range c.Attempts {
			a := &c.Attempts[i]
			if a.EndToEndID != st.EndToEndID || a.Status != TryRequested {
				continue
			}
			now := s.stamp()
			if st.Reason == "" {
				a.Status = TryScheduled
				a.History = append(a.History, Update{TryScheduled, now})
				if c.Status == ChargeCreated {
					c.Status, c.UpdatedAt = ChargeActive, now
					c.History = append(c.History, Update{ChargeActive, now})
				}
				return true
			}
			a.Status, a.Reason = TryRejected, st.Reason
			a.History = append(a.History, Update{TryRejected, now})
			if c.Status == ChargeCreated || c.Status == ChargeActive {
				c.Status, c.UpdatedAt = ChargeRejected, now
				c.Closing = &Closing{Rejection: true, Code: st.Reason, Detail: describe(st.Reason)}
				c.History = append(c.History, Update{ChargeRejected, now})
			}
			return true
		}
		return false
	})
	return err
}

// AutomaticPaymentReason checks a pacs.008 AUTO the account receives against the charge it pays (payment.RecurringCharges):
// UPAY when the wallet made no such try, or its charge or recurrence is no longer to be paid; INDT when its txid,
// amount or payer differ from the charge's.
func (s *Receiver) AutomaticPaymentReason(ctx context.Context, accountID string, o pix.PaymentOrder) (string, error) {
	c, found, err := s.store.ChargeByEndToEnd(ctx, o.EndToEndID)
	if err != nil {
		return "", err
	}
	if !found || c.AccountID != accountID {
		return "UPAY", nil
	}
	rec, found, err := s.store.Recurrence(ctx, c.RecurrenceID)
	if err != nil {
		return "", err
	}
	var try Attempt
	for _, a := range c.Attempts {
		if a.EndToEndID == o.EndToEndID {
			try = a
		}
	}
	switch {
	case !found || rec.Status != RecApproved:
		return "UPAY", nil
	case c.Status == ChargeRejected || c.Status == ChargeCancelled || try.Status == TryRejected || try.Status == TryCancelled:
		return "UPAY", nil
	case o.TxID != c.TxID || o.AmountCents != c.AmountCents:
		return "INDT", nil
	case o.Payer.ISPB != rec.PayerISPB || o.Payer.TaxID != rec.PayerTaxID:
		return "INDT", nil
	}
	return "", nil
}
