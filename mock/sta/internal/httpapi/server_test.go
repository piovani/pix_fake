package httpapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"pixfake/mock/sta/internal/fault"
	"pixfake/mock/sta/internal/httpapi"
	"pixfake/mock/sta/internal/memstore"
	"pixfake/mock/sta/internal/sta"
	"pixfake/mock/sta/internal/testpki"
)

var (
	proponent = sta.Operator{Name: "ana", Role: sta.RoleProponent, Token: "t-ana"}
	confirmer = sta.Operator{Name: "bia", Role: sta.RoleConfirmation, Token: "t-bia"}
)

type rig struct {
	t       *testing.T
	pki     *testpki.PKI
	now     time.Time
	svc     *sta.Service
	handler http.Handler
	faults  *fault.Set
}

func newRig(t *testing.T, mutate ...func(*sta.Config)) *rig {
	t.Helper()
	r := &rig{t: t, pki: testpki.New(t), now: testpki.T0, faults: &fault.Set{}}
	cfg := sta.Config{Env: "t", CAs: r.pki.CAs(), Operators: []sta.Operator{proponent, confirmer}}
	for _, m := range mutate {
		m(&cfg)
	}
	svc, err := sta.New(memstore.New(), cfg, func() time.Time { return r.now })
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.handler = httpapi.New(svc, log, nil).WithFaults(r.faults).Handler()
	return r
}

type reply struct {
	*httptest.ResponseRecorder
}

func (r *rig) do(method, path string, body []byte, headers ...string) reply {
	r.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return reply{rec}
}

func (r *rig) as(op sta.Operator, method, path string, body string) reply {
	r.t.Helper()
	return r.do(method, path, []byte(body), "Authorization", "Bearer "+op.Token)
}

func (rep reply) json() map[string]any {
	var out map[string]any
	if err := json.Unmarshal(rep.Body.Bytes(), &out); err != nil {
		panic("not JSON: " + rep.Body.String())
	}
	return out
}

func (r *rig) upload(code string, s testpki.Spec) (sta.Certificate, reply) {
	r.t.Helper()
	issued := r.pki.Issue(s)
	rep := r.do("POST", httpapi.FilesPath+code, issued.PEM)
	var c sta.Certificate
	c.Serial = issued.Cert.SerialNumber.Text(16)
	c.PEM = string(issued.PEM)
	return c, rep
}

func (r *rig) mustUpload(code string, s testpki.Spec) sta.Certificate {
	r.t.Helper()
	c, rep := r.upload(code, s)
	if rep.Code != 200 {
		r.t.Fatalf("upload = %d %s", rep.Code, rep.Body)
	}
	return c
}

func TestHealthz(t *testing.T) {
	r := newRig(t)
	if rep := r.do("GET", "/healthz", nil); rep.Code != 200 || rep.Body.String() != "ok" {
		t.Fatalf("healthz = %d %q", rep.Code, rep.Body)
	}
}

func TestUploadAnswers(t *testing.T) {
	r := newRig(t)
	_, rep := r.upload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	body := rep.json()
	cert, _ := body["certificate"].(map[string]any)
	if rep.Code != 200 || body["status"] != sta.MessageActivated || cert["ispb"] != "99000002" || cert["status"] != "ativado" || cert["file_code"] != "CPIC" {
		t.Fatalf("answer = %d %s", rep.Code, rep.Body)
	}
	if _, leaked := cert["PEM"]; leaked || strings.Contains(rep.Body.String(), "public_key\"") {
		t.Fatalf("the answer carries raw key material: %s", rep.Body)
	}
}

func TestUploadAnswerWhenOnlyAccepted(t *testing.T) {
	r := newRig(t, func(c *sta.Config) { c.ActivationDelay = time.Hour })
	_, rep := r.upload("CPIA", testpki.Spec{Kind: testpki.Signing})
	if body := rep.json(); rep.Code != 200 || body["status"] != sta.MessageAccepted {
		t.Fatalf("answer = %d %s", rep.Code, rep.Body)
	}
}

func TestUploadRejectionAnswer(t *testing.T) {
	r := newRig(t)
	_, rep := r.upload("CPIA", testpki.Spec{Kind: testpki.Channel})
	body := rep.json()
	if rep.Code != 422 || body["status"] != sta.MessageRejected || body["rule"] != sta.RuleUsage || body["reason"] == "" {
		t.Fatalf("answer = %d %s", rep.Code, rep.Body)
	}
	rep = r.do("POST", httpapi.FilesPath+"CPIC", []byte("junk"))
	if rep.Code != 422 || rep.json()["rule"] != sta.RulePEM {
		t.Fatalf("junk = %d %s", rep.Code, rep.Body)
	}
}

func TestUploadUnknownCodeAndOversizedBody(t *testing.T) {
	r := newRig(t)
	if rep := r.do("POST", httpapi.FilesPath+"CXXX", []byte("x")); rep.Code != 400 {
		t.Fatalf("unknown code = %d", rep.Code)
	}
	if rep := r.do("POST", httpapi.FilesPath+"CPIC", bytes.Repeat([]byte("a"), 2<<20)); rep.Code != 400 {
		t.Fatalf("2 MiB body = %d", rep.Code)
	}
}

func TestParticipantFileAndConditionalRequests(t *testing.T) {
	r := newRig(t)
	c := r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	path := httpapi.PublishPath + "participants/99000002"

	rep := r.do("GET", path, nil)
	etag, modified := rep.Header().Get("ETag"), rep.Header().Get("Last-Modified")
	if rep.Code != 200 || rep.Body.String() != c.PEM || rep.Header().Get("Content-Type") != "application/x-pem-file" ||
		etag == "" || modified == "" || rep.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("file = %d headers %v body %q", rep.Code, rep.Header(), rep.Body)
	}
	if want := testpki.T0.Format(http.TimeFormat); modified != want {
		t.Fatalf("Last-Modified = %q, want %q", modified, want)
	}

	if rep := r.do("GET", path, nil, "If-None-Match", etag); rep.Code != 304 || rep.Body.Len() != 0 {
		t.Fatalf("If-None-Match = %d %q", rep.Code, rep.Body)
	}
	if rep := r.do("GET", path, nil, "If-Modified-Since", modified); rep.Code != 304 {
		t.Fatalf("If-Modified-Since = %d", rep.Code)
	}
	if rep := r.do("GET", path, nil, "If-None-Match", `"other"`); rep.Code != 200 {
		t.Fatalf("a different ETag = %d", rep.Code)
	}
	older := testpki.T0.Add(-time.Hour).Format(http.TimeFormat)
	if rep := r.do("GET", path, nil, "If-Modified-Since", older); rep.Code != 200 {
		t.Fatalf("an older If-Modified-Since = %d", rep.Code)
	}

	r.now = r.now.Add(time.Hour)
	second := r.mustUpload("CPIA", testpki.Spec{Kind: testpki.Signing, ISPB: "99000002"})
	rep = r.do("GET", path, nil, "If-None-Match", etag, "If-Modified-Since", modified)
	if rep.Code != 200 || rep.Header().Get("ETag") == etag || !strings.Contains(rep.Body.String(), strings.TrimSpace(second.PEM)) ||
		rep.Header().Get("Last-Modified") != r.now.Format(http.TimeFormat) {
		t.Fatalf("after a change = %d %v", rep.Code, rep.Header())
	}
}

func TestParticipantFileErrors(t *testing.T) {
	r := newRig(t)
	if rep := r.do("GET", httpapi.PublishPath+"participants/99000009", nil); rep.Code != 404 {
		t.Fatalf("unknown participant = %d", rep.Code)
	}
	if rep := r.do("GET", httpapi.PublishPath+"participants/abc", nil); rep.Code != 400 {
		t.Fatalf("bad ISPB = %d", rep.Code)
	}
}

func TestBacenFile(t *testing.T) {
	r := newRig(t)
	sign := r.mustUpload("CPIA", testpki.Spec{Kind: testpki.Signing, ISPB: sta.BacenISPB, CN: "Banco Central T001"})
	r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	rep := r.do("GET", httpapi.PublishPath+"bacen", nil)
	if rep.Code != 200 || rep.Body.String() != sign.PEM || rep.Header().Get("ETag") == "" {
		t.Fatalf("bacen = %d %q", rep.Code, rep.Body)
	}
}

func zipNames(t *testing.T, rep reply) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(rep.Body.Bytes()), int64(rep.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range zr.File {
		out = append(out, f.Name)
	}
	return out
}

func TestActiveZip(t *testing.T) {
	r := newRig(t)
	pic := r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	r.mustUpload("CPIA", testpki.Spec{Kind: testpki.Signing, ISPB: "99000002"})
	path := httpapi.PublishPath + "ativados.zip"
	if rep := r.do("GET", path, nil); rep.Code != 200 || len(zipNames(t, rep)) != 2 || rep.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("all = %d", rep.Code)
	}
	rep := r.do("GET", path+"?code=CPIC", nil)
	if names := zipNames(t, rep); len(names) != 1 || names[0] != "99000002-CPIC-"+pic.Serial+".pem" {
		t.Fatalf("CPIC only = %v", names)
	}
	if rep := r.do("GET", path+"?code=CXXX", nil); rep.Code != 400 {
		t.Fatalf("bad code = %d", rep.Code)
	}
}

func TestQRCodeZipOnHomologation(t *testing.T) {
	r := newRig(t)
	site := r.mustUpload("CQRC", testpki.Spec{Kind: testpki.QRCode, ISPB: "99000002", Host: "pix-h.banco.example"})
	r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})

	path := "/api/v1/download/pub/cert/certqrc-h.zip"
	rep := r.do("GET", path, nil)
	if names := zipNames(t, rep); rep.Code != 200 || len(names) != 1 || names[0] != "99000002-CQRC-"+site.Serial+".pem" {
		t.Fatalf("certqrc-h.zip = %d %v", rep.Code, names)
	}
	etag := rep.Header().Get("ETag")
	if rep := r.do("GET", path, nil, "If-None-Match", etag); rep.Code != 304 {
		t.Fatalf("conditional = %d", rep.Code)
	}
	if rep := r.do("GET", "/api/v1/download/pub/cert/certqrc.zip", nil); rep.Code != 404 {
		t.Fatalf("the production path on a homologation instance = %d", rep.Code)
	}
}

func TestQRCodeZipOnProduction(t *testing.T) {
	r := newRig(t, func(c *sta.Config) { c.Env = "p" })
	r.mustUpload("CQRC", testpki.Spec{Kind: testpki.QRCode, ISPB: "99000002", Host: "pix.banco.example"})
	if rep := r.do("GET", "/api/v1/download/pub/cert/certqrc.zip", nil); rep.Code != 200 || len(zipNames(t, rep)) != 1 {
		t.Fatalf("certqrc.zip = %d", rep.Code)
	}
	if rep := r.do("GET", "/api/v1/download/pub/cert/certqrc-h.zip", nil); rep.Code != 404 {
		t.Fatalf("the homologation path on a production instance = %d", rep.Code)
	}
}

func TestQRCodeZipConditionalByDate(t *testing.T) {
	r := newRig(t)
	r.mustUpload("CQRC", testpki.Spec{Kind: testpki.QRCode, ISPB: "99000002", Host: "pix-h.banco.example"})
	path := "/api/v1/download/pub/cert/certqrc-h.zip"
	modified := r.do("GET", path, nil).Header().Get("Last-Modified")
	if rep := r.do("GET", path, nil, "If-Modified-Since", modified); rep.Code != 304 {
		t.Fatalf("If-Modified-Since = %d", rep.Code)
	}
	r.now = r.now.Add(time.Hour)
	r.mustUpload("CQRC", testpki.Spec{Kind: testpki.QRCode, ISPB: "99000003", Host: "x-h.banco.example"})
	if rep := r.do("GET", path, nil, "If-Modified-Since", modified); rep.Code != 200 {
		t.Fatalf("after a new certificate = %d", rep.Code)
	}
}

func TestOperatorEndpointsNeedAToken(t *testing.T) {
	r := newRig(t)
	for _, tc := range [][2]string{
		{"GET", "/participants/99000001/ips"},
		{"POST", "/participants/99000001/ips"},
		{"DELETE", "/participants/99000001/ips/10.0.0.1"},
		{"POST", "/certificates/ab/deactivation-proposals"},
		{"GET", "/deactivation-proposals"},
		{"POST", "/deactivation-proposals/1/approve"},
		{"POST", "/deactivation-proposals/1/reject"},
		{"GET", "/audit"},
	} {
		path := httpapi.SPBWebPath + tc[1]
		if rep := r.do(tc[0], path, nil); rep.Code != 401 || rep.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("%s %s without a token = %d", tc[0], tc[1], rep.Code)
		}
		if rep := r.do(tc[0], path, nil, "Authorization", "Bearer wrong"); rep.Code != 401 {
			t.Fatalf("%s %s with a wrong token = %d", tc[0], tc[1], rep.Code)
		}
		if rep := r.do(tc[0], path, nil, "Authorization", "Basic t-ana"); rep.Code != 401 {
			t.Fatalf("%s %s with another scheme = %d", tc[0], tc[1], rep.Code)
		}
	}
}

func TestAllowedIPsOverHTTP(t *testing.T) {
	r := newRig(t)
	base := httpapi.SPBWebPath + "/participants/99000001/ips"
	if rep := r.as(proponent, "POST", base, `{"ip":"10.0.0.1"}`); rep.Code != 201 || rep.json()["ip"] != "10.0.0.1" {
		t.Fatalf("add = %d %s", rep.Code, rep.Body)
	}
	if rep := r.as(proponent, "POST", base, `{"ip":"10.1.0.0/16"}`); rep.Code != 201 {
		t.Fatalf("add a range = %d %s", rep.Code, rep.Body)
	}
	if rep := r.as(proponent, "POST", base, `{"ip":"10.0.0.1"}`); rep.Code != 409 {
		t.Fatalf("add twice = %d", rep.Code)
	}
	if rep := r.as(proponent, "POST", base, `{"ip":"nope"}`); rep.Code != 400 {
		t.Fatalf("add invalid = %d", rep.Code)
	}
	if rep := r.as(proponent, "POST", base, `{"ip":`); rep.Code != 400 {
		t.Fatalf("add malformed = %d", rep.Code)
	}
	rep := r.as(confirmer, "GET", base, "")
	ips, _ := rep.json()["ips"].([]any)
	if rep.Code != 200 || len(ips) != 2 || ips[0] != "10.0.0.1" || ips[1] != "10.1.0.0/16" {
		t.Fatalf("list = %d %s", rep.Code, rep.Body)
	}
	if rep := r.as(proponent, "DELETE", base+"/10.1.0.0/16", ""); rep.Code != 204 {
		t.Fatalf("remove a range = %d %s", rep.Code, rep.Body)
	}
	if rep := r.as(proponent, "DELETE", base+"/10.0.0.1", ""); rep.Code != 204 {
		t.Fatalf("remove = %d", rep.Code)
	}
	if rep := r.as(proponent, "DELETE", base+"/10.0.0.1", ""); rep.Code != 404 {
		t.Fatalf("remove twice = %d", rep.Code)
	}
	rep = r.as(proponent, "GET", base, "")
	if ips, _ := rep.json()["ips"].([]any); len(ips) != 0 {
		t.Fatalf("list after removal = %s", rep.Body)
	}
	if rep := r.as(proponent, "GET", httpapi.SPBWebPath+"/participants/x/ips", ""); rep.Code != 400 {
		t.Fatalf("bad ISPB = %d", rep.Code)
	}
}

func TestDeactivationFlowOverHTTP(t *testing.T) {
	r := newRig(t)
	c := r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	file := httpapi.PublishPath + "participants/99000002"
	etag := r.do("GET", file, nil).Header().Get("ETag")

	rep := r.as(proponent, "POST", httpapi.SPBWebPath+"/certificates/"+c.Serial+"/deactivation-proposals", `{"justification":"rotation"}`)
	proposal := rep.json()
	if rep.Code != 201 || proposal["status"] != "pendente" || proposal["proponent"] != "ana" || proposal["justification"] != "rotation" {
		t.Fatalf("propose = %d %s", rep.Code, rep.Body)
	}
	id := strconv.Itoa(int(proposal["id"].(float64)))
	decide := func(op sta.Operator, verb string) reply {
		return r.as(op, "POST", httpapi.SPBWebPath+"/deactivation-proposals/"+id+"/"+verb, "")
	}

	if rep := decide(proponent, "approve"); rep.Code != 403 {
		t.Fatalf("a proponent approving = %d", rep.Code)
	}
	if rep := r.do("GET", file, nil, "If-None-Match", etag); rep.Code != 304 {
		t.Fatalf("the file changed before the approval = %d", rep.Code)
	}

	r.now = r.now.Add(time.Hour)
	if rep := decide(confirmer, "approve"); rep.Code != 200 || rep.json()["status"] != "aprovada" || rep.json()["decided_by"] != "bia" {
		t.Fatalf("approve = %d %s", rep.Code, rep.Body)
	}
	if rep := decide(confirmer, "reject"); rep.Code != 409 {
		t.Fatalf("deciding twice = %d", rep.Code)
	}
	after := r.do("GET", file, nil, "If-None-Match", etag)
	if after.Code != 200 || after.Body.Len() != 0 || after.Header().Get("ETag") == etag {
		t.Fatalf("the file after the approval = %d %q", after.Code, after.Body)
	}

	list := r.as(confirmer, "GET", httpapi.SPBWebPath+"/deactivation-proposals?status=aprovada", "").json()["proposals"].([]any)
	if len(list) != 1 {
		t.Fatalf("approved proposals = %v", list)
	}
	pending := r.as(confirmer, "GET", httpapi.SPBWebPath+"/deactivation-proposals?status=pendente", "").json()["proposals"].([]any)
	if len(pending) != 0 {
		t.Fatalf("pending proposals = %v", pending)
	}
}

func TestSelfConfirmationAndErrorsOverHTTP(t *testing.T) {
	r := newRig(t)
	c := r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel})
	propose := httpapi.SPBWebPath + "/certificates/" + c.Serial + "/deactivation-proposals"
	if rep := r.as(confirmer, "POST", propose, ""); rep.Code != 201 {
		t.Fatalf("propose without a body = %d %s", rep.Code, rep.Body)
	}
	if rep := r.as(confirmer, "POST", httpapi.SPBWebPath+"/deactivation-proposals/1/approve", ""); rep.Code != 403 {
		t.Fatalf("self confirmation = %d", rep.Code)
	}
	if rep := r.as(proponent, "POST", propose, ""); rep.Code != 409 {
		t.Fatalf("second pending proposal = %d", rep.Code)
	}
	if rep := r.as(proponent, "POST", httpapi.SPBWebPath+"/certificates/ffff/deactivation-proposals", ""); rep.Code != 404 {
		t.Fatalf("unknown certificate = %d", rep.Code)
	}
	if rep := r.as(confirmer, "POST", httpapi.SPBWebPath+"/deactivation-proposals/77/approve", ""); rep.Code != 404 {
		t.Fatalf("unknown proposal = %d", rep.Code)
	}
	if rep := r.as(confirmer, "POST", httpapi.SPBWebPath+"/deactivation-proposals/abc/approve", ""); rep.Code != 400 {
		t.Fatalf("bad proposal id = %d", rep.Code)
	}
	long := `{"justification":"` + strings.Repeat("a", 1001) + `"}`
	if rep := r.as(proponent, "POST", httpapi.SPBWebPath+"/certificates/ffff/deactivation-proposals", long); rep.Code != 400 {
		t.Fatalf("long justification = %d", rep.Code)
	}
}

func TestAuditOverHTTP(t *testing.T) {
	r := newRig(t)
	c := r.mustUpload("CPIC", testpki.Spec{Kind: testpki.Channel, ISPB: "99000002"})
	r.as(proponent, "POST", httpapi.SPBWebPath+"/participants/99000002/ips", `{"ip":"10.0.0.1"}`)
	r.as(proponent, "POST", httpapi.SPBWebPath+"/certificates/"+c.Serial+"/deactivation-proposals", `{"justification":"x"}`)

	entries := func(query string) []any {
		rep := r.as(confirmer, "GET", httpapi.SPBWebPath+"/audit"+query, "")
		if rep.Code != 200 {
			t.Fatalf("audit = %d", rep.Code)
		}
		return rep.json()["entries"].([]any)
	}
	if got := entries(""); len(got) != 3 {
		t.Fatalf("all = %d entries: %v", len(got), got)
	}
	conn := entries("?kind=connection")
	if len(conn) != 1 || conn[0].(map[string]any)["action"] != "ip-added" || conn[0].(map[string]any)["actor"] != "ana" {
		t.Fatalf("connection = %v", conn)
	}
	if got := entries("?kind=certificate"); len(got) != 2 {
		t.Fatalf("certificate = %v", got)
	}
	if got := entries("?kind=nothing"); got == nil || len(got) != 0 {
		t.Fatalf("unknown kind = %v", got)
	}
}

func TestFaultsApplyToTheAPIButNotToHealthOrControl(t *testing.T) {
	r := newRig(t)
	if _, err := r.faults.Add(fault.Rule{Status: 503, RetryAfter: 2}); err != nil {
		t.Fatal(err)
	}
	if rep := r.do("GET", httpapi.PublishPath+"bacen", nil); rep.Code != 503 || rep.Header().Get("Retry-After") != "2" {
		t.Fatalf("faulted request = %d", rep.Code)
	}
	if rep := r.do("GET", "/healthz", nil); rep.Code != 200 {
		t.Fatalf("healthz under a fault = %d", rep.Code)
	}
}

func TestUnknownPath(t *testing.T) {
	r := newRig(t)
	if rep := r.do("GET", "/nope", nil); rep.Code != 404 {
		t.Fatalf("unknown path = %d", rep.Code)
	}
}
