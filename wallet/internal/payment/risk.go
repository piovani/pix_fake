package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/risk"
)

var (
	ErrRiskRefused      = errors.New("payment: refused as likely fraud")
	ErrRiskConfirmation = errors.New("payment: the payer must confirm the risk")
)

// how far back the payer's usual amount is looked for
const historyWindow = 90 * 24 * time.Hour

// WithRisk turns the risk rules on: without it every payment is allowed.
func (s *Service) WithRisk(p risk.Policy) *Service {
	s.risk = p
	return s
}

func signalsOf(e pix.Entry) *risk.Signals {
	if e.OwnerStatistics == nil && e.KeyStatistics == nil {
		return nil
	}
	out := &risk.Signals{KeySince: e.KeyOwnershipDate}
	for _, s := range []*pix.Statistics{e.OwnerStatistics, e.KeyStatistics} {
		if s != nil {
			out.FraudMarkers, out.Reporters = max(out.FraudMarkers, s.FraudMarkers), max(out.Reporters, s.OpenReporters)
		}
	}
	return out
}

func (s *Service) assess(ctx context.Context, res Resolution, cents int64) (risk.Verdict, error) {
	var history risk.History
	if s.risk.AmountFactor > 0 && cents > 0 {
		var err error
		if history, err = s.store.History(ctx, res.AccountID, s.now().Add(-historyWindow)); err != nil {
			return risk.Verdict{}, err
		}
	}
	return s.risk.Assess(res.Signals, history, cents, s.now()), nil
}

func (s *Service) saveResolved(ctx context.Context, res Resolution) (Resolution, error) {
	verdict, err := s.assess(ctx, res, res.AmountCents)
	if err != nil {
		return Resolution{}, err
	}
	stored, err := s.store.SaveResolution(ctx, res)
	stored.Risk = verdict
	return stored, err
}

// checkRisk judges again with the amount. A debit the holder authorised beforehand needs no confirmation.
func (s *Service) checkRisk(ctx context.Context, res Resolution, in PayInput) error {
	v, err := s.assess(ctx, res, in.AmountCents)
	if err != nil {
		return err
	}
	reasons := strings.Join(v.Reasons, ", ")
	switch {
	case v.Level == risk.Refuse:
		return fmt.Errorf("%w: %s", ErrRiskRefused, reasons)
	case v.Level == risk.Confirm && !in.AcknowledgeRisk && !in.Unattended:
		return fmt.Errorf("%w: %s", ErrRiskConfirmation, reasons)
	}
	return nil
}
