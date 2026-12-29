package pki

import (
	"crypto/x509"
	"errors"
	"testing"
)

func TestIssueCLICertificate(t *testing.T) {
	w := newWorld(t)
	o := opts(CLI)

	cert := w.must(t, o)

	if len(cert.URIs) != 1 || cert.URIs[0].String() != o.Principal {
		t.Errorf("URI SANs = %v; want exactly %s", cert.URIs, o.Principal)
	}
	if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("extended key usage = %v; want client authentication", cert.ExtKeyUsage)
	}
	if cert.KeyUsage != x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment {
		t.Errorf("key usage = %v; want digital signature and key encipherment", cert.KeyUsage)
	}
	for _, ou := range cert.Subject.OrganizationalUnit {
		if len(ou) >= 9 && ou[:9] == "SISBACEN-" {
			t.Errorf("a client certificate carries %q; it is not a participant", ou)
		}
	}
	if err := Check(cert, CLI, w.roots, w.inters, now); err != nil {
		t.Errorf("Check as CLI: %v", err)
	}
	if got, ok := PrincipalOf(cert); !ok || got != o.Principal {
		t.Errorf("PrincipalOf = %q, %v; want %q", got, ok, o.Principal)
	}
}

func TestCLIAndPICDoNotVerifyAsEachOther(t *testing.T) {
	w := newWorld(t)
	cli, pic := w.must(t, opts(CLI)), w.must(t, opts(PIC))

	if err := Check(cli, PIC, w.roots, w.inters, now); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("a CERTCLI checked as CERTPIC: %v; want ErrWrongPurpose", err)
	}
	if err := Check(pic, CLI, w.roots, w.inters, now); !errors.Is(err, ErrWrongPurpose) {
		t.Errorf("a CERTPIC checked as CERTCLI: %v; want ErrWrongPurpose", err)
	}
	if _, ok := PrincipalOf(pic); ok {
		t.Error("a CERTPIC names a principal")
	}
}

func TestCLIRequiresAWellFormedPrincipal(t *testing.T) {
	w := newWorld(t)
	for name, principal := range map[string]string{
		"empty":             "",
		"another kind":      "urn:pixfake:other:x",
		"not a uuid":        "urn:pixfake:customer:not-a-uuid",
		"extra path":        "urn:pixfake:customer:0a1b2c3d-0001-4000-8000-000000000001/x",
		"another scheme":    "https://example.com/customer/0a1b2c3d-0001-4000-8000-000000000001",
		"operator caps":     "urn:pixfake:operator:Simulator",
		"operator too long": "urn:pixfake:operator:a1234567890123456789012345678901",
	} {
		o := opts(CLI)
		o.Principal = principal
		if _, err := w.issue(t, o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %q gave %v; want ErrInvalid", name, principal, err)
		}
	}
	o := opts(CLI)
	o.Principal = "urn:pixfake:operator:simulator"
	if _, err := w.issue(t, o); err != nil {
		t.Errorf("an operator principal: %v", err)
	}
}

func TestOnlyCLICarriesAURISAN(t *testing.T) {
	w := newWorld(t)
	for _, p := range Purposes {
		if p == CLI {
			continue
		}
		if cert := w.must(t, opts(p)); len(cert.URIs) != 0 {
			t.Errorf("%s certificate carries URI SANs %v", p, cert.URIs)
		}
		o := opts(p)
		o.Principal = "urn:pixfake:operator:simulator"
		if _, err := w.issue(t, o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s with a principal gave %v; want ErrInvalid", p, err)
		}
	}
}
