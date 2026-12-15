package control_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"pixfake/mock/sta/internal/control"
	"pixfake/mock/sta/internal/fault"
	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/seed"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

type rig struct {
	t       *testing.T
	pki     *testpki.PKI
	store   *memstore.Store
	svc     *sta.Service
	faults  *fault.Set
	now     time.Time
	handler http.Handler
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, pki: testpki.New(t), store: memstore.New(), faults: &fault.Set{}, now: testpki.T0}
	svc, err := sta.New(r.store, sta.Config{Env: "t", CAs: r.pki.CAs()}, func() time.Time { return r.now })
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	reseed := func(ctx context.Context) error { _, err := seed.Apply(ctx, r.store); return err }
	r.handler = control.New(r.store, svc, reseed, r.faults).Handler()
	return r
}

func (r *rig) do(method, path string, body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(body)))
	return rec
}

func mustParse(t *testing.T, pemText string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(pemText))
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (r *rig) upload(code string, s testpki.Spec) sta.Certificate {
	r.t.Helper()
	res, err := r.svc.Upload(context.Background(), code, r.pki.Issue(s).PEM)
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Certificate
}

func TestCertificatesListAndFilter(t *testing.T) {
	r := newRig(t)
	r.upload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	r.upload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: "99000003"})
	for path, want := range map[string]int{
		"/mock/certificates":                       2,
		"/mock/certificates?ispb=99000002":         1,
		"/mock/certificates?status=ativado":        2,
		"/mock/certificates?status=desativado":     0,
		"/mock/certificates?ispb=1&status=ativado": 0,
	} {
		rec := r.do("GET", path, nil)
		var body struct {
			Certificates []map[string]any `json:"certificates"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || len(body.Certificates) != want || body.Certificates == nil {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	rec := r.do("GET", "/mock/certificates?ispb=99000002", nil)
	var body struct {
		Certificates []map[string]any `json:"certificates"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if c := body.Certificates[0]; c["file_code"] != "CPIC" || c["status"] != "ativado" || c["serial"] == "" || c["pem"] != nil {
		t.Fatalf("certificate = %v", c)
	}
}

func TestResetEmptiesTheStoreLoadsTheSeedAndClearsFaults(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.upload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	_, _ = r.store.AddIP(ctx, "99000009", "10.9.9.9")
	_, _ = r.faults.Add(fault.Rule{Status: 503})

	if rec := r.do("POST", "/mock/reset", nil); rec.Code != 204 {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	if certs, _ := r.store.ListCertificates(ctx); len(certs) != 0 {
		t.Fatalf("certificates after reset: %d", len(certs))
	}
	if ips, _ := r.store.ListIPs(ctx, "99000009"); len(ips) != 0 {
		t.Fatalf("ips after reset: %v", ips)
	}
	for ispb, want := range seed.AllowedIPs {
		if got, _ := r.store.ListIPs(ctx, ispb); len(got) != len(want) {
			t.Fatalf("ips of %s after the seed = %v, want %v", ispb, got, want)
		}
	}
	if len(r.faults.List()) != 0 {
		t.Fatal("faults survived the reset")
	}
}

func TestResetReportsASeedFailure(t *testing.T) {
	r := newRig(t)
	failing := control.New(r.store, r.svc, func(context.Context) error { return errors.New("boom") }, r.faults).Handler()
	rec := httptest.NewRecorder()
	failing.ServeHTTP(rec, httptest.NewRequest("POST", "/mock/reset", nil))
	if rec.Code != 500 {
		t.Fatalf("reset = %d", rec.Code)
	}
}

func TestSweepEndpoint(t *testing.T) {
	r := newRig(t)
	r.upload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(30 * time.Hour)})
	r.now = r.now.Add(7 * time.Hour)
	rec := r.do("POST", "/mock/sweep", nil)
	var res sta.SweepResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != 200 || res.Deactivated != 1 {
		t.Fatalf("sweep = %d %s", rec.Code, rec.Body)
	}
	if rec := r.do("POST", "/mock/sweep", nil); rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"deactivated": 0`)) {
		t.Fatalf("second sweep = %d %s", rec.Code, rec.Body)
	}
}

func TestCRLEndpoint(t *testing.T) {
	r := newRig(t)
	c := r.upload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	revoked := r.pki.Issue(testpki.Spec{Kind: testpki.Channel}).Cert
	if rec := r.do("PUT", "/mock/crl", []byte("junk")); rec.Code != 422 {
		t.Fatalf("junk CRL = %d", rec.Code)
	}
	crl := r.pki.CRL(r.now, mustParse(t, c.PEM), revoked)
	if rec := r.do("PUT", "/mock/crl", crl); rec.Code != 204 {
		t.Fatalf("CRL = %d %s", rec.Code, rec.Body)
	}
	r.do("POST", "/mock/sweep", nil)
	rec := r.do("GET", "/mock/certificates?status=desativado", nil)
	if !bytes.Contains(rec.Body.Bytes(), []byte(c.Serial)) || !bytes.Contains(rec.Body.Bytes(), []byte("revoked")) {
		t.Fatalf("revoked certificate not deactivated: %s", rec.Body)
	}
}

func TestFaultsEndpoints(t *testing.T) {
	r := newRig(t)
	rec := r.do("POST", "/mock/faults", []byte(`{"status":503,"count":2}`))
	if rec.Code != 201 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	if rec := r.do("POST", "/mock/faults", []byte(`{"status":500}`)); rec.Code != 422 {
		t.Fatalf("invalid rule = %d", rec.Code)
	}
	if rec := r.do("POST", "/mock/faults", []byte(`{"bogus":1}`)); rec.Code != 400 {
		t.Fatalf("unknown field = %d", rec.Code)
	}
	if rec := r.do("GET", "/mock/faults", nil); rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"status": 503`)) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if rec := r.do("DELETE", "/mock/faults/1", nil); rec.Code != 204 {
		t.Fatalf("remove = %d", rec.Code)
	}
	if rec := r.do("DELETE", "/mock/faults/1", nil); rec.Code != 404 {
		t.Fatalf("remove again = %d", rec.Code)
	}
	if rec := r.do("DELETE", "/mock/faults/abc", nil); rec.Code != 404 {
		t.Fatalf("remove a bad id = %d", rec.Code)
	}
	r.do("POST", "/mock/faults", []byte(`{"delay_ms":1}`))
	if rec := r.do("DELETE", "/mock/faults", nil); rec.Code != 204 || len(r.faults.List()) != 0 {
		t.Fatalf("clear = %d", rec.Code)
	}
}

func TestUnknownControlEndpoint(t *testing.T) {
	r := newRig(t)
	if rec := r.do("GET", "/mock/nothing", nil); rec.Code != 404 {
		t.Fatalf("unknown = %d", rec.Code)
	}
}
