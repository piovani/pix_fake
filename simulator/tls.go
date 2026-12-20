package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// tlsConfig is the client configuration the simulator uses toward the wallet: the operator certificate, the roots that sign the
// wallet's server certificate, and the host that certificate names. With none of the four settings given it is nil and the
// simulator dials in plain text, so it still runs against a wallet with mTLS off. A partial setting is an error: silently
// falling back to plain text would hide a misconfigured start.
func tlsConfig(cfg config) (*tls.Config, error) {
	if cfg.TLSCert == "" && cfg.TLSKey == "" && cfg.TLSRoots == "" && cfg.TLSServerName == "" {
		return nil, nil
	}
	if cfg.TLSCert == "" || cfg.TLSKey == "" || cfg.TLSRoots == "" {
		return nil, errors.New("SIM_WALLET_TLS_CERT, SIM_WALLET_TLS_KEY and SIM_WALLET_TLS_ROOTS are needed together")
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		return nil, fmt.Errorf("operator certificate: %w", err)
	}
	raw, err := os.ReadFile(cfg.TLSRoots)
	if err != nil {
		return nil, fmt.Errorf("roots: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("roots: %s holds no certificate", cfg.TLSRoots)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: roots, ServerName: cfg.TLSServerName, MinVersion: tls.VersionTLS12}, nil
}

// newHTTPClient is the client of the wallet's API Pix at pixAPI: with a TLS configuration it presents the certificate and
// calls with the bearer token the wallet issues for it (the API Pix requires one when it requires the certificate).
func newHTTPClient(tc *tls.Config, pixAPI string) *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.TLSClientConfig = tc
	var rt http.RoundTripper = otelhttp.NewTransport(base)
	if tc != nil {
		rt = newTokenTransport(rt, pixAPI)
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: rt}
}
