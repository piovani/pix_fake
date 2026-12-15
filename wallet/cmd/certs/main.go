package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"pixfake/wallet/internal/channel"
	"pixfake/wallet/internal/platform/config"
)

func main() {
	cfg := config.Load()
	if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" || cfg.TLSRootsFile == "" {
		fmt.Fprintln(os.Stderr, "certs: WALLET_TLS_CERT, WALLET_TLS_KEY and WALLET_TLS_ROOTS name the wallet's certificate and the roots")
		os.Exit(2)
	}
	ch, err := channel.New(channel.Config{CertFile: cfg.TLSCertFile, KeyFile: cfg.TLSKeyFile, RootsFile: cfg.TLSRootsFile})
	if err != nil {
		fmt.Fprintln(os.Stderr, "certs:", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	channel.BuildReport(ctx, ch, cfg.STAURL, cfg.ISPB, nil, time.Now()).Render(os.Stdout)
}
