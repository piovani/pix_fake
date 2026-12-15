package channel

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func reportSTA(t *testing.T, own, bacen []byte, ownStatus, bacenStatus int) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/download/pub/cert/participants/99000001":
			if ownStatus != 200 {
				w.WriteHeader(ownStatus)
				return
			}
			w.Write(own)
		case "/api/v1/download/pub/cert/bacen":
			if bacenStatus != 200 {
				w.WriteHeader(bacenStatus)
				return
			}
			w.Write(bacen)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func render(r Report) string {
	var b bytes.Buffer
	r.Render(&b)
	return b.String()
}

func TestTheReportShowsWhatTheWalletHoldsAndWhatTheSTASays(t *testing.T) {
	w := newWorld(t)
	ch := w.channel(nil)
	_, server := w.ca.leaf(t, leafOptions{host: "dict"})
	signing, _ := w.ca.leaf(t, leafOptions{client: true})
	sta := reportSTA(t, bundle(ch.Certificate()), bundle(server, signing.Leaf), 200, 200)

	r := BuildReport(context.Background(), ch, sta.URL, "99000001", nil, epoch)

	if !r.ListedBySTA || r.Expired || r.DaysLeft < 364 || r.STAError != nil || r.BacenError != nil {
		t.Fatalf("%+v", r)
	}
	if len(r.Bacen) != 1 || r.Bacen[0].Serial != server.SerialNumber.Text(16) {
		t.Fatalf("the Bacen list = %+v; want only the channel certificate", r.Bacen)
	}
	out := render(r)
	for _, want := range []string{ch.Certificate().SerialNumber.Text(16), "STA        active", "days left", server.SerialNumber.Text(16), "valid"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

func TestTheReportSaysWhenTheSTADoesNotListTheCertificate(t *testing.T) {
	w := newWorld(t)
	ch := w.channel(nil)
	other, _ := w.ca.leaf(t, leafOptions{client: true})
	sta := reportSTA(t, bundle(other.Leaf), nil, 200, 404)

	r := BuildReport(context.Background(), ch, sta.URL, "99000001", nil, epoch)

	if r.ListedBySTA || r.STAError != nil {
		t.Fatalf("%+v", r)
	}
	out := render(r)
	if !strings.Contains(out, "not in the list of active certificates") || !strings.Contains(out, "none published") {
		t.Fatalf("report:\n%s", out)
	}
}

func TestTheReportSaysWhenTheCertificateExpired(t *testing.T) {
	w := newWorld(t)
	ch := w.channel(nil)
	sta := reportSTA(t, nil, nil, 404, 404)

	r := BuildReport(context.Background(), ch, sta.URL, "99000001", nil, epoch.AddDate(2, 0, 0))

	if !r.Expired || r.DaysLeft >= 0 || !strings.Contains(render(r), "EXPIRED") {
		t.Fatalf("%+v\n%s", r, render(r))
	}
}

func TestTheReportSurvivesAnUnreachableOrFailingSTA(t *testing.T) {
	w := newWorld(t)
	ch := w.channel(nil)
	failing := reportSTA(t, nil, nil, 503, 503)
	dead := &http.Client{Timeout: time.Second}

	down := BuildReport(context.Background(), ch, "http://127.0.0.1:1", "99000001", dead, epoch)
	broken := BuildReport(context.Background(), ch, failing.URL, "99000001", nil, epoch)

	for name, r := range map[string]Report{"unreachable": down, "failing": broken} {
		if r.STAError == nil || r.BacenError == nil || r.ListedBySTA || len(r.Bacen) != 0 {
			t.Errorf("%s: %+v", name, r)
		}
		out := render(r)
		if strings.Count(out, "not asked") != 2 || !strings.Contains(out, ch.Certificate().SerialNumber.Text(16)) {
			t.Errorf("%s report:\n%s", name, out)
		}
	}
}

func TestAGarbledBundleIsAnErrorNotACrash(t *testing.T) {
	w := newWorld(t)
	ch := w.channel(nil)
	sta := reportSTA(t, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), 200, 200)

	r := BuildReport(context.Background(), ch, sta.URL, "99000001", nil, epoch)

	if r.STAError == nil || r.BacenError == nil {
		t.Fatalf("%+v", r)
	}
}
