package e2e

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// The wallet's servers require a client certificate (phase 8) when `make e2e` starts them, and these helpers present one:
//
//	WALLET_E2E_CERT_DIR          the .pki directory (root.pem, <name>-chain.pem, keys/<name>.key); empty talks to a wallet
//	                             that takes the actor from a header, in plain text
//	WALLET_E2E_TLS_SERVER_NAME   the host the wallet's server certificate names (wallet-h)
//	WALLET_E2E_QR_URL            where the public locations of the QR codes are served (plain HTTP)
//
// "operator-simulator" is allowed on every account and is what the suite uses unless a test says otherwise;
// "customer-ana" and its like act only as that customer.
const operator = "operator-simulator"

func needMTLS(t *testing.T) {
	t.Helper()
	if os.Getenv("WALLET_E2E_CERT_DIR") == "" {
		t.Skip("WALLET_E2E_CERT_DIR is not set: the wallet is not running over mTLS; run `make e2e` at the repository root")
	}
}

// clientTLS is the configuration of a client that holds the certificate of who; nil when the suite is not on mTLS.
func clientTLS(t *testing.T, who string) *tls.Config {
	t.Helper()
	dir := os.Getenv("WALLET_E2E_CERT_DIR")
	if dir == "" {
		return nil
	}
	cfg := tlsWithoutCertificate(t, dir)
	if who != "" {
		cert, err := tls.LoadX509KeyPair(filepath.Join(dir, who+"-chain.pem"), filepath.Join(dir, "keys", who+".key"))
		if err != nil {
			t.Fatalf("the certificate of %s: %v", who, err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg
}

func tlsWithoutCertificate(t *testing.T, dir string) *tls.Config {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "root.pem"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatalf("%s holds no certificate", dir)
	}
	return &tls.Config{RootCAs: roots, ServerName: os.Getenv("WALLET_E2E_TLS_SERVER_NAME")}
}

// dialWallet opens the gRPC connection of who ("" presents no certificate).
func dialWallet(t *testing.T, who string) *grpc.ClientConn {
	t.Helper()
	creds := credentials.TransportCredentials(insecure.NewCredentials())
	if cfg := clientTLS(t, who); cfg != nil {
		creds = credentials.NewTLS(cfg)
	}
	conn, err := grpc.NewClient(os.Getenv("WALLET_E2E_GRPC_ADDR"), grpc.WithTransportCredentials(creds),
		grpc.WithDisableServiceConfig()) // no TXT lookup, which some networks take seconds to answer
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// rawHTTPClient is the HTTP client of who for the API Pix with no token ("" presents no certificate).
func rawHTTPClient(t *testing.T, who string) *http.Client {
	t.Helper()
	c := &http.Client{Transport: contractTransport{&http.Transport{TLSClientConfig: clientTLS(t, who)}}}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

// httpClient is the HTTP client of who for the API Pix ("" presents no certificate). Over mTLS it calls with the bearer token
// the wallet issues to the certificate (OAuth 2.0 client credentials), asked for on the first call.
func httpClient(t *testing.T, who string) *http.Client {
	t.Helper()
	c := rawHTTPClient(t, who)
	if who != "" && os.Getenv("WALLET_E2E_CERT_DIR") != "" {
		c.Transport = &bearerTransport{base: c.Transport}
	}
	return c
}

// bearerTransport asks for a token at the host of the first request and adds it to every request.
type bearerTransport struct {
	base  http.RoundTripper
	mu    sync.Mutex
	token string
}

func (b *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	b.mu.Lock()
	if b.token == "" {
		tokenReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, req.URL.Scheme+"://"+req.URL.Host+"/oauth/token",
			strings.NewReader("grant_type=client_credentials"))
		if err != nil {
			b.mu.Unlock()
			return nil, err
		}
		tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := b.base.RoundTrip(tokenReq)
		if err != nil {
			b.mu.Unlock()
			return nil, err
		}
		var out struct {
			AccessToken string `json:"access_token"`
		}
		err = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || out.AccessToken == "" {
			b.mu.Unlock()
			return nil, fmt.Errorf("no access token: %d, %v", resp.StatusCode, err)
		}
		b.token = out.AccessToken
	}
	token := b.token
	b.mu.Unlock()
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+token)
	return b.base.RoundTrip(r)
}

// asCustomer is e with its gRPC and API Pix clients bound to the certificate of customer-<name>.
func (e env) asCustomer(t *testing.T, name string) env {
	t.Helper()
	needMTLS(t)
	who := "customer-" + name
	conn := dialWallet(t, who)
	e.keys, e.payments = walletv1.NewKeyServiceClient(conn), walletv1.NewPaymentServiceClient(conn)
	e.accounts, e.contests = walletv1.NewAccountServiceClient(conn), walletv1.NewContestServiceClient(conn)
	e.http = httpClient(t, who)
	return e
}

// dialPlain opens a gRPC connection in plain text, to see that the wallet does not answer it.
func dialPlain(t *testing.T) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(os.Getenv("WALLET_E2E_GRPC_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}
