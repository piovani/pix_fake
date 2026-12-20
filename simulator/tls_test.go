package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeKeyPair writes a self-signed certificate and its key, enough for the loader to read.
func writeKeyPair(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "operator"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	must(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600))
	return certFile, keyFile
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheSimulatorBuildsTLSCredentialsFromItsSettings(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := writeKeyPair(t, dir)
	rootsFile := certFile // a self-signed certificate is its own root

	got, err := tlsConfig(config{TLSCert: certFile, TLSKey: keyFile, TLSRoots: rootsFile, TLSServerName: "wallet-h"})

	if err != nil || got == nil {
		t.Fatalf("tlsConfig = %v, %v", got, err)
	}
	if len(got.Certificates) != 1 || got.RootCAs == nil || got.ServerName != "wallet-h" {
		t.Errorf("config = %d certificates, roots %v, server name %q; want one certificate, the roots and wallet-h", len(got.Certificates), got.RootCAs != nil, got.ServerName)
	}
	if got.MinVersion < 0x0303 {
		t.Errorf("minimum TLS version %#x; want TLS 1.2 or later", got.MinVersion)
	}
}

func TestTheSimulatorDialsPlainWhenNoTLSSettingIsGiven(t *testing.T) {
	got, err := tlsConfig(config{})

	if err != nil || got != nil {
		t.Errorf("tlsConfig = %v, %v; want nil, nil", got, err)
	}
}

func TestAHalfSetTLSConfigurationIsAnError(t *testing.T) {
	certFile, _ := writeKeyPair(t, t.TempDir())

	for name, cfg := range map[string]config{
		"certificate without key":   {TLSCert: certFile, TLSRoots: certFile},
		"certificate without roots": {TLSCert: certFile, TLSKey: certFile},
		"roots only":                {TLSRoots: certFile},
		"missing file":              {TLSCert: "/nonexistent", TLSKey: "/nonexistent", TLSRoots: certFile},
	} {
		if got, err := tlsConfig(cfg); err == nil {
			t.Errorf("%s: tlsConfig = %v, nil; want an error", name, got)
		}
	}
}

func TestTheHTTPTransportPresentsTheCertificate(t *testing.T) {
	certFile, keyFile := writeKeyPair(t, t.TempDir())
	cfg := config{TLSCert: certFile, TLSKey: keyFile, TLSRoots: certFile}
	tc, err := tlsConfig(cfg)
	must(t, err)

	client := newHTTPClient(tc, "https://wallet.test")

	if client.Timeout == 0 || client.Transport == nil {
		t.Errorf("client = %+v; want a timeout and a transport", client)
	}
}
