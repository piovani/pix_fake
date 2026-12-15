package sta_test

import (
	"archive/zip"
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

func zipEntries(t *testing.T, f sta.File) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(f.Body), int64(len(f.Body)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, zf := range zr.File {
		r, _ := zf.Open()
		data, _ := io.ReadAll(r)
		out[zf.Name] = string(data)
	}
	return out
}

func TestParticipantPEMHoldsOnlyActiveCertificates(t *testing.T) {
	e := newEnv(t)
	active1 := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	active2 := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: "99000002"})
	other := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000003"})
	expired := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002", NotAfter: testpki.T0.Add(30 * time.Hour)})
	e.clk.Advance(7 * time.Hour)
	e.sweep()

	f, err := e.svc.ParticipantPEM(ctx, "99000002")
	if err != nil {
		t.Fatal(err)
	}
	if f.ContentType != "application/x-pem-file" || f.Name != "99000002.pem" {
		t.Fatalf("file = %q %q", f.Name, f.ContentType)
	}
	body := string(f.Body)
	for _, c := range []sta.Certificate{active1, active2} {
		if !strings.Contains(body, strings.TrimSpace(c.PEM)) {
			t.Fatalf("%s is missing from the file", c.Serial)
		}
	}
	for _, c := range []sta.Certificate{expired, other} {
		if strings.Contains(body, strings.TrimSpace(c.PEM)) {
			t.Fatalf("%s must not be in the file", c.Serial)
		}
	}
	if strings.Count(body, "BEGIN CERTIFICATE") != 2 {
		t.Fatalf("the file has %d certificates, want 2", strings.Count(body, "BEGIN CERTIFICATE"))
	}
}

func TestParticipantPEMOnlyHasActiveOnes(t *testing.T) {
	e := newEnv(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	waiting := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	f, err := e.svc.ParticipantPEM(ctx, "99000002")
	if err != nil || len(f.Body) != 0 {
		t.Fatalf("an accepted but inactive certificate was published: %q, %v", f.Body, err)
	}
	e.clk.Advance(time.Hour)
	e.sweep()
	f, _ = e.svc.ParticipantPEM(ctx, "99000002")
	if string(f.Body) != waiting.PEM {
		t.Fatalf("after activation the file = %q", f.Body)
	}
}

func TestParticipantPEMErrors(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.ParticipantPEM(ctx, "99000009")
	wantKind(t, err, sta.KindNotFound)
	_, err = e.svc.ParticipantPEM(ctx, "x")
	wantKind(t, err, sta.KindInvalid)
}

func TestPublishedModTimeIsTheLatestChangeIncludingDeactivations(t *testing.T) {
	e := newEnv(t)
	a := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	e.clk.Advance(time.Hour)
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000003"})
	f, _ := e.svc.ParticipantPEM(ctx, "99000002")
	if !f.ModTime.Equal(testpki.T0) {
		t.Fatalf("mod time = %v, want the upload of its own certificate", f.ModTime)
	}

	e.clk.Advance(time.Hour)
	p, _ := e.svc.Propose(ctx, proponent, a.Serial, "")
	if _, err := e.svc.Decide(ctx, confirmer, p.ID, true); err != nil {
		t.Fatal(err)
	}
	f, _ = e.svc.ParticipantPEM(ctx, "99000002")
	if !f.ModTime.Equal(testpki.T0.Add(2*time.Hour)) || len(f.Body) != 0 {
		t.Fatalf("after the deactivation: mod time %v, body %q", f.ModTime, f.Body)
	}
}

func TestBacenPEM(t *testing.T) {
	e := newEnv(t)
	sign := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: sta.BacenISPB, CN: "Banco Central T001"})
	channel := e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: sta.BacenISPB, Host: "spi-h.bcb.example"})
	e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})

	f, err := e.svc.BacenPEM(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body := string(f.Body)
	if f.Name != "bacen.pem" || body != sign.PEM+channel.PEM && body != channel.PEM+sign.PEM {
		t.Fatalf("file %q = %q", f.Name, body)
	}
}

func TestBacenPEMWithoutCertificatesIsEmpty(t *testing.T) {
	e := newEnv(t)
	f, err := e.svc.BacenPEM(ctx)
	if err != nil || len(f.Body) != 0 {
		t.Fatalf("file = %q, %v", f.Body, err)
	}
}

func TestActiveZip(t *testing.T) {
	e := newEnv(t)
	pic := e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	pia := e.mustUpload(sta.CodeSigning, testpki.Spec{Kind: testpki.Signing, ISPB: "99000003"})
	f, err := e.svc.ActiveZip(ctx, "")
	if err != nil || f.Name != "ativados.zip" || f.ContentType != "application/zip" {
		t.Fatalf("file = %+v, %v", f, err)
	}
	got := zipEntries(t, f)
	if len(got) != 2 || got["99000002-CPIC-"+pic.Serial+".pem"] != pic.PEM || got["99000003-CPIA-"+pia.Serial+".pem"] != pia.PEM {
		t.Fatalf("entries = %v", got)
	}
	f, _ = e.svc.ActiveZip(ctx, sta.CodeChannel)
	if got := zipEntries(t, f); len(got) != 1 || got["99000002-CPIC-"+pic.Serial+".pem"] == "" {
		t.Fatalf("CPIC only = %v", got)
	}
	_, err = e.svc.ActiveZip(ctx, "CXXX")
	wantKind(t, err, sta.KindInvalid)
}

func TestQRCodeZipHoldsActiveQRCodeCertificatesOfParticipants(t *testing.T) {
	for env, tc := range map[string]struct{ name, host string }{
		"t": {"certqrc-h.zip", "pix-h.banco.example"},
		"p": {"certqrc.zip", "pix.banco.example"},
	} {
		t.Run(env, func(t *testing.T) {
			e := newEnv(t, func(c *sta.Config) { c.Env = env })
			site := e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: "99000002", Host: tc.host})
			cn := "Banco Alfa T001"
			if env == "p" {
				cn = "Banco Alfa P001"
			}
			e.mustUpload(sta.CodeChannel, testpki.Spec{Kind: testpki.Channel, ISPB: "99000002", CN: cn})
			e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: sta.BacenISPB, Host: strings.Replace(tc.host, "banco", "bcb", 1)})
			f, err := e.svc.QRCodeZip(ctx)
			if err != nil || f.Name != tc.name {
				t.Fatalf("file = %q, %v", f.Name, err)
			}
			got := zipEntries(t, f)
			if len(got) != 1 || got["99000002-CQRC-"+site.Serial+".pem"] != site.PEM {
				t.Fatalf("entries = %v", got)
			}
		})
	}
}

func TestQRCodeZipDropsDeactivatedAndHasStableBytes(t *testing.T) {
	e := newEnv(t)
	a := e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: "99000002", Host: "a-h.example.com"})
	e.mustUpload(sta.CodeQRCode, testpki.Spec{Kind: testpki.QRCode, ISPB: "99000003", Host: "b-h.example.com"})
	first, _ := e.svc.QRCodeZip(ctx)
	second, _ := e.svc.QRCodeZip(ctx)
	if !slices.Equal(first.Body, second.Body) {
		t.Fatal("the same state produced different bytes, which would break the ETag")
	}
	p, _ := e.svc.Propose(ctx, proponent, a.Serial, "")
	_, _ = e.svc.Decide(ctx, confirmer, p.ID, true)
	after, _ := e.svc.QRCodeZip(ctx)
	if got := zipEntries(t, after); len(got) != 1 || slices.Equal(first.Body, after.Body) {
		t.Fatalf("entries after the deactivation = %v", got)
	}
}

func TestEmptyQRCodeZipIsAValidArchive(t *testing.T) {
	e := newEnv(t)
	f, err := e.svc.QRCodeZip(ctx)
	if err != nil || len(zipEntries(t, f)) != 0 {
		t.Fatalf("file = %+v, %v", f, err)
	}
}
