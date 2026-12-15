package channel

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"
)

type CertInfo struct {
	Subject   string
	Issuer    string
	Serial    string
	NotBefore time.Time
	NotAfter  time.Time
}

type Report struct {
	Held        CertInfo
	DaysLeft    int
	Expired     bool
	ListedBySTA bool
	STAError    error
	Bacen       []CertInfo
	BacenError  error
}

func info(c *x509.Certificate) CertInfo {
	return CertInfo{Subject: c.Subject.String(), Issuer: c.Issuer.String(), Serial: c.SerialNumber.Text(16), NotBefore: c.NotBefore, NotAfter: c.NotAfter}
}

func fetchBundle(ctx context.Context, client *http.Client, url string) ([]*x509.Certificate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, fmt.Errorf("the STA answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var out []*x509.Certificate
	for rest := body; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return out, nil
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, cert)
	}
}

func BuildReport(ctx context.Context, ch *Channel, staURL, ispb string, client *http.Client, now time.Time) Report {
	held := ch.Certificate()
	r := Report{Held: info(held), Expired: now.After(held.NotAfter)}
	r.DaysLeft = int(held.NotAfter.Sub(now).Hours() / 24)
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	base := strings.TrimRight(staURL, "/") + "/api/v1/download/pub/cert/"
	mine, err := fetchBundle(ctx, client, base+"participants/"+ispb)
	r.STAError = err
	for _, c := range mine {
		if c.SerialNumber.Cmp(held.SerialNumber) == 0 {
			r.ListedBySTA = true
		}
	}
	theirs, err := fetchBundle(ctx, client, base+"bacen")
	r.BacenError = err
	for _, c := range theirs {
		for _, u := range c.ExtKeyUsage {
			if u == x509.ExtKeyUsageServerAuth {
				r.Bacen = append(r.Bacen, info(c))
				break
			}
		}
	}
	return r
}

func (r Report) Render(w io.Writer) {
	state := "valid"
	if r.Expired {
		state = "EXPIRED"
	}
	fmt.Fprintf(w, "The wallet's channel certificate\n  subject    %s\n  issuer     %s\n  serial     %s\n  valid      %s to %s\n  state      %s, %d days left\n",
		r.Held.Subject, r.Held.Issuer, r.Held.Serial, r.Held.NotBefore.Format(time.RFC3339), r.Held.NotAfter.Format(time.RFC3339), state, r.DaysLeft)
	switch {
	case r.STAError != nil:
		fmt.Fprintf(w, "  STA        not asked: %v\n", r.STAError)
	case r.ListedBySTA:
		fmt.Fprintln(w, "  STA        active")
	default:
		fmt.Fprintln(w, "  STA        not in the list of active certificates")
	}
	fmt.Fprintln(w, "\nThe Bacen's active channel certificates (STA)")
	if r.BacenError != nil {
		fmt.Fprintf(w, "  not asked: %v\n", r.BacenError)
		return
	}
	if len(r.Bacen) == 0 {
		fmt.Fprintln(w, "  none published")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  SERIAL\tNOT AFTER\tSUBJECT")
	for _, c := range r.Bacen {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", c.Serial, c.NotAfter.Format("2006-01-02"), c.Subject)
	}
	tw.Flush()
}
