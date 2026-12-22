package scenarios

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"pixfake/simulator/internal/xmldsig"
)

// The names scripts/pki-seed.sh gives each participant's certificates.
var certNames = map[string]string{walletISPB: "wallet", alfa: "alfa", beta: "beta"}

// DICT reaches the DICT as one of the participants. With PKIDir (the mocks in PKI mode) a call goes to APIURL with the
// participant's certificates and a signed body; without it, to URL.
type DICT struct {
	URL, APIURL, PKIDir, ServerName string
}

// Call calls the business API; path starts at /api/v2.
func (d DICT) Call(ctx context.Context, method, path string, body []byte, ispb string) (int, []byte, error) {
	base, client := d.URL, http.DefaultClient
	if d.PKIDir != "" {
		var sign func([]byte) ([]byte, error)
		var err error
		if client, sign, err = d.participant(ispb); err != nil {
			return 0, nil, err
		}
		if base = d.APIURL; len(body) > 0 {
			if body, err = sign(body); err != nil {
				return 0, nil, err
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Participant-ISPB", ispb)
	req.Header.Set("PI-RequestingParticipant", ispb)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/xml")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, out, err
}

func (d DICT) participant(ispb string) (*http.Client, func([]byte) ([]byte, error), error) {
	name, ok := certNames[ispb]
	if !ok {
		return nil, nil, fmt.Errorf("there are no certificates for the participant %s", ispb)
	}
	file := func(dir, f string) string { return filepath.Join(d.PKIDir, dir, f) }
	pia, err := tls.LoadX509KeyPair(file("certs", name+"-pia.pem"), file("keys", name+"-pia.key"))
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(pia.Certificate[0])
	if err != nil {
		return nil, nil, err
	}
	key, ok := pia.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("the signing key of %s is not RSA", ispb)
	}
	pic, err := tls.LoadX509KeyPair(file("certs", name+"-pic.pem"), file("keys", name+"-pic.key"))
	if err != nil {
		return nil, nil, err
	}
	root, err := os.ReadFile(filepath.Join(d.PKIDir, "root.pem"))
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(root)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: d.ServerName, Certificates: []tls.Certificate{pic}}}}
	return client, func(body []byte) ([]byte, error) { return xmldsig.Sign(body, xmldsig.DICT, key, cert) }, nil
}
