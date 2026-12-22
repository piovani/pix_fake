// Package pix is the payment logic of the SPI mock: it validates the pacs.008 orders,
// forwards them to the receiving participant and settles them.
package pix

import "slices"

// SPIISPB is the ISPB the SPI uses as sender of its messages (that of the Banco Central do Brasil).
const SPIISPB = "00038166"

// Participant is an institution that sends and receives Pix payments.
type Participant struct {
	ISPB string
	Name string
	// Simulated participants do not exist as clients: the mock answers for them.
	// Real ones (the wallet) read their own output stream and answer through the input.
	Simulated bool
	// SettlesThrough is the direct participant of an indirect one, empty for a direct participant. An indirect
	// participant has no PI account and no connection to the SPI: its direct participant sends and receives its
	// messages, and settles in its own account.
	SettlesThrough string
}

// Participants is the set of institutions known to the SPI.
type Participants map[string]Participant

// DefaultParticipants are the fictional institutions of the shared seed (same ISPBs as the DICT mock).
func DefaultParticipants() Participants {
	return NewParticipants(
		Participant{ISPB: "99000001", Name: "Wallet"},
		Participant{ISPB: "99000002", Name: "Banco Alfa", Simulated: true},
		Participant{ISPB: "99000003", Name: "Banco Beta", Simulated: true},
		Participant{ISPB: "99000004", Name: "Banco Gama", SettlesThrough: "99000002"},
	)
}

// NewParticipants builds the set from a list.
func NewParticipants(list ...Participant) Participants {
	m := Participants{}
	for _, p := range list {
		m[p.ISPB] = p
	}
	return m
}

// Known reports whether the ISPB is a registered participant.
func (ps Participants) Known(ispb string) bool {
	_, ok := ps[ispb]
	return ok
}

// Direct is the participant that connects to the SPI and settles for ispb: itself, unless it is indirect.
func (ps Participants) Direct(ispb string) string {
	if d := ps[ispb].SettlesThrough; d != "" {
		return d
	}
	return ispb
}

// Connected reports whether the ISPB connects to the SPI, which only direct participants do.
func (ps Participants) Connected(ispb string) bool { return ps.Known(ispb) && ps.Direct(ispb) == ispb }

// Members are the ISPBs that settle in the PI account of a direct participant, its own included.
func (ps Participants) Members(direct string) []string {
	out := []string{direct}
	for ispb, p := range ps {
		if p.SettlesThrough == direct {
			out = append(out, ispb)
		}
	}
	slices.Sort(out)
	return out
}

// Simulated reports whether the mock answers for the participant, or for the one that settles for it.
func (ps Participants) Simulated(ispb string) bool { return ps[ps.Direct(ispb)].Simulated }
