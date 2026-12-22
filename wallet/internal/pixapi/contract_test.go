package pixapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"pixfake/wallet/internal/pixapi/contract"
)

var (
	checker    *contract.Checker
	violations sync.Map
)

// checked validates against the OpenAPI every response h gives; TestMain fails the run for any that differs.
func checked(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if err := checker.Check(r, rec.Code, rec.Header(), rec.Body.Bytes()); err != nil {
			violations.Store(err.Error(), true)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
}

func TestMain(m *testing.M) {
	var err error
	if checker, err = contract.New(); err != nil {
		fmt.Println("OpenAPI:", err)
		os.Exit(1)
	}
	code := m.Run()
	violations.Range(func(k, _ any) bool {
		fmt.Println("contract:", k)
		code = 1
		return true
	})
	fmt.Println("operations of the OpenAPI without a checked success:", checker.Uncovered())
	os.Exit(code)
}
