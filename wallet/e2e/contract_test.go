package e2e

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"testing"

	"pixfake/wallet/internal/pixapi/contract"
)

var (
	checker    *contract.Checker
	violations sync.Map
)

// contractTransport validates what the API Pix answers against its OpenAPI; TestMain fails the run for any difference.
type contractTransport struct{ base http.RoundTripper }

func (c contractTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// the DICT has an /api/v2 of its own
	if api, _ := url.Parse(os.Getenv("WALLET_E2E_PIX_API_URL")); api == nil || req.URL.Host != api.Host {
		return resp, nil
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err := checker.Check(req, resp.StatusCode, resp.Header, body); err != nil {
		violations.Store(err.Error(), true)
	}
	return resp, nil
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
