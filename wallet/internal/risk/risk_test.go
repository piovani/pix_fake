package risk_test

import (
	"slices"
	"testing"
	"time"

	"pixfake/wallet/internal/risk"
)

func TestAssess(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	p := risk.Policy{FraudMarkers: 1, Reporters: 3, NewKeyAge: 7 * 24 * time.Hour, AmountFactor: 5, AmountFloorCents: 100_000, AmountHistory: 5}
	old := now.AddDate(-1, 0, 0)
	usual := risk.History{Count: 5, AverageCents: 20_000}

	for _, c := range []struct {
		name    string
		signals *risk.Signals
		history risk.History
		cents   int64
		level   risk.Level
		reasons []string
	}{
		{"nothing known", nil, risk.History{}, 500, risk.Allow, nil},
		{"clean payee", &risk.Signals{KeySince: old}, usual, 500, risk.Allow, nil},
		{"one marker", &risk.Signals{FraudMarkers: 1, KeySince: old}, usual, 500, risk.Refuse, []string{risk.FraudMarker}},
		{"two reporters", &risk.Signals{Reporters: 2, KeySince: old}, usual, 500, risk.Allow, nil},
		{"three reporters", &risk.Signals{Reporters: 3, KeySince: old}, usual, 500, risk.Confirm, []string{risk.ReportedPayee}},
		{"key of 7 days", &risk.Signals{KeySince: now.Add(-p.NewKeyAge)}, usual, 500, risk.Allow, nil},
		{"key just under 7 days", &risk.Signals{KeySince: now.Add(-p.NewKeyAge + time.Second)}, usual, 500, risk.Warn, []string{risk.NewKey}},
		{"five times the average", nil, usual, 100_000, risk.Allow, nil},
		{"over five times", nil, usual, 100_005, risk.Confirm, []string{risk.UnusualAmount}},
		{"under the floor", nil, risk.History{Count: 5, AverageCents: 10}, 99_999, risk.Allow, nil},
		{"short history", nil, risk.History{Count: 4, AverageCents: 10}, 100_000, risk.Allow, nil},
		{"the worst wins", &risk.Signals{FraudMarkers: 2, KeySince: now}, usual, 500, risk.Refuse, []string{risk.FraudMarker, risk.NewKey}},
	} {
		v := p.Assess(c.signals, c.history, c.cents, now)
		if v.Level != c.level || !slices.Equal(v.Reasons, c.reasons) {
			t.Errorf("%s: %+v, want %d %v", c.name, v, c.level, c.reasons)
		}
		if off := (risk.Policy{}).Assess(c.signals, c.history, c.cents, now); off.Level != risk.Allow {
			t.Errorf("%s: the zero policy said %+v", c.name, off)
		}
	}
}
