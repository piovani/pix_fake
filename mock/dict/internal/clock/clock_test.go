package clock

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandler(t *testing.T) {
	defer Set(0)
	call := func(method, body string) int {
		rec := httptest.NewRecorder()
		Handler(rec, httptest.NewRequest(method, "/mock/clock", strings.NewReader(body)))
		return rec.Code
	}
	near := func(want time.Time) {
		t.Helper()
		if d := Now().Sub(want); d < -time.Minute || d > time.Minute {
			t.Errorf("now = %s, want %s", Now(), want)
		}
	}
	if call(http.MethodPost, `{"offset":"48h"}`) != http.StatusOK {
		t.Fatal("offset refused")
	}
	near(time.Now().Add(48 * time.Hour))
	instant := time.Date(2030, 1, 2, 22, 0, 0, 0, time.UTC)
	if call(http.MethodPost, `{"instant":"2030-01-02T22:00:00Z"}`) != http.StatusOK {
		t.Fatal("instant refused")
	}
	near(instant)
	for _, bad := range []string{`{}`, `{"offset":"soon"}`, `{"offset":"1h","instant":"2030-01-02T22:00:00Z"}`, `x`} {
		if code := call(http.MethodPost, bad); code != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, code)
		}
	}
	near(instant)
	call(http.MethodDelete, "")
	near(time.Now())
}
