package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pixfake/mock/notification/internal/httpapi"
	"pixfake/mock/notification/internal/notification"
)

func call(h http.Handler, method, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

const one = `{"id":"n1","accountId":"a1","event":"pix.received","channel":"push","data":{"amountCents":100}}`

func TestSendIsKeptOnce(t *testing.T) {
	h := httpapi.New(&notification.Memory{}, true)
	for _, want := range []int{http.StatusCreated, http.StatusOK} {
		if code, body := call(h, http.MethodPost, "/notifications", one); code != want {
			t.Fatalf("send = %d %s, want %d", code, body, want)
		}
	}
	_, list := call(h, http.MethodGet, "/mock/notifications?accountId=a1", "")
	if strings.Count(list, `"n1"`) != 1 {
		t.Fatalf("list = %s", list)
	}
	if _, other := call(h, http.MethodGet, "/mock/notifications?accountId=a2", ""); strings.Contains(other, "n1") {
		t.Fatalf("another account: %s", other)
	}
	call(h, http.MethodPost, "/mock/reset", "")
	if _, list := call(h, http.MethodGet, "/mock/notifications", ""); strings.Contains(list, "n1") {
		t.Fatalf("after reset: %s", list)
	}
}

func TestInvalid(t *testing.T) {
	h := httpapi.New(&notification.Memory{}, true)
	for _, body := range []string{"", "{", `{"id":"x"}`, `{"id":"x","accountId":"a","event":"e","channel":"pigeon"}`, `{"nope":1}`} {
		if code, _ := call(h, http.MethodPost, "/notifications", body); code != http.StatusBadRequest {
			t.Errorf("%q = %d", body, code)
		}
	}
}

func TestFaults(t *testing.T) {
	h := httpapi.New(&notification.Memory{}, true)
	if code, _ := call(h, http.MethodPost, "/mock/faults", `{"status":200,"count":1}`); code != http.StatusBadRequest {
		t.Fatalf("a success is not a fault: %d", code)
	}
	call(h, http.MethodPost, "/mock/faults", `{"status":503,"count":2}`)
	defer func() {
		if _, left := call(h, http.MethodGet, "/mock/faults", ""); !strings.Contains(left, `"count":0`) {
			t.Errorf("left = %s", left)
		}
	}()
	for _, want := range []int{503, 503, http.StatusCreated} {
		if code, _ := call(h, http.MethodPost, "/notifications", one); code != want {
			t.Fatalf("= %d, want %d", code, want)
		}
	}
}

func TestControlOff(t *testing.T) {
	h := httpapi.New(&notification.Memory{}, false)
	for _, path := range []string{"/mock/reset", "/mock/faults"} {
		if code, _ := call(h, http.MethodPost, path, "{}"); code != http.StatusNotFound {
			t.Errorf("%s = %d with the control API off", path, code)
		}
	}
}
