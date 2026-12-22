// Package risk says how much a payment looks like fraud, from what the DICT counts of the payee and what the payer
// usually sends. The rules are in wallet/docs/risk.md.
package risk

import "time"

type Level int

const (
	Allow Level = iota
	Warn
	Confirm
	Refuse
)

const (
	FraudMarker   = "FRAUD_MARKER"
	ReportedPayee = "REPORTED_PAYEE"
	NewKey        = "NEW_KEY"
	UnusualAmount = "UNUSUAL_AMOUNT"
)

// Signals is what the DICT knows of a payee: the larger of what it counts for the key and for its owner.
type Signals struct {
	FraudMarkers int       `json:"fraud_markers"` // registered in the last 90 days or 12 months
	Reporters    int       `json:"reporters"`     // participants with an open infraction report
	KeySince     time.Time `json:"key_since"`     // when the key came to this owner
}

// History is what the payer sent lately.
type History struct {
	Count        int
	AverageCents int64
}

// Policy has the threshold of each rule; 0 turns a rule off, so the zero Policy allows everything.
type Policy struct {
	FraudMarkers int           // refuse from this many
	Reporters    int           // confirm from this many
	NewKeyAge    time.Duration // warn for a key younger than this
	// confirm an amount of at least AmountFloorCents and over AmountFactor times the average, once the payer has
	// AmountHistory payments to compare with
	AmountFactor     int
	AmountFloorCents int64
	AmountHistory    int
}

type Verdict struct {
	Level   Level
	Reasons []string
}

func (v *Verdict) add(l Level, reason string) {
	v.Level = max(v.Level, l)
	v.Reasons = append(v.Reasons, reason)
}

// Assess judges a payment. signals is nil when the DICT gave none (a key of the wallet's own, or no statistics), which
// allows; cents is 0 while the amount is not known.
func (p Policy) Assess(signals *Signals, history History, cents int64, now time.Time) Verdict {
	var v Verdict
	if s := signals; s != nil {
		if p.FraudMarkers > 0 && s.FraudMarkers >= p.FraudMarkers {
			v.add(Refuse, FraudMarker)
		}
		if p.Reporters > 0 && s.Reporters >= p.Reporters {
			v.add(Confirm, ReportedPayee)
		}
		if p.NewKeyAge > 0 && !s.KeySince.IsZero() && now.Sub(s.KeySince) < p.NewKeyAge {
			v.add(Warn, NewKey)
		}
	}
	if p.AmountFactor > 0 && history.Count >= p.AmountHistory && history.Count > 0 && cents >= p.AmountFloorCents &&
		cents/int64(p.AmountFactor) > history.AverageCents {
		v.add(Confirm, UnusualAmount)
	}
	return v
}
