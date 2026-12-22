package httpapi

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pixfake/mock/dict/internal/dict"
	"pixfake/mock/dict/internal/memstore"
)

// fakeSignatures accepts a request holding "signed-by-<ispb>" and marks what it signs.
type fakeSignatures struct{ failSigning bool }

func (fakeSignatures) VerifyMessage(ispb string, doc []byte) error {
	if !bytes.Contains(doc, []byte("signed-by-"+ispb)) {
		return errors.New("bad signature")
	}
	return nil
}

func (f fakeSignatures) SignResponse(doc []byte) ([]byte, error) {
	if f.failSigning {
		return nil, errors.New("no key")
	}
	return append(doc, "<!--signed-->"...), nil
}

func call(t *testing.T, sig Signatures, method, path, body string) (int, string) {
	t.Helper()
	svc := dict.NewService(memstore.New())
	srv := httptest.NewServer(New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), nil).WithSignatures(sig).Handler())
	t.Cleanup(srv.Close)
	req, err := http.NewRequest(method, srv.URL+BasePath+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(ParticipantHeader, "99000001")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(out)
}

func TestARequestThatChangesDataMustBeSigned(t *testing.T) {
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/entries"},
		{http.MethodPut, "/entries/a@b.com"},
		{http.MethodPost, "/entries/a@b.com/delete"},
		{http.MethodPost, "/refunds"},
		{http.MethodPost, "/infraction-reports"},
		{http.MethodPost, "/sync-verifications"},
	} {
		status, body := call(t, fakeSignatures{}, c.method, c.path, "<X>signed-by-99000002</X>")
		if status != http.StatusBadRequest || !strings.Contains(body, "RequestSignatureInvalid") {
			t.Errorf("%s %s: %d %s", c.method, c.path, status, body)
		}
		if !strings.HasSuffix(body, "<!--signed-->") {
			t.Errorf("%s %s: the refusal is not signed", c.method, c.path)
		}
	}
}

func TestASignedRequestReachesTheService(t *testing.T) {
	status, body := call(t, fakeSignatures{}, http.MethodPost, "/entries", "<X>signed-by-99000001</X>")
	if strings.Contains(body, "RequestSignatureInvalid") {
		t.Fatalf("%d %s", status, body)
	}
}

func TestQueriesNeedNoSignatureAndTheirAnswersAreSigned(t *testing.T) {
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/entries/a@b.com", ""},
		{http.MethodGet, "/refunds", ""},
		{http.MethodPost, "/keys/check", "<CheckKeysRequest><Keys><Key>a@b.com</Key></Keys></CheckKeysRequest>"},
	} {
		status, body := call(t, fakeSignatures{}, c.method, c.path, c.body)
		if strings.Contains(body, "RequestSignatureInvalid") || !strings.HasSuffix(body, "<!--signed-->") {
			t.Errorf("%s %s: %d %s", c.method, c.path, status, body)
		}
	}
}

func TestAnAnswerThatCannotBeSignedIsNotSent(t *testing.T) {
	status, body := call(t, fakeSignatures{failSigning: true}, http.MethodGet, "/entries/a@b.com", "")
	if status != http.StatusInternalServerError || strings.Contains(body, "<?xml") {
		t.Fatalf("%d %s", status, body)
	}
}

func TestTheCIDFileIsAnnouncedOnTheSchemeItIsServedOn(t *testing.T) {
	file := dict.CIDFile{ID: 7, Status: dict.FileAvailable}
	plain := httptest.NewRequest(http.MethodGet, "http://dict/x", nil)
	secure := httptest.NewRequest(http.MethodGet, "https://dict/x", nil)

	if got := cidFileToXML(plain, file).URL; got != "http://dict/files/cids/7" {
		t.Errorf("plain: %s", got)
	}
	if got := cidFileToXML(secure, file).URL; got != "https://dict/files/cids/7" {
		t.Errorf("TLS: %s", got)
	}
}
