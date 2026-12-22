package control

import (
	"net/http"
	"slices"
	"time"
)

type piAccount struct {
	ISPB           string `json:"ispb"`
	Name           string `json:"name"`
	Limited        bool   `json:"limited"`
	BalanceCents   int64  `json:"balance_cents"`
	AvailableCents int64  `json:"available_cents"`
	BlockedCents   int64  `json:"blocked_cents"`
}

func (c *Control) piAccount(r *http.Request, ispb string) (piAccount, error) {
	pos, err := c.Store.PIPosition(r.Context(), ispb, c.Participants.Members(ispb), time.Time{})
	return piAccount{ISPB: ispb, Name: c.Participants[ispb].Name, Limited: pos.Set, BalanceCents: pos.Total(),
		AvailableCents: pos.Available(), BlockedCents: pos.BlockedCents}, err
}

func (c *Control) piAccounts(w http.ResponseWriter, r *http.Request) {
	ispbs := make([]string, 0, len(c.Participants))
	for ispb := range c.Participants {
		if c.Participants.Connected(ispb) {
			ispbs = append(ispbs, ispb)
		}
	}
	slices.Sort(ispbs)
	out := []piAccount{}
	for _, ispb := range ispbs {
		a, err := c.piAccount(r, ispb)
		if err != nil {
			internal(w, err)
			return
		}
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// setPIAccount gives a participant a balance, from which the SPI starts refusing what it does not cover.
func (c *Control) setPIAccount(w http.ResponseWriter, r *http.Request) {
	ispb := r.PathValue("ispb")
	var in struct {
		BalanceCents *int64 `json:"balance_cents"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !c.Participants.Connected(ispb) || in.BalanceCents == nil || *in.BalanceCents < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a direct participant and a balance_cents of zero or more"})
		return
	}
	if err := c.Store.SetPIBalance(r.Context(), ispb, c.Participants.Members(ispb), *in.BalanceCents); err != nil {
		internal(w, err)
		return
	}
	a, err := c.piAccount(r, ispb)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}
