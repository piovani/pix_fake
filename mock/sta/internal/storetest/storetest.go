package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
)

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func cert(serial, keyHash string, accepted time.Time) sta.Certificate {
	return sta.Certificate{
		Serial: serial, CA: "CN=AC Exemplo", ISPB: "99000001", FileCode: sta.CodeChannel, Subject: "CN=Banco Alfa T001",
		NotBefore: t0.Add(-time.Hour), NotAfter: t0.AddDate(1, 0, 0), Status: sta.StatusAccepted,
		PublicKey: []byte{1, 2, 3}, KeyHash: keyHash, PEM: "pem-" + serial,
		AcceptedAt: accepted, ActivateAt: accepted.Add(time.Hour), ChangedAt: accepted,
	}
}

func same(t *testing.T, got, want sta.Certificate) {
	t.Helper()
	times := func(c *sta.Certificate) []any {
		var out []any
		for _, p := range []*time.Time{c.ActivatedAt, c.DeactivatedAt} {
			if p == nil {
				out = append(out, nil)
			} else {
				out = append(out, p.UTC())
			}
		}
		return append(out, c.NotBefore.UTC(), c.NotAfter.UTC(), c.AcceptedAt.UTC(), c.ActivateAt.UTC(), c.ChangedAt.UTC())
	}
	gt, wt := times(&got), times(&want)
	got.ActivatedAt, got.DeactivatedAt, want.ActivatedAt, want.DeactivatedAt = nil, nil, nil, nil
	got.NotBefore, got.NotAfter, got.AcceptedAt, got.ActivateAt, got.ChangedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	want.NotBefore, want.NotAfter, want.AcceptedAt, want.ActivateAt, want.ChangedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gt, wt) {
		t.Fatalf("certificate = %+v %v\nwant          %+v %v", got, gt, want, wt)
	}
}

func Run(t *testing.T, open func(t *testing.T) sta.Store) {
	ctx := context.Background()
	tests := map[string]func(t *testing.T, s sta.Store){
		"certificate round trip": func(t *testing.T, s sta.Store) {
			want := cert("a1", "k1", t0)
			if err := s.InsertCertificate(ctx, want); err != nil {
				t.Fatal(err)
			}
			got, err := s.GetCertificate(ctx, "a1")
			if err != nil {
				t.Fatal(err)
			}
			same(t, got, want)
		},
		"duplicate public key": func(t *testing.T, s sta.Store) {
			if err := s.InsertCertificate(ctx, cert("a1", "k1", t0)); err != nil {
				t.Fatal(err)
			}
			if err := s.InsertCertificate(ctx, cert("a2", "k1", t0)); !errors.Is(err, sta.ErrDuplicateKey) {
				t.Fatalf("err = %v, want ErrDuplicateKey", err)
			}
		},
		"the same certificate twice is a duplicate key": func(t *testing.T, s sta.Store) {
			if err := s.InsertCertificate(ctx, cert("a1", "k1", t0)); err != nil {
				t.Fatal(err)
			}
			if err := s.InsertCertificate(ctx, cert("a1", "k1", t0)); !errors.Is(err, sta.ErrDuplicateKey) {
				t.Fatalf("err = %v, want ErrDuplicateKey", err)
			}
		},
		"duplicate serial": func(t *testing.T, s sta.Store) {
			if err := s.InsertCertificate(ctx, cert("a1", "k1", t0)); err != nil {
				t.Fatal(err)
			}
			if err := s.InsertCertificate(ctx, cert("a1", "k2", t0)); !errors.Is(err, sta.ErrDuplicateSerial) {
				t.Fatalf("err = %v, want ErrDuplicateSerial", err)
			}
		},
		"missing certificate": func(t *testing.T, s sta.Store) {
			if _, err := s.GetCertificate(ctx, "zz"); !errors.Is(err, sta.ErrNotFound) {
				t.Fatalf("get err = %v", err)
			}
			if err := s.UpdateCertificate(ctx, cert("zz", "k", t0)); !errors.Is(err, sta.ErrNotFound) {
				t.Fatalf("update err = %v", err)
			}
		},
		"update certificate": func(t *testing.T, s sta.Store) {
			c := cert("a1", "k1", t0)
			if err := s.InsertCertificate(ctx, c); err != nil {
				t.Fatal(err)
			}
			at := t0.Add(2 * time.Hour)
			c.Status, c.ActivatedAt, c.DeactivatedAt, c.DeactivationReason, c.ChangedAt = sta.StatusInactive, &at, &at, "expiry", at
			if err := s.UpdateCertificate(ctx, c); err != nil {
				t.Fatal(err)
			}
			got, _ := s.GetCertificate(ctx, "a1")
			same(t, got, c)
		},
		"certificates are listed by acceptance then serial": func(t *testing.T, s sta.Store) {
			for _, c := range []sta.Certificate{cert("c", "k3", t0.Add(time.Hour)), cert("b", "k2", t0), cert("a", "k1", t0)} {
				if err := s.InsertCertificate(ctx, c); err != nil {
					t.Fatal(err)
				}
			}
			list, err := s.ListCertificates(ctx)
			if err != nil || len(list) != 3 || list[0].Serial != "a" || list[1].Serial != "b" || list[2].Serial != "c" {
				t.Fatalf("list = %+v, %v", list, err)
			}
		},
		"allowed IPs": func(t *testing.T, s sta.Store) {
			for ip, want := range map[string]bool{"10.0.0.2": true, "10.0.0.1": true, "10.0.0.3": true} {
				if got, err := s.AddIP(ctx, "99000001", ip); err != nil || got != want {
					t.Fatalf("add %q = %v, %v", ip, got, err)
				}
			}
			if again, _ := s.AddIP(ctx, "99000001", "10.0.0.1"); again {
				t.Fatal("adding twice reported a change")
			}
			if got, _ := s.ListIPs(ctx, "99000001"); !reflect.DeepEqual(got, []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}) {
				t.Fatalf("ips = %q", got)
			}
			if other, _ := s.ListIPs(ctx, "99000002"); other == nil || len(other) != 0 {
				t.Fatalf("other participant = %#v, want an empty list", other)
			}
			if removed, _ := s.RemoveIP(ctx, "99000001", "10.0.0.1"); !removed {
				t.Fatal("remove reported no change")
			}
			if removed, _ := s.RemoveIP(ctx, "99000001", "10.0.0.1"); removed {
				t.Fatal("removing twice reported a change")
			}
		},
		"proposals": func(t *testing.T, s sta.Store) {
			p, err := s.InsertProposal(ctx, sta.Proposal{Serial: "a1", ISPB: "99000001", Proponent: "ana", Justification: "lost", Status: sta.ProposalPending, CreatedAt: t0})
			if err != nil || p.ID != 1 {
				t.Fatalf("insert = %+v, %v", p, err)
			}
			second, _ := s.InsertProposal(ctx, sta.Proposal{Serial: "a2", ISPB: "99000001", Proponent: "ana", Status: sta.ProposalPending, CreatedAt: t0})
			if second.ID != 2 {
				t.Fatalf("second id = %d", second.ID)
			}
			at := t0.Add(time.Minute)
			p.Status, p.DecidedBy, p.DecidedAt = sta.ProposalApproved, "bia", &at
			if err := s.UpdateProposal(ctx, p); err != nil {
				t.Fatal(err)
			}
			got, err := s.GetProposal(ctx, 1)
			if err != nil || got.Status != sta.ProposalApproved || got.DecidedBy != "bia" || got.DecidedAt == nil || !got.DecidedAt.Equal(at) ||
				got.Justification != "lost" || !got.CreatedAt.Equal(t0) {
				t.Fatalf("get = %+v, %v", got, err)
			}
			list, _ := s.ListProposals(ctx)
			if len(list) != 2 || list[0].ID != 1 || list[1].ID != 2 || list[1].DecidedAt != nil {
				t.Fatalf("list = %+v", list)
			}
			if _, err := s.GetProposal(ctx, 9); !errors.Is(err, sta.ErrNotFound) {
				t.Fatalf("get missing err = %v", err)
			}
			if err := s.UpdateProposal(ctx, sta.Proposal{ID: 9}); !errors.Is(err, sta.ErrNotFound) {
				t.Fatalf("update missing err = %v", err)
			}
		},
		"audit log": func(t *testing.T, s sta.Store) {
			for _, a := range []string{"one", "two"} {
				if err := s.AppendAudit(ctx, sta.AuditEntry{At: t0, Kind: sta.AuditConnection, Action: a, Actor: "ana", ISPB: "99000001", Subject: "10.0.0.1", Detail: "d"}); err != nil {
					t.Fatal(err)
				}
			}
			list, err := s.ListAudit(ctx)
			if err != nil || len(list) != 2 || list[0].Action != "one" || list[1].Action != "two" || list[0].ID >= list[1].ID ||
				!list[0].At.Equal(t0) || list[0].Kind != sta.AuditConnection || list[0].Detail != "d" {
				t.Fatalf("list = %+v, %v", list, err)
			}
		},
		"crl": func(t *testing.T, s sta.Store) {
			if _, err := s.GetCRL(ctx); !errors.Is(err, sta.ErrNotFound) {
				t.Fatalf("empty err = %v", err)
			}
			for _, v := range []string{"first", "second"} {
				if err := s.SetCRL(ctx, []byte(v)); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := s.GetCRL(ctx); err != nil || string(got) != "second" {
				t.Fatalf("crl = %q, %v", got, err)
			}
		},
		"reset": func(t *testing.T, s sta.Store) {
			_ = s.InsertCertificate(ctx, cert("a1", "k1", t0))
			_, _ = s.AddIP(ctx, "99000001", "10.0.0.1")
			_, _ = s.InsertProposal(ctx, sta.Proposal{Serial: "a1", Status: sta.ProposalPending, CreatedAt: t0})
			_ = s.AppendAudit(ctx, sta.AuditEntry{At: t0})
			_ = s.SetCRL(ctx, []byte("x"))
			if err := s.Reset(ctx); err != nil {
				t.Fatal(err)
			}
			certs, _ := s.ListCertificates(ctx)
			ips, _ := s.ListIPs(ctx, "99000001")
			props, _ := s.ListProposals(ctx)
			audit, _ := s.ListAudit(ctx)
			_, crlErr := s.GetCRL(ctx)
			if len(certs)+len(ips)+len(props)+len(audit) != 0 || !errors.Is(crlErr, sta.ErrNotFound) {
				t.Fatalf("not empty: %d %d %d %d %v", len(certs), len(ips), len(props), len(audit), crlErr)
			}
			if p, _ := s.InsertProposal(ctx, sta.Proposal{Serial: "a1", Status: sta.ProposalPending, CreatedAt: t0}); p.ID != 1 {
				t.Fatalf("id after reset = %d, want 1", p.ID)
			}
			if err := s.InsertCertificate(ctx, cert("a1", "k1", t0)); err != nil {
				t.Fatalf("the same certificate after reset: %v", err)
			}
		},
	}
	for name, fn := range tests {
		t.Run(name, func(t *testing.T) { fn(t, open(t)) })
	}
}
