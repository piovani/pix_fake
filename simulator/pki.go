package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"pixfake/simulator/internal/xmldsig"
)

// The names scripts/pki-seed.sh gives each participant's certificates.
var certNames = map[string]string{"99000001": "wallet", "99000002": "alfa", "99000003": "beta"}

// dictCall sends a signed or plain request to the DICT as a participant. With PKI off it is a plain request.
func (s *sim) dictCall(ctx context.Context, path string, body []byte, ispb string) (int, []byte, error) {
	header := map[string]string{"Content-Type": "application/xml", "X-Participant-ISPB": ispb}
	if s.cfg.PKIDir == "" {
		return s.call(ctx, http.MethodPost, s.cfg.DICT+path, body, header)
	}
	name, ok := certNames[ispb]
	if !ok {
		return 0, nil, fmt.Errorf("there are no certificates for the participant %s", ispb)
	}
	file := func(dir, f string) string { return filepath.Join(s.cfg.PKIDir, dir, f) }
	pia, err := tls.LoadX509KeyPair(file("certs", name+"-pia.pem"), file("keys", name+"-pia.key"))
	if err != nil {
		return 0, nil, err
	}
	cert, err := x509.ParseCertificate(pia.Certificate[0])
	if err != nil {
		return 0, nil, err
	}
	key, ok := pia.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return 0, nil, fmt.Errorf("the signing key of %s is not RSA", ispb)
	}
	if body, err = xmldsig.Sign(body, xmldsig.DICT, key, cert); err != nil {
		return 0, nil, err
	}
	pic, err := tls.LoadX509KeyPair(file("certs", name+"-pic.pem"), file("keys", name+"-pic.key"))
	if err != nil {
		return 0, nil, err
	}
	root, err := os.ReadFile(filepath.Join(s.cfg.PKIDir, "root.pem"))
	if err != nil {
		return 0, nil, err
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(root)
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: s.cfg.DICTServerName, Certificates: []tls.Certificate{pic}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.DICTAPI+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, out, err
}

// certificates lists what the STA holds, with the deactivation proposals.
func (s *sim) certificates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	var out struct {
		Certificates json.RawMessage `json:"certificates"`
		Proposals    json.RawMessage `json:"proposals"`
	}
	// each answer is an object with one of the two fields
	for _, read := range []struct{ path, token string }{
		{"/mock/certificates", ""},
		{"/spbweb/api/v1/deactivation-proposals", s.cfg.STAProponent},
	} {
		code, body, err := s.call(ctx, http.MethodGet, s.cfg.STA+read.path, nil, bearer(read.token))
		if err == nil && code == http.StatusOK {
			err = json.Unmarshal(body, &out)
		}
		if err != nil || code != http.StatusOK {
			fail(w, http.StatusBadGateway, fmt.Errorf("the STA answered %d: %v", code, err))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func bearer(token string) map[string]string {
	if token == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
}

// propose asks for the deactivation of a certificate, as the proponent.
func (s *sim) propose(w http.ResponseWriter, r *http.Request) {
	s.sta(w, r, "/spbweb/api/v1/certificates/"+url.PathEscape(r.PathValue("serial"))+"/deactivation-proposals", s.cfg.STAProponent)
}

// decide approves or rejects a proposal, as the operator that confirms.
func (s *sim) decide(w http.ResponseWriter, r *http.Request) {
	verb := r.PathValue("verb")
	if verb != "approve" && verb != "reject" {
		fail(w, http.StatusNotFound, fmt.Errorf("unknown decision %q", verb))
		return
	}
	s.sta(w, r, "/spbweb/api/v1/deactivation-proposals/"+url.PathEscape(r.PathValue("id"))+"/"+verb, s.cfg.STAConfirmer)
}

func (s *sim) sta(w http.ResponseWriter, r *http.Request, path, token string) {
	ctx, cancel := ctxFor(r)
	defer cancel()
	in, _ := io.ReadAll(io.LimitReader(r.Body, 1<<12))
	if len(in) == 0 {
		in = []byte("{}")
	}
	code, out, err := s.call(ctx, http.MethodPost, s.cfg.STA+path, in, bearer(token))
	if err != nil {
		fail(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(out)
}
