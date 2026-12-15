package sta

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	CodeChannel = "CPIC"
	CodeSigning = "CPIA"
	CodeQRCode  = "CQRC"
)

const (
	RulePEM             = "pem"
	RulePrivateKey      = "private-key"
	RuleSingle          = "single-certificate"
	RuleKey             = "key"
	RuleChain           = "chain"
	RuleUsage           = "usage"
	RuleSubject         = "subject"
	RuleEnvironment     = "environment"
	RuleDuplicateKey    = "duplicate-key"
	RuleDuplicateSerial = "duplicate-serial"
)

var (
	ispbOU    = regexp.MustCompile(`^ISPB-(\d{8})$`)
	commonRE  = regexp.MustCompile(`^.+ ([PT])\d{3}$`)
	forbidden = x509.KeyUsageDataEncipherment | x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageKeyAgreement
)

type Result struct {
	Message     string
	Certificate Certificate
}

func ValidFileCode(code string) bool {
	return code == CodeChannel || code == CodeSigning || code == CodeQRCode
}

func (s *Service) Upload(ctx context.Context, code string, data []byte) (Result, error) {
	if !ValidFileCode(code) {
		return Result{}, failf(KindInvalid, "unknown file code %q (use CPIC, CPIA or CQRC)", code)
	}
	cert, rej := parseSingle(data)
	if rej != nil {
		return Result{}, rej
	}
	now := s.now()
	for _, check := range []func() *Rejection{
		func() *Rejection { return checkKey(cert) },
		func() *Rejection { return s.checkChain(cert, now) },
		func() *Rejection { return checkUsage(code, cert) },
		func() *Rejection { return checkSubject(code, cert) },
		func() *Rejection { return s.checkEnvironment(code, cert) },
	} {
		if rej := check(); rej != nil {
			return Result{}, rej
		}
	}
	ispb, _ := ispbOf(cert)
	hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	c := Certificate{
		Serial:     cert.SerialNumber.Text(16),
		CA:         cert.Issuer.String(),
		ISPB:       ispb,
		FileCode:   code,
		Subject:    cert.Subject.String(),
		NotBefore:  cert.NotBefore,
		NotAfter:   cert.NotAfter,
		Status:     StatusAccepted,
		PublicKey:  cert.RawSubjectPublicKeyInfo,
		KeyHash:    hex.EncodeToString(hash[:]),
		PEM:        string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})),
		AcceptedAt: now,
		ActivateAt: now.Add(s.cfg.ActivationDelay),
		ChangedAt:  now,
	}
	message := MessageAccepted
	if s.cfg.ActivationDelay <= 0 {
		c.Status, c.ActivatedAt, message = StatusActive, &now, MessageActivated
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch err := s.store.InsertCertificate(ctx, c); {
	case errors.Is(err, ErrDuplicateKey):
		return Result{}, reject(RuleDuplicateKey, "the public key is already registered")
	case errors.Is(err, ErrDuplicateSerial):
		return Result{}, reject(RuleDuplicateSerial, "the certificate is already registered")
	case err != nil:
		return Result{}, err
	}
	if err := s.audit(ctx, AuditCertificate, "uploaded", "sta", ispb, c.Serial, code+" "+string(c.Status)); err != nil {
		return Result{}, err
	}
	return Result{Message: message, Certificate: c}, nil
}

func parseSingle(data []byte) (*x509.Certificate, *Rejection) {
	var blocks []*pem.Block
	rest := data
	for {
		if len(bytes.TrimSpace(rest)) == 0 {
			break
		}
		if !bytes.HasPrefix(bytes.TrimSpace(rest), []byte("-----BEGIN ")) {
			return nil, reject(RulePEM, "the file is not PEM: text outside the PEM blocks")
		}
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, reject(RulePEM, "the file is not valid PEM")
		}
		blocks = append(blocks, b)
	}
	if len(blocks) == 0 {
		return nil, reject(RulePEM, "the file is not PEM")
	}
	for _, b := range blocks {
		if strings.Contains(b.Type, "PRIVATE KEY") {
			return nil, reject(RulePrivateKey, "the file contains a private key; send the certificate only")
		}
	}
	for _, b := range blocks {
		if b.Type != "CERTIFICATE" {
			return nil, reject(RulePEM, "PEM block %q is not a CERTIFICATE", b.Type)
		}
	}
	if len(blocks) != 1 {
		return nil, reject(RuleSingle, "the file has %d certificates; send exactly one, with no chain", len(blocks))
	}
	cert, err := x509.ParseCertificate(blocks[0].Bytes)
	if err != nil {
		return nil, reject(RulePEM, "the certificate cannot be read: %v", err)
	}
	return cert, nil
}

func checkKey(cert *x509.Certificate) *Rejection {
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return reject(RuleKey, "the key must be RSA 2048 with exponent 65537")
	}
	if pub.N.BitLen() != 2048 || pub.E != 65537 {
		return reject(RuleKey, "the key must be RSA 2048 with exponent 65537, got %d bits and exponent %d", pub.N.BitLen(), pub.E)
	}
	return nil
}

func (s *Service) checkChain(cert *x509.Certificate, now time.Time) *Rejection {
	_, err := cert.Verify(x509.VerifyOptions{
		Roots: s.roots, Intermediates: s.intermediates, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return reject(RuleChain, "the certificate does not verify against the configured authorities: %v", err)
	}
	return nil
}

func checkUsage(code string, cert *x509.Certificate) *Rejection {
	var wantEKU []x509.ExtKeyUsage
	var needKU, noKU x509.KeyUsage
	var rule string
	switch code {
	case CodeChannel:
		needKU = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		wantEKU = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		rule = "digital signature and key encipherment, extended usage client authentication only"
	case CodeSigning:
		needKU, noKU = x509.KeyUsageDigitalSignature, x509.KeyUsageKeyEncipherment
		rule = "digital signature only, no extended key usage"
	case CodeQRCode:
		needKU = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		wantEKU = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		rule = "digital signature and key encipherment, extended usage server authentication only"
	}
	ku := cert.KeyUsage
	if cert.IsCA || ku&needKU != needKU || ku&(forbidden|noKU) != 0 ||
		!slices.Equal(cert.ExtKeyUsage, wantEKU) || len(cert.UnknownExtKeyUsage) != 0 {
		return reject(RuleUsage, "%s needs %s, and never data encipherment, key agreement or CA usages", code, rule)
	}
	return nil
}

func ispbOf(cert *x509.Certificate) (string, bool) {
	found := ""
	for _, ou := range cert.Subject.OrganizationalUnit {
		if m := ispbOU.FindStringSubmatch(ou); m != nil {
			if found != "" {
				return "", false
			}
			found = m[1]
		}
	}
	return found, found != ""
}

func checkSubject(code string, cert *x509.Certificate) *Rejection {
	if _, ok := ispbOf(cert); !ok {
		return reject(RuleSubject, "the subject needs exactly one OU=ISPB-nnnnnnnn")
	}
	if code != CodeQRCode {
		if !commonRE.MatchString(cert.Subject.CommonName) {
			return reject(RuleSubject, "the CN must end in a space, P or T, and three digits (for example 'Banco Alfa T001')")
		}
		return nil
	}
	if len(cert.DNSNames) == 0 {
		return reject(RuleSubject, "the QR code site certificate needs the host in the SAN")
	}
	for _, h := range cert.DNSNames {
		if strings.Contains(h, "*") {
			return reject(RuleSubject, "wildcard host %q is not accepted", h)
		}
	}
	if cert.Subject.CommonName != cert.DNSNames[0] {
		return reject(RuleSubject, "the CN %q must be the host in the SAN %q", cert.Subject.CommonName, cert.DNSNames[0])
	}
	return nil
}

func (s *Service) checkEnvironment(code string, cert *x509.Certificate) *Rejection {
	if code == CodeQRCode {
		for _, h := range cert.DNSNames {
			homologation := strings.HasSuffix(strings.SplitN(h, ".", 2)[0], "-h")
			if homologation != (s.cfg.Env == "t") {
				return reject(RuleEnvironment, "host %q does not fit the %s environment (the first label ends in -h only in homologation)", h, envName(s.cfg.Env))
			}
		}
		return nil
	}
	letter := commonRE.FindStringSubmatch(cert.Subject.CommonName)[1]
	if strings.ToLower(letter) != s.cfg.Env {
		return reject(RuleEnvironment, "the CN carries environment %s but this instance is %s", letter, envName(s.cfg.Env))
	}
	return nil
}

func envName(env string) string {
	if env == "p" {
		return "production (P)"
	}
	return "homologation (T)"
}
