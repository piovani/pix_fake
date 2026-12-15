package sta_test

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

var (
	proponent    = sta.Operator{Name: "ana", Role: sta.RoleProponent, Token: "t-ana"}
	confirmer    = sta.Operator{Name: "bia", Role: sta.RoleConfirmation, Token: "t-bia"}
	otherConfirm = sta.Operator{Name: "caio", Role: sta.RoleConfirmation, Token: "t-caio"}
)

type env struct {
	t     *testing.T
	pki   *testpki.PKI
	clk   *clock
	store *memstore.Store
	svc   *sta.Service
}

func newEnv(t *testing.T, mutate ...func(*sta.Config)) *env {
	t.Helper()
	e := &env{t: t, pki: testpki.New(t), clk: &clock{now: testpki.T0}, store: memstore.New()}
	cfg := sta.Config{Env: "t", CAs: e.pki.CAs(), Operators: []sta.Operator{proponent, confirmer, otherConfirm}}
	for _, m := range mutate {
		m(&cfg)
	}
	svc, err := sta.New(e.store, cfg, e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return e
}

func (e *env) upload(code string, data []byte) (sta.Result, error) {
	return e.svc.Upload(context.Background(), code, data)
}

func (e *env) mustUpload(code string, s testpki.Spec) sta.Certificate {
	e.t.Helper()
	res, err := e.upload(code, e.pki.Issue(s).PEM)
	if err != nil {
		e.t.Fatalf("upload %s: %v", code, err)
	}
	return res.Certificate
}

func (e *env) get(serial string) sta.Certificate {
	e.t.Helper()
	c, err := e.store.GetCertificate(context.Background(), serial)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *env) sweep() sta.SweepResult {
	e.t.Helper()
	res, err := e.svc.Sweep(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func wantRule(t *testing.T, err error, rule string) {
	t.Helper()
	var rej *sta.Rejection
	if !errors.As(err, &rej) {
		t.Fatalf("err = %v, want a rejection by %q", err, rule)
	}
	if rej.Rule != rule || rej.Reason == "" {
		t.Fatalf("rejection = %+v, want rule %q with a reason", rej, rule)
	}
}

func wantKind(t *testing.T, err error, kind sta.Kind) {
	t.Helper()
	var e *sta.Error
	if !errors.As(err, &e) || e.Kind != kind {
		t.Fatalf("err = %v, want kind %d", err, kind)
	}
}

func mustCert(t *testing.T, pemText string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(pemText))
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
