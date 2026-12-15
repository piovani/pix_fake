package sta_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

var ctx = context.Background()

func TestAuthenticate(t *testing.T) {
	e := newEnv(t)
	if op, ok := e.svc.Authenticate("t-bia"); !ok || op.Name != "bia" || op.Role != sta.RoleConfirmation {
		t.Fatalf("known token = %+v, %v", op, ok)
	}
	for _, token := range []string{"", "nope", "t-bi", "t-bia "} {
		if _, ok := e.svc.Authenticate(token); ok {
			t.Fatalf("token %q was accepted", token)
		}
	}
}

func TestAllowedIPs(t *testing.T) {
	e := newEnv(t)
	for ip, want := range map[string]string{"10.0.0.9": "10.0.0.9", "192.168.1.77/24": "192.168.1.0/24", "2001:db8::1": "2001:db8::1"} {
		got, err := e.svc.AddIP(ctx, proponent, "99000001", ip)
		if err != nil || got != want {
			t.Fatalf("add %q = %q, %v; want %q", ip, got, err, want)
		}
	}
	ips, err := e.svc.IPs(ctx, "99000001")
	if want := []string{"10.0.0.9", "192.168.1.0/24", "2001:db8::1"}; err != nil || !reflect.DeepEqual(ips, want) {
		t.Fatalf("ips = %v, %v; want %v", ips, err, want)
	}
	if other, _ := e.svc.IPs(ctx, "99000002"); len(other) != 0 {
		t.Fatalf("another participant sees %v", other)
	}
	if err := e.svc.RemoveIP(ctx, confirmer, "99000001", "192.168.1.5/24"); err != nil {
		t.Fatalf("remove by an equivalent CIDR: %v", err)
	}
	if ips, _ := e.svc.IPs(ctx, "99000001"); len(ips) != 2 {
		t.Fatalf("ips after remove = %v", ips)
	}
}

func TestAllowedIPErrors(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.AddIP(ctx, proponent, "99000001", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.AddIP(ctx, proponent, "99000001", "10.0.0.1")
	wantKind(t, err, sta.KindConflict)
	for _, ip := range []string{"", "not-an-ip", "10.0.0.256", "10.0.0.0/33"} {
		_, err = e.svc.AddIP(ctx, proponent, "99000001", ip)
		wantKind(t, err, sta.KindInvalid)
		wantKind(t, e.svc.RemoveIP(ctx, proponent, "99000001", ip), sta.KindInvalid)
	}
	_, err = e.svc.AddIP(ctx, proponent, "9900", "10.0.0.1")
	wantKind(t, err, sta.KindInvalid)
	_, err = e.svc.IPs(ctx, "9900")
	wantKind(t, err, sta.KindInvalid)
	wantKind(t, e.svc.RemoveIP(ctx, proponent, "99000001", "10.0.0.2"), sta.KindNotFound)
	wantKind(t, e.svc.RemoveIP(ctx, proponent, "99000002", "10.0.0.1"), sta.KindNotFound)
}

func TestConnectionChangesAreAudited(t *testing.T) {
	e := newEnv(t)
	_, _ = e.svc.AddIP(ctx, proponent, "99000001", "10.0.0.1")
	_, _ = e.svc.AddIP(ctx, proponent, "99000001", "10.0.0.1")
	e.clk.Advance(time.Minute)
	_ = e.svc.RemoveIP(ctx, confirmer, "99000001", "10.0.0.1")
	_ = e.svc.RemoveIP(ctx, confirmer, "99000001", "10.0.0.1")

	log, err := e.svc.Audit(ctx, sta.AuditConnection)
	if err != nil || len(log) != 2 {
		t.Fatalf("audit = %+v, %v", log, err)
	}
	if a := log[0]; a.Action != "ip-added" || a.Actor != "ana" || a.ISPB != "99000001" || a.Subject != "10.0.0.1" || !a.At.Equal(testpki.T0) {
		t.Fatalf("first entry = %+v", a)
	}
	if a := log[1]; a.Action != "ip-removed" || a.Actor != "bia" || !a.At.Equal(testpki.T0.Add(time.Minute)) {
		t.Fatalf("second entry = %+v", a)
	}
	if certLog, _ := e.svc.Audit(ctx, sta.AuditCertificate); len(certLog) != 0 {
		t.Fatalf("connection changes leaked into the certificate log: %+v", certLog)
	}
}

func TestProposeAndApproveDeactivates(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	p, err := e.svc.Propose(ctx, proponent, c.Serial, "key leaked")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == 0 || p.Serial != c.Serial || p.ISPB != "99000002" || p.Proponent != "ana" || p.Justification != "key leaked" ||
		p.Status != sta.ProposalPending || !p.CreatedAt.Equal(testpki.T0) || p.DecidedAt != nil {
		t.Fatalf("proposal = %+v", p)
	}
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("a proposal alone deactivated the certificate")
	}

	e.clk.Advance(time.Hour)
	done, err := e.svc.Decide(ctx, confirmer, p.ID, true)
	if err != nil || done.Status != sta.ProposalApproved || done.DecidedBy != "bia" || done.DecidedAt == nil || !done.DecidedAt.Equal(e.clk.now) {
		t.Fatalf("decision = %+v, %v", done, err)
	}
	got := e.get(c.Serial)
	if got.Status != sta.StatusInactive || got.DeactivationReason != "proposal approved" || got.DeactivatedAt == nil || !got.DeactivatedAt.Equal(e.clk.now) {
		t.Fatalf("certificate = %+v", got)
	}
}

func TestProposeAndRejectKeepsTheCertificate(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	p, _ := e.svc.Propose(ctx, proponent, c.Serial, "")
	done, err := e.svc.Decide(ctx, confirmer, p.ID, false)
	if err != nil || done.Status != sta.ProposalRejected || done.DecidedBy != "bia" {
		t.Fatalf("decision = %+v, %v", done, err)
	}
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("a rejected proposal deactivated the certificate")
	}
	if again, err := e.svc.Propose(ctx, proponent, c.Serial, "again"); err != nil || again.ID == p.ID {
		t.Fatalf("a new proposal after a rejection = %+v, %v", again, err)
	}
}

func TestProponentCannotConfirm(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	p, _ := e.svc.Propose(ctx, confirmer, c.Serial, "")
	for _, approve := range []bool{true, false} {
		_, err := e.svc.Decide(ctx, proponent, p.ID, approve)
		wantKind(t, err, sta.KindForbidden)
	}
	if got, _ := e.svc.Proposals(ctx, sta.ProposalPending); len(got) != 1 {
		t.Fatalf("the proposal left the pending state: %+v", got)
	}
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("the certificate was deactivated")
	}
}

func TestSelfConfirmationIsRefused(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	p, _ := e.svc.Propose(ctx, confirmer, c.Serial, "")
	for _, approve := range []bool{true, false} {
		_, err := e.svc.Decide(ctx, confirmer, p.ID, approve)
		wantKind(t, err, sta.KindForbidden)
	}
	if e.get(c.Serial).Status != sta.StatusActive {
		t.Fatal("the certificate was deactivated")
	}
	if _, err := e.svc.Decide(ctx, otherConfirm, p.ID, true); err != nil {
		t.Fatalf("another confirmer: %v", err)
	}
}

func TestProposalErrors(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})

	_, err := e.svc.Propose(ctx, proponent, "ffff", "")
	wantKind(t, err, sta.KindNotFound)
	_, err = e.svc.Decide(ctx, confirmer, 99, true)
	wantKind(t, err, sta.KindNotFound)

	_, err = e.svc.Propose(ctx, proponent, c.Serial, strings.Repeat("a", 1001))
	wantKind(t, err, sta.KindInvalid)
	p, err := e.svc.Propose(ctx, proponent, c.Serial, strings.Repeat("é", 1000))
	if err != nil || len([]rune(p.Justification)) != 1000 {
		t.Fatalf("1000 characters = %v", err)
	}

	_, err = e.svc.Propose(ctx, otherConfirm, c.Serial, "")
	wantKind(t, err, sta.KindConflict)

	if _, err := e.svc.Decide(ctx, confirmer, p.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Decide(ctx, otherConfirm, p.ID, true)
	wantKind(t, err, sta.KindConflict)
	_, err = e.svc.Propose(ctx, proponent, c.Serial, "")
	wantKind(t, err, sta.KindConflict)
}

func TestApprovingAnAlreadyInactiveCertificate(t *testing.T) {
	e := newEnv(t)
	c := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, NotAfter: testpki.T0.AddDate(0, 0, 3)})
	p, _ := e.svc.Propose(ctx, proponent, c.Serial, "")
	e.clk.Advance(48 * time.Hour)
	e.sweep()
	deactivatedAt := *e.get(c.Serial).DeactivatedAt

	if _, err := e.svc.Decide(ctx, confirmer, p.ID, true); err != nil {
		t.Fatal(err)
	}
	got := e.get(c.Serial)
	if got.DeactivationReason != "expiry" || !got.DeactivatedAt.Equal(deactivatedAt) {
		t.Fatalf("the approval rewrote the deactivation: %+v", got)
	}
}

func TestProposalsFilterAndCertificateAuditLog(t *testing.T) {
	e := newEnv(t)
	a := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel})
	b := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing})
	pa, _ := e.svc.Propose(ctx, proponent, a.Serial, "")
	pb, _ := e.svc.Propose(ctx, proponent, b.Serial, "")
	_, _ = e.svc.Decide(ctx, confirmer, pa.ID, true)
	_, _ = e.svc.Decide(ctx, confirmer, pb.ID, false)

	for status, want := range map[string]int{"": 2, sta.ProposalApproved: 1, sta.ProposalRejected: 1, sta.ProposalPending: 0} {
		if got, err := e.svc.Proposals(ctx, status); err != nil || len(got) != want {
			t.Fatalf("proposals %q = %d, %v; want %d", status, len(got), err, want)
		}
	}

	log, _ := e.svc.Audit(ctx, sta.AuditCertificate)
	var got []string
	for _, entry := range log {
		got = append(got, entry.Actor+":"+entry.Action)
	}
	want := []string{
		"sta:uploaded", "sta:uploaded", "ana:deactivation-proposed", "ana:deactivation-proposed",
		"bia:deactivation-approved", "bia:deactivated", "bia:deactivation-rejected",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("log = %v\nwant  %v", got, want)
	}
	all, _ := e.svc.Audit(ctx, "")
	if len(all) != len(log) {
		t.Fatalf("unfiltered log has %d entries, certificate log %d", len(all), len(log))
	}
}
