// Command pix-wallet-mcp exposes one account of the wallet to an AI agent through the Model Context Protocol, over
// standard input and output. See README.md.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func load() (settings, error) {
	cfg := settings{Account: os.Getenv("WALLET_MCP_ACCOUNT"), Payments: os.Getenv("WALLET_MCP_ALLOW_PAYMENTS") == "true"}
	if cfg.Account == "" {
		return cfg, errors.New("WALLET_MCP_ACCOUNT, the account the agent works on, is needed")
	}
	for _, c := range []struct {
		name, fallback string
		into           *int64
	}{{"WALLET_MCP_MAX_CENTS", "10000", &cfg.MaxCents}, {"WALLET_MCP_SESSION_CENTS", "50000", &cfg.SessionCents}} {
		n, err := strconv.ParseInt(env(c.name, c.fallback), 10, 64)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("%s is a positive number of cents", c.name)
		}
		*c.into = n
	}
	return cfg, nil
}

// transport is mTLS with the certificate of who the agent acts for (phase 8), or plain text when nothing is set. A
// partial setting is an error, so that a misconfigured start does not fall back to plain text.
func transport() (credentials.TransportCredentials, error) {
	cert, key, roots := os.Getenv("WALLET_MCP_TLS_CERT"), os.Getenv("WALLET_MCP_TLS_KEY"), os.Getenv("WALLET_MCP_TLS_ROOTS")
	if cert == "" && key == "" && roots == "" {
		return insecure.NewCredentials(), nil
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("WALLET_MCP_TLS_CERT and WALLET_MCP_TLS_KEY: %w", err)
	}
	raw, err := os.ReadFile(roots)
	if err != nil {
		return nil, fmt.Errorf("WALLET_MCP_TLS_ROOTS: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(raw) {
		return nil, errors.New("WALLET_MCP_TLS_ROOTS holds no certificate")
	}
	return credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{pair}, RootCAs: pool,
		ServerName: os.Getenv("WALLET_MCP_TLS_SERVER_NAME"), MinVersion: tls.VersionTLS12}), nil
}

func main() {
	// standard output is the protocol's: the log goes to standard error
	cfg, err := load()
	if err != nil {
		log.Fatal(err)
	}
	creds, err := transport()
	if err != nil {
		log.Fatal(err)
	}
	conn, err := grpc.NewClient(env("WALLET_MCP_ADDR", "localhost:9090"), grpc.WithTransportCredentials(creds), grpc.WithDisableServiceConfig())
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	w := wallet{accounts: walletv1.NewAccountServiceClient(conn), keys: walletv1.NewKeyServiceClient(conn),
		payments: walletv1.NewPaymentServiceClient(conn), schedules: walletv1.NewScheduleServiceClient(conn)}
	if err := newServer(cfg, w).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Print(err)
	}
}
