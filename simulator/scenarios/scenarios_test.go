package scenarios

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

// TestScenarios runs every scenario against a live environment; scripts/e2e.sh provides one, with the variables the
// simulator itself takes.
func TestScenarios(t *testing.T) {
	addr := os.Getenv("SIM_WALLET_ADDR")
	if addr == "" {
		t.Skip("SIM_WALLET_ADDR is not set: run `make e2e` at the repository root")
	}
	creds := insecure.NewCredentials()
	if cert := os.Getenv("SIM_WALLET_TLS_CERT"); cert != "" {
		pair, err := tls.LoadX509KeyPair(cert, os.Getenv("SIM_WALLET_TLS_KEY"))
		if err != nil {
			t.Fatal(err)
		}
		pem, err := os.ReadFile(os.Getenv("SIM_WALLET_TLS_ROOTS"))
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(pem)
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots,
			ServerName: os.Getenv("SIM_WALLET_TLS_SERVER_NAME"), Certificates: []tls.Certificate{pair}})
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds), grpc.WithDisableServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	world := World{Wallet: conn, SPI: os.Getenv("SIM_SPI_URL"), DICT: DICT{URL: os.Getenv("SIM_DICT_URL"),
		APIURL: os.Getenv("SIM_DICT_API_URL"), PKIDir: os.Getenv("SIM_PKI_DIR"), ServerName: os.Getenv("SIM_DICT_SERVER_NAME")}}

	for _, s := range All {
		t.Run(s.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			res, err := world.Run(ctx, s.Name)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range res.Steps {
				t.Log(step)
			}
			if res.Error != "" {
				t.Fatal(res.Error)
			}
		})
	}
}
