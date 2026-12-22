package pki

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const noticesPath = "/api/v1/download/pub/cert/comunicados"

// Rotation says which share of the messages is signed with the next certificate of the Bacen. The share stays at zero
// until the STA shows a notice of the change that is already in effect.
type Rotation struct {
	STAURL   string
	NextCert string
	Now      func() time.Time
	Client   *http.Client

	mu      sync.Mutex
	percent int
	count   int
}

// UseNext is called once per message signed, so the share is exact and not left to chance.
func (r *Rotation) UseNext() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.count
	r.count++
	return (n+1)*r.percent/100 > n*r.percent/100
}

func (r *Rotation) Percent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.percent
}

func (r *Rotation) SetPercent(percent int) error {
	if percent < 0 || percent > 100 {
		return errors.New("the percentage goes from 0 to 100")
	}
	if percent > 0 {
		if err := r.announced(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.percent, r.count = percent, 0
	return nil
}

func (r *Rotation) announced() error {
	raw, err := os.ReadFile(r.NextCert)
	if err != nil {
		return fmt.Errorf("there is no next certificate: %w", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return errors.New("there is no next certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	client, now := r.Client, r.Now
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	resp, err := client.Get(strings.TrimRight(r.STAURL, "/") + noticesPath)
	if err != nil {
		return fmt.Errorf("the notices could not be read: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Notices []struct {
			Serial      string    `json:"serial"`
			EffectiveAt time.Time `json:"effectiveAt"`
		} `json:"notices"`
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the notices could not be read: the STA answered %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return fmt.Errorf("the notices could not be read: %w", err)
	}
	for _, n := range out.Notices {
		if n.Serial == cert.SerialNumber.Text(16) && !now().Before(n.EffectiveAt) {
			return nil
		}
	}
	return errors.New("no notice of the change to this certificate is in effect")
}

// ServeHTTP is the control of the rotation: GET shows the share, PUT {"nextPercent": n} sets it.
func (r *Rotation) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if req.Method == http.MethodPut {
		var in struct {
			NextPercent int `json:"nextPercent"`
		}
		err := json.NewDecoder(io.LimitReader(req.Body, 1<<10)).Decode(&in)
		if err == nil {
			err = r.SetPercent(in.NextPercent)
		}
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]int{"nextPercent": r.Percent()})
}
