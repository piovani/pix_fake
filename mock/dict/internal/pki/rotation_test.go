package pki

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRotation(t *testing.T) {
	f := newFixture(t, "t")
	next := f.inter.signer(t, "00038166")
	path := filepath.Join(f.dir, "next.pem")
	writePEM(t, path, next.pem())
	effective := testNow.Add(7 * 24 * time.Hour)
	sta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"notices": []map[string]any{
			{"serial": next.cert.SerialNumber.Text(16), "effectiveAt": effective},
		}})
	}))
	defer sta.Close()
	now := testNow
	r := &Rotation{STAURL: sta.URL, NextCert: path, Now: func() time.Time { return now }}

	put := func(body string) int {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/mock/signing", strings.NewReader(body)))
		return rec.Code
	}
	if code := put(`{"nextPercent":10}`); code != http.StatusConflict {
		t.Fatalf("before the notice is in effect: %d", code)
	}
	now = effective
	if code := put(`{"nextPercent":101}`); code != http.StatusConflict {
		t.Fatalf("101 percent: %d", code)
	}
	if code := put(`{"nextPercent":30}`); code != http.StatusOK {
		t.Fatalf("30 percent: %d", code)
	}
	used := 0
	for range 100 {
		if r.UseNext() {
			used++
		}
	}
	if used != 30 {
		t.Fatalf("%d of 100 messages used the next certificate, want 30", used)
	}
}
