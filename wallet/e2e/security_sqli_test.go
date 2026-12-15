package e2e

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pixfake/wallet/internal/platform/db/dbtest"
	"pixfake/wallet/internal/seed"
)

const sqliWindow = "inicio=2020-01-01T00:00:00Z&fim=2035-01-01T00:00:00Z"

var sqliLists = map[string][]string{
	"/api/v2/cob":  {"cpf", "cnpj", "status"},
	"/api/v2/cobv": {"cpf", "cnpj", "status"},
	"/api/v2/loc":  {"tipoCob"},
	"/api/v2/pix":  {"txid", "cpf", "cnpj"},
	"/api/v2/rec":  {"cpf", "cnpj", "status", "convenio"},
	"/api/v2/cobr": {"idRec", "cpf", "cnpj", "status", "convenio"},
}

func (e env) pixAPIGet(t *testing.T, target, account string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), http.MethodGet, e.pixAPI+target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if account != "" {
		req.Header.Set("X-Account-Id", account)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func leaksTheDatabase(body string) bool {
	lower := strings.ToLower(body)
	for _, marker := range []string{"sqlstate", "syntax error", "pgx", "pgconn", "relation \"", "invalid input syntax"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func TestHDefense_InjectionInAPixAPIFilterNeverReachesTheDatabaseOrTheAnswer(t *testing.T) {
	e := needPixAPI(t)
	for path, params := range sqliLists {
		for _, param := range params {
			for _, payload := range dbtest.InjectionPayloads {
				t.Run(path+"/"+param+"/"+payload, func(t *testing.T) {
					target := path + "?" + sqliWindow + "&" + param + "=" + url.QueryEscape(payload)

					status, body := e.pixAPIGet(t, target, seed.AnaID)

					if status >= 500 || leaksTheDatabase(body) {
						t.Fatalf("answer %d %s", status, body)
					}
				})
			}
		}
	}
}

func TestHDefense_InjectionInATxIDOrAnAccountHeaderNeverReachesTheDatabaseOrTheAnswer(t *testing.T) {
	e := needPixAPI(t)
	for _, payload := range dbtest.InjectionPayloads {
		t.Run(payload, func(t *testing.T) {
			for _, route := range []string{"/api/v2/cob/", "/api/v2/cobv/", "/api/v2/loc/", "/api/v2/pix/", "/api/v2/rec/", "/api/v2/cobr/", "/api/v2/solicrec/"} {
				status, body := e.pixAPIGet(t, route+url.PathEscape(payload), seed.AnaID)
				if status >= 500 || leaksTheDatabase(body) {
					t.Fatalf("%s: answer %d %s", route, status, body)
				}
			}
			if strings.ContainsAny(payload, "\r\n") {
				return
			}
			status, body := e.pixAPIGet(t, "/api/v2/cob?"+sqliWindow, payload)
			if status != http.StatusForbidden || leaksTheDatabase(body) {
				t.Fatalf("account header %q: answer %d %s; want 403", payload, status, body)
			}
		})
	}
}

func TestExploitH1_ANulByteInAPixAPIFilterIsAServerError(t *testing.T) {
	e := needPixAPI(t)

	cpfStatus, _ := e.pixAPIGet(t, "/api/v2/cob?"+sqliWindow+"&cpf=12345678909%00", seed.AnaID)
	txidStatus, _ := e.pixAPIGet(t, "/api/v2/cob/pedidoAaaaaaaaaaaaaaaaaaaaaaaa%00", seed.AnaID)

	if cpfStatus != http.StatusInternalServerError && txidStatus != http.StatusInternalServerError {
		t.Fatalf("cpf with NUL answered %d, txid with NUL answered %d; the finding is a 500 where a 4xx belongs", cpfStatus, txidStatus)
	}
}
