package pki

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"pixfake/mock/dict/internal/xmldsig"
)

// The ways a signature of the mock can be made wrong on demand.
const (
	FaultUnsigned = "unsigned" // the signature is removed
	FaultDigest   = "digest"   // a digest is altered
	FaultContent  = "content"  // the content changes after signing
	FaultSigner   = "signer"   // signed by a certificate nobody published
	FaultExpired  = "expired"  // signed by an expired certificate
)

var injected, _ = otel.Meter("pixfake/mock/dict/pki").Int64Counter("signature.faults",
	metric.WithDescription("signatures made wrong on demand"))

// Faults makes the next signatures of the mock wrong. It is set through the control API.
type Faults struct {
	mu    sync.Mutex
	kind  string
	count int
}

func (f *Faults) Set(kind string, count int) error {
	switch kind {
	case FaultUnsigned, FaultDigest, FaultContent, FaultSigner, FaultExpired:
	default:
		return fmt.Errorf("fault is one of unsigned, digest, content, signer and expired, not %q", kind)
	}
	if count < 1 {
		return fmt.Errorf("count is at least 1")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kind, f.count = kind, count
	return nil
}

func (f *Faults) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kind, f.count = "", 0
}

func (f *Faults) next() string {
	if f == nil {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.count == 0 {
		return ""
	}
	f.count--
	return f.kind
}

var (
	signatureElement = regexp.MustCompile(`(?s)<ds:Signature[ >].*</ds:Signature>`)
	digestValue      = regexp.MustCompile(`<ds:DigestValue>(.)`)
)

// Sign signs doc with key and cert, or, if a fault is waiting, signs it wrong in that way.
func (f *Faults) Sign(doc []byte, layout xmldsig.Layout, key *rsa.PrivateKey, cert *x509.Certificate) ([]byte, error) {
	kind := f.next()
	if kind != "" {
		injected.Add(context.Background(), 1, metric.WithAttributes(attribute.String("fault", kind)))
	}
	switch kind {
	case FaultUnsigned:
		return doc, nil
	case FaultSigner, FaultExpired:
		var err error
		if key, cert, err = stranger(kind == FaultExpired); err != nil {
			return nil, err
		}
	}
	out, err := xmldsig.Sign(doc, layout, key, cert)
	if err != nil {
		return nil, err
	}
	switch kind {
	case FaultDigest:
		loc := digestValue.FindSubmatchIndex(out)
		if loc != nil {
			replacement := byte('A')
			if out[loc[2]] == replacement {
				replacement = 'B'
			}
			out[loc[2]] = replacement
		}
	case FaultContent:
		// white space inside a signed element changes what was digested and keeps the document readable
		before := []byte("</Document>")
		if !layout.SPI {
			before = []byte("<ds:Signature")
		}
		out = bytes.Replace(out, before, append([]byte(" "), before...), 1)
	}
	return out, nil
}

// stranger makes a self-signed pair that no list has.
func stranger(expired bool) (*rsa.PrivateKey, *x509.Certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "nobody"},
		NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	if expired {
		tmpl.NotAfter = now.Add(-24 * time.Hour)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return key, cert, err
}

// ServeHTTP is the control of the faults: POST {"fault": "digest", "count": 1} sets one, DELETE removes it.
func (f *Faults) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodDelete:
		f.Clear()
	case http.MethodPost:
		var in struct {
			Fault string `json:"fault"`
			Count int    `json:"count"`
		}
		err := json.NewDecoder(io.LimitReader(req.Body, 1<<10)).Decode(&in)
		if err == nil {
			err = f.Set(in.Fault, in.Count)
		}
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
