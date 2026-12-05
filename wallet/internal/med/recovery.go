package med

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"pixfake/wallet/internal/pix"
)

// A contest that tracks the funds opens a funds recovery in the DICT instead of a report: the DICT follows the money
// from the payment through the accounts it went on to, and reports each transaction to the participant that received
// it. When every report is analysed (FUNDS_RECOVERY_ANALYSED) the wallet asks for the refunds; when every refund is
// closed (FUNDS_RECOVERY_COMPLETED) it records what came back of the payment. The DICT asks for the refund of each later
// transaction on behalf of the participant that paid it, so what comes back to the wallet is the refund of the payment
// itself.
//
//	OPENING          the funds recovery is not in the DICT yet
//	REPORTED         AWAITING_ANALYSIS
//	AGREED           ANALYSED, the refunds not asked yet
//	REFUND_REQUESTED REFUNDING
//	REFUNDED, REJECTED once COMPLETED; CANCELLED

// The statuses of a funds recovery, as the DICT names them.
const (
	RecoveryAnalysed  = "ANALYSED"
	RecoveryRefunding = "REFUNDING"
	RecoveryCompleted = "COMPLETED"
	RecoveryCancelled = "CANCELLED"
)

type RecoveryDirectory interface {
	CreateFundsRecovery(ctx context.Context, f pix.NewFundsRecovery) (pix.FundsRecovery, error)
	GetFundsRecovery(ctx context.Context, id string) (pix.FundsRecovery, error)
	RefundFundsRecovery(ctx context.Context, id string) (pix.FundsRecovery, error)
	CancelFundsRecovery(ctx context.Context, id string) (pix.FundsRecovery, error)
	FundsRecoveryRefunds(ctx context.Context, id string) ([]pix.Refund, error)
}

// Contact is how the counterparties of a funds recovery reach the wallet; the DICT requires it.
type Contact struct {
	Email string
	Phone string
}

// openRecovery creates the funds recovery of a contest that is OPENING. One the DICT already has for the payment, of a
// call whose answer was lost, is found and taken.
func (s *Service) openRecovery(ctx context.Context, c Contest) (Contest, error) {
	f, err := s.dict.CreateFundsRecovery(ctx, pix.NewFundsRecovery{
		RootTransactionID: c.TransactionID, SituationType: c.Situation, Details: c.Details,
		ContactEmail: s.contact.Email, ContactPhone: s.contact.Phone,
	})
	var api *pix.APIError
	if errors.As(err, &api) && api.Kind == "FundsRecoveryForTransactionAlreadyExists" {
		f, err = s.lostRecovery(ctx, c)
		if errors.Is(err, errNotOurs) {
			c.Status, c.Rejection = ContestRejected, "The payment already had a funds recovery, and the DICT allows only one."
			return c, s.saveContest(ctx, c)
		}
	}
	if err != nil {
		// The DICT may not know of the payment yet: it learns of it from the SPI.
		if errors.As(err, &api) && api.Status == 400 && api.Kind != "FundsRecoveryTransactionNotIndexed" {
			c.Status, c.Rejection = ContestRejected, "The DICT refused the funds recovery: "+api.Detail
			return c, s.saveContest(ctx, c)
		}
		return c, err
	}
	// cancelled while the funds recovery was being made: give it up
	if current, found, err := s.store.Contest(ctx, c.ID); err == nil && found && current.Status == ContestCancelled {
		_, err := s.dict.CancelFundsRecovery(ctx, f.ID)
		return current, err
	}
	c.Status, c.FundsRecoveryID = ContestReported, f.ID
	if err := s.saveContest(ctx, c); err != nil {
		return c, err
	}
	// already analysed (a funds recovery found again after a while)
	if f.Status != "AWAITING_ANALYSIS" {
		if _, err := s.onRecovery(ctx, c, f); err != nil {
			slog.WarnContext(ctx, "funds recovery not followed yet", "contest", c.ID, "err", err)
		}
	}
	return c, nil
}

var errNotOurs = errors.New("med: the funds recovery of the payment belongs to another contest")

// lostRecovery finds the funds recovery the DICT has on the payment of a contest: the report it opened on the payment
// carries its id. One another contest holds, or a cancelled one, is not this contest's.
func (s *Service) lostRecovery(ctx context.Context, c Contest) (pix.FundsRecovery, error) {
	reports, _, err := s.dict.ListInfractionReports(ctx, pix.ListReportsParams{AsReporter: true, Limit: listLimit})
	if err != nil {
		return pix.FundsRecovery{}, err
	}
	for _, r := range reports {
		if r.TransactionID != c.TransactionID || r.FundsRecoveryID == "" {
			continue
		}
		if other, found, err := s.store.ContestByRecovery(ctx, r.FundsRecoveryID); err != nil {
			return pix.FundsRecovery{}, err
		} else if found && other.ID != c.ID {
			return pix.FundsRecovery{}, errNotOurs
		}
		f, err := s.dict.GetFundsRecovery(ctx, r.FundsRecoveryID)
		if err != nil {
			return pix.FundsRecovery{}, err
		}
		if f.Status == RecoveryCancelled {
			return pix.FundsRecovery{}, errNotOurs
		}
		return f, nil
	}
	return pix.FundsRecovery{}, errNotOurs
}

func (s *Service) cancelRecovery(ctx context.Context, id string) error {
	f, err := s.dict.CancelFundsRecovery(ctx, id)
	if err != nil {
		var api *pix.APIError
		if errors.As(err, &api) && api.Status < 500 && api.Status != 429 {
			return fmt.Errorf("%w: %s", ErrNotCancellable, api.Detail)
		}
		return err
	}
	if f.Status != RecoveryCancelled {
		return fmt.Errorf("%w: the funds recovery is %s", ErrNotCancellable, f.Status)
	}
	return nil
}

// refundRecovery asks for the refunds of an analysed funds recovery. When it was asked already (a call whose answer
// was lost) the funds recovery is read again.
func (s *Service) refundRecovery(ctx context.Context, c Contest) (Contest, error) {
	f, err := s.dict.RefundFundsRecovery(ctx, c.FundsRecoveryID)
	var api *pix.APIError
	if errors.As(err, &api) && api.Kind == "FundsRecoveryOperationInvalid" {
		f, err = s.dict.GetFundsRecovery(ctx, c.FundsRecoveryID)
	}
	if err != nil {
		return c, err
	}
	_, err = s.onRecovery(ctx, c, f)
	return c, err
}

// followRecovery reads the funds recovery of a contest and moves the contest on.
func (s *Service) followRecovery(ctx context.Context, c Contest) (bool, error) {
	f, err := s.dict.GetFundsRecovery(ctx, c.FundsRecoveryID)
	if err != nil {
		return false, err
	}
	return s.onRecovery(ctx, c, f)
}

func (s *Service) onRecovery(ctx context.Context, c Contest, f pix.FundsRecovery) (bool, error) {
	switch {
	case c.Status != ContestReported && c.Status != ContestAgreed && c.Status != ContestRefundRequested:
		return false, nil
	case f.Status == RecoveryAnalysed && c.Status == ContestReported:
		c.Status = ContestAgreed
		if err := s.saveContest(ctx, c); err != nil {
			return false, err
		}
		if _, err := s.refundRecovery(ctx, c); err != nil {
			slog.WarnContext(ctx, "refunds of the funds recovery not asked yet, trying again later", "contest", c.ID, "err", err)
		}
		return true, nil
	case f.Status == RecoveryRefunding && c.Status != ContestRefundRequested:
		c.Status = ContestRefundRequested
		return true, s.saveContest(ctx, c)
	case f.Status == RecoveryCompleted:
		return true, s.recoveryCompleted(ctx, c)
	case f.Status == RecoveryCancelled:
		c.Status = ContestCancelled
		return true, s.saveContest(ctx, c)
	}
	return false, nil
}

// recoveryCompleted records how the refund of the payment itself ended: it is what came back to the wallet.
func (s *Service) recoveryCompleted(ctx context.Context, c Contest) error {
	refunds, err := s.dict.FundsRecoveryRefunds(ctx, c.FundsRecoveryID)
	if err != nil {
		return err
	}
	var root *pix.Refund
	for i, f := range refunds {
		if f.TransactionID == c.TransactionID {
			root = &refunds[i]
		}
	}
	switch {
	case root == nil:
		c.Status, c.Rejection = ContestRejected, "The bank that received the payment did not find a fraud."
	case root.Status == "CLOSED" && root.AnalysisResult != "REJECTED":
		c.Status, c.RefundID, c.ReturnID, c.RefundedCents = ContestRefunded, root.ID, root.RefundTransactionID, root.AmountCents
		if ret, found, err := s.payments.Received(ctx, root.RefundTransactionID); err == nil && found {
			c.RefundedCents = ret.AmountCents
		}
	case root.Status == "CLOSED":
		c.Status, c.RefundID, c.Rejection = ContestRejected, root.ID, rejections[root.RejectionReason]
		if c.Rejection == "" {
			c.Rejection = rejections["OTHER"]
		}
	default:
		c.Status = ContestCancelled
	}
	slog.InfoContext(ctx, "funds recovery completed", "contest", c.ID, "recovery", c.FundsRecoveryID, "status", c.Status, "refunded", c.RefundedCents)
	return s.saveContest(ctx, c)
}

// checkRecoveries reads again the funds recoveries whose contest has not changed for a while, in case an event was
// missed (the DICT keeps them for 7 days). Each one read is marked, so it waits another while.
func (s *Service) checkRecoveries(ctx context.Context) (int, error) {
	contests, err := s.store.RecoveriesToCheck(ctx, 50)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range contests {
		changed, err := s.followRecovery(ctx, c)
		if err != nil {
			return n, fmt.Errorf("contest %s: %w", c.ID, err)
		}
		if changed {
			n++
			continue
		}
		if err := s.saveContest(ctx, c); err != nil {
			return n, err
		}
	}
	return n, nil
}

// SyncEvents reads the event notifications of the DICT the wallet has not acted on yet. As the creator of a funds
// recovery: ANALYSED asks for the refunds, COMPLETED records what came back. As a counterparty: an update or a
// cancellation is applied to the reports the funds recovery opened against the wallet. It returns how many it acted on.
func (s *Service) SyncEvents(ctx context.Context) (int, error) {
	const name = "event-notifications"
	pos, err := s.store.EventPosition(ctx, name)
	if err != nil {
		return 0, err
	}
	n, restarted := 0, false
	for {
		page, err := s.dict.ListEventNotifications(ctx, pos.Cursor)
		if errors.Is(err, pix.ErrBadRequest) && pos.Cursor != "" && !restarted {
			// the cursor is no longer valid: read from the start, the events done are skipped by their id
			pos.Cursor, restarted = "", true
			continue
		}
		if err != nil {
			return n, err
		}
		for _, e := range page.Events {
			if e.ID <= pos.LastID {
				continue
			}
			acted, err := s.onEvent(ctx, e)
			if err != nil {
				return n, errors.Join(fmt.Errorf("event %d: %w", e.ID, err), s.store.SetEventPosition(ctx, name, pos))
			}
			if acted {
				n++
			}
			pos.LastID = e.ID
		}
		if !page.HasMore || page.NextCursor == "" {
			return n, s.store.SetEventPosition(ctx, name, pos)
		}
		pos.Cursor = page.NextCursor
		if err := s.store.SetEventPosition(ctx, name, pos); err != nil {
			return n, err
		}
	}
}

// EventPosition is how far the event notifications were read: the cursor of the page to start from, and the id of the
// last event acted on. The DICT numbers its events in the order they happen.
type EventPosition struct {
	Cursor string
	LastID int64
}

func (s *Service) onEvent(ctx context.Context, e pix.Event) (bool, error) {
	if e.EntityType != "FUNDS_RECOVERY" {
		return false, nil
	}
	switch e.Type {
	case pix.EventRecoveryAnalysed, pix.EventRecoveryCompleted:
		c, found, err := s.store.ContestByRecovery(ctx, e.EntityID)
		if err != nil || !found {
			return false, err
		}
		return s.followRecovery(ctx, c)
	case pix.EventRecoveryUpdated, pix.EventRecoveryCancelled:
		return s.refreshRecoveryReports(ctx, e.EntityID)
	}
	return false, nil
}

// refreshRecoveryReports reads again the reports a funds recovery of another participant opened against the wallet.
// Those the wallet has not seen yet come with SyncReports.
func (s *Service) refreshRecoveryReports(ctx context.Context, recoveryID string) (bool, error) {
	local, err := s.store.ReportsOfRecovery(ctx, recoveryID)
	if err != nil {
		return false, err
	}
	acted := false
	for _, l := range local {
		r, err := s.dict.GetInfractionReport(ctx, l.ID)
		if err != nil {
			return acted, err
		}
		did, err := s.onReport(ctx, r)
		if err != nil {
			return acted, fmt.Errorf("report %s: %w", r.ID, err)
		}
		acted = acted || did
	}
	return acted, nil
}
