package sta_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

func TestSweepActivatesAfterTheDelay(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = 2 * time.Hour })
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})

	e.clk.Advance(2*time.Hour - time.Second)
	if res := e.sweep(); res != (sta.SweepResult{}) {
		t.Fatalf("sweep before the delay = %+v", res)
	}
	if got := e.get(c.Serial); got.Status != sta.StatusAccepted || got.ActivatedAt != nil {
		t.Fatalf("before the delay = %+v", got)
	}

	e.clk.Advance(time.Second)
	if res := e.sweep(); res != (sta.SweepResult{Activated: 1}) {
		t.Fatalf("sweep at the delay = %+v", res)
	}
	got := e.get(c.Serial)
	if got.Status != sta.StatusActive || got.ActivatedAt == nil || !got.ActivatedAt.Equal(e.clk.now) || !got.ChangedAt.Equal(e.clk.now) {
		t.Fatalf("after the delay = %+v", got)
	}
}

func TestSeveralCertificatesAreActiveAtOnce(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	a := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	e.clk.Advance(30 * time.Minute)
	b := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	s := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: "99000002"})
	e.clk.Advance(time.Hour)
	if res := e.sweep(); res.Activated != 3 {
		t.Fatalf("sweep = %+v", res)
	}
	active, err := e.svc.Certificates(context.Background(), "99000002", sta.StatusActive)
	if err != nil || len(active) != 3 {
		t.Fatalf("active = %d, %v", len(active), err)
	}
	for _, c := range []sta.Certificate{a, b, s} {
		if e.get(c.Serial).Status != sta.StatusActive {
			t.Fatalf("%s is not active", c.Serial)
		}
	}
}

func TestSweepDeactivates24HoursBeforeNotAfter(t *testing.T) {
	e := newEnv(t)
	notAfter := testpki.T0.Add(72 * time.Hour)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: notAfter})

	e.clk.now = notAfter.Add(-24*time.Hour - time.Second)
	if res := e.sweep(); res != (sta.SweepResult{}) {
		t.Fatalf("sweep one second early = %+v", res)
	}
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("deactivated one second early")
	}

	e.clk.now = notAfter.Add(-24 * time.Hour)
	if res := e.sweep(); res != (sta.SweepResult{Deactivated: 1}) {
		t.Fatalf("sweep at 24 hours = %+v", res)
	}
	got := e.get(c.Serial)
	if got.Status != sta.StatusInactive || got.DeactivationReason != "expiry" || got.DeactivatedAt == nil || !got.DeactivatedAt.Equal(e.clk.now) {
		t.Fatalf("after the rule = %+v", got)
	}
}

func TestSweepDeactivatesAnAcceptedCertificateThatNeverActivated(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = 7 * 24 * time.Hour })
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(5 * 24 * time.Hour)})
	e.clk.Advance(5*24*time.Hour - 24*time.Hour)
	if res := e.sweep(); res != (sta.SweepResult{Deactivated: 1}) {
		t.Fatalf("sweep = %+v", res)
	}
	if got := e.get(c.Serial); got.Status != sta.StatusInactive || got.ActivatedAt != nil {
		t.Fatalf("stored = %+v", got)
	}
}

func TestDeactivationLeadIsConfigurable(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.DeactivateBefore = time.Minute })
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(10 * time.Minute)})
	e.clk.Advance(9*time.Minute - time.Second)
	e.sweep()
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("deactivated before the lead")
	}
	e.clk.Advance(time.Second)
	e.sweep()
	if e.get(c.Serial).Status != sta.StatusInactive {
		t.Fatal("still active at the lead")
	}
}

func TestSweepAppliesAStoredCRL(t *testing.T) {
	e := newEnv(t)
	revoked := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	kept := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	issued := e.pki.Issue(testpki.Spec{Kind: testpki.Signing})
	if _, err := e.upload(sta.CodeSigning, issued.PEM); err != nil {
		t.Fatal(err)
	}

	crl := e.pki.CRL(e.clk.now, mustCert(t, revoked.PEM), issued.Cert)
	if err := e.svc.LoadCRL(context.Background(), crl); err != nil {
		t.Fatal(err)
	}
	if e.get(revoked.Serial).Status != sta.StatusActive {
		t.Fatal("loading the CRL deactivated by itself; only the sweep may")
	}
	if res := e.sweep(); res != (sta.SweepResult{Deactivated: 2}) {
		t.Fatalf("sweep = %+v", res)
	}
	got := e.get(revoked.Serial)
	if got.Status != sta.StatusInactive || got.DeactivationReason != "revoked" {
		t.Fatalf("revoked = %+v", got)
	}
	if e.get(kept.Serial).Status != sta.StatusActive {
		t.Fatal("a certificate that is not in the CRL was deactivated")
	}
}

func TestSweepReadsTheConfiguredCRLFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crl.pem")
	e := newEnv(t, func(c *sta.Config) { c.CRLPath = path })
	a := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	b := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})

	if res := e.sweep(); res != (sta.SweepResult{}) {
		t.Fatalf("sweep with no CRL file = %+v", res)
	}
	if err := os.WriteFile(path, e.pki.CRL(e.clk.now, mustCert(t, b.PEM)), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := e.sweep(); res != (sta.SweepResult{Deactivated: 1}) {
		t.Fatalf("sweep = %+v", res)
	}
	if e.get(b.Serial).Status != sta.StatusInactive || e.get(a.Serial).Status != sta.StatusActive {
		t.Fatal("the CRL file revoked the wrong certificate")
	}
}

func TestInvalidCRLsAreRefusedAndDoNotStopTheSweep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crl.pem")
	e := newEnv(t, func(c *sta.Config) { c.CRLPath = path })
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(30 * time.Hour)})

	foreign := testpki.NewOther(t).CRL(e.clk.now, mustCert(t, c.PEM))
	for name, data := range map[string][]byte{"garbage": []byte("x"), "signed by another authority": foreign, "a certificate": []byte(c.PEM)} {
		if err := e.svc.LoadCRL(context.Background(), data); err == nil {
			t.Fatalf("%s: the CRL was accepted", name)
		} else {
			wantKind(t, err, sta.KindInvalid)
		}
	}

	if err := os.WriteFile(path, foreign, 0o600); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(7 * time.Hour)
	res, err := e.svc.Sweep(context.Background())
	if err == nil {
		t.Fatal("a CRL file signed by another authority raised no error")
	}
	if res.Deactivated != 1 || e.get(c.Serial).DeactivationReason != "expiry" {
		t.Fatalf("the sweep did not go on: %+v, %+v", res, e.get(c.Serial))
	}
}

func TestSweepTwiceChangesNothing(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	revoked := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(30 * time.Hour)})
	e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing})
	if err := e.svc.LoadCRL(context.Background(), e.pki.CRL(e.clk.now, mustCert(t, revoked.PEM))); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(7 * time.Hour)

	first := e.sweep()
	if first != (sta.SweepResult{Activated: 1, Deactivated: 2}) {
		t.Fatalf("first sweep = %+v", first)
	}
	before, _ := e.store.ListCertificates(context.Background())
	auditBefore, _ := e.store.ListAudit(context.Background())

	e.clk.Advance(time.Minute)
	if second := e.sweep(); second != (sta.SweepResult{}) {
		t.Fatalf("second sweep = %+v", second)
	}
	after, _ := e.store.ListCertificates(context.Background())
	auditAfter, _ := e.store.ListAudit(context.Background())
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(auditBefore, auditAfter) {
		t.Fatalf("the second sweep changed the data:\n%+v\n%+v", before, after)
	}
}

func TestSweepIsAudited(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.Add(30 * time.Hour)})
	e.clk.Advance(time.Hour)
	e.sweep()
	e.clk.Advance(6 * time.Hour)
	e.sweep()
	log, _ := e.svc.Audit(context.Background(), sta.AuditCertificate)
	var actions []string
	for _, a := range log {
		if a.Subject != c.Serial || a.Actor == "" {
			t.Fatalf("entry = %+v", a)
		}
		actions = append(actions, a.Actor+":"+a.Action)
	}
	if want := []string{"sta:uploaded", "system:activated", "system:deactivated"}; !reflect.DeepEqual(actions, want) {
		t.Fatalf("actions = %v, want %v", actions, want)
	}
}

func TestCertificatesFilter(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000003"})
	ctx := context.Background()
	for _, tc := range []struct {
		ispb   string
		status sta.Status
		want   int
	}{{"", "", 2}, {"99000002", "", 1}, {"", sta.StatusAccepted, 2}, {"", sta.StatusActive, 0}, {"99000009", "", 0}} {
		got, err := e.svc.Certificates(ctx, tc.ispb, tc.status)
		if err != nil || len(got) != tc.want {
			t.Fatalf("filter %+v = %d, %v", tc, len(got), err)
		}
	}
}
