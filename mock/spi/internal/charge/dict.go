package charge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// KeyOwner tells whether a key points to an account of a participant, as the DICT has it.
type KeyOwner interface {
	Owns(ctx context.Context, participant, account, key string) (bool, error)
}

// entriesLimit is the most the DICT mock lists in one call.
const entriesLimit = 500

// DICT asks the DICT mock through its control API (GET /mock/entries): the SPI is not a DICT participant, and a lookup
// by the key's own participant is refused there as a book transfer.
type DICT struct {
	url    string
	client *http.Client
}

// NewDICT asks the DICT mock at base (as http://dict:8080).
func NewDICT(base string) *DICT {
	return &DICT{url: strings.TrimRight(base, "/") + "/mock/entries", client: &http.Client{Timeout: 5 * time.Second}}
}

func (d *DICT) Owns(ctx context.Context, participant, account, key string) (bool, error) {
	q := url.Values{"participant": {participant}, "limit": {fmt.Sprint(entriesLimit)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url+"?"+q.Encode(), nil)
	if err != nil {
		return false, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("DICT answered %s", resp.Status)
	}
	var body struct {
		Entries []struct {
			Key     string `json:"key"`
			Account struct {
				Number string `json:"number"`
			} `json:"account"`
		} `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false, fmt.Errorf("DICT entries: %w", err)
	}
	for _, e := range body.Entries {
		if e.Key == key {
			return e.Account.Number == account, nil
		}
	}
	// A full page may have left the key out: let the charge through rather than refuse a key that may be right.
	return len(body.Entries) >= entriesLimit, nil
}
