package sta_test

import (
	"context"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

func TestAnnounce(t *testing.T) {
	ctx := context.Background()
	f := newNoticeFixture(t, 7*24*time.Hour)

	if _, err := f.svc.Announce(ctx, f.serial, "new key", f.now.Add(6*24*time.Hour)); err == nil {
		t.Error("a change announced 6 days ahead was accepted")
	}
	if _, err := f.svc.Announce(ctx, "abc123", "unknown", f.now.Add(8*24*time.Hour)); err == nil {
		t.Error("a notice about no certificate of the Bacen was accepted")
	}
	if _, err := f.svc.Announce(ctx, f.serial, "new key", f.now.Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.Notices(); len(got) != 1 || got[0].Serial != f.serial {
		t.Fatalf("%+v", got)
	}
	f.svc.ClearNotices()
	if got := f.svc.Notices(); len(got) != 0 {
		t.Fatalf("after clear: %+v", got)
	}
}

type noticeFixture struct {
	svc    *sta.Service
	now    time.Time
	serial string
}

func newNoticeFixture(t *testing.T, lead time.Duration) noticeFixture {
	t.Helper()
	e := newEnv(t, func(c *sta.Config) { c.NoticeLead = lead })
	cert := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: sta.BacenISPB, CN: "Banco Central T001"})
	return noticeFixture{svc: e.svc, now: e.clk.now, serial: cert.Serial}
}
