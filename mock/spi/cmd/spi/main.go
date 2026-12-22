// Command spi runs the SPI mock (the Bacen instant payment system).
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/mock/spi/internal/automatic"
	"pixfake/mock/spi/internal/charge"
	"pixfake/mock/spi/internal/config"
	"pixfake/mock/spi/internal/control"
	"pixfake/mock/spi/internal/dictfeed"
	"pixfake/mock/spi/internal/fault"
	"pixfake/mock/spi/internal/httpapi"
	"pixfake/mock/spi/internal/pix"
	"pixfake/mock/spi/internal/pki"
	"pixfake/mock/spi/internal/postgres"
	"pixfake/mock/spi/internal/spi"
	"pixfake/mock/spi/internal/telemetry"
)

func main() {
	cfg := config.Load()
	log, shutdown, err := telemetry.Setup(context.Background(), "spi-mock", cfg.OTLP)
	if err != nil {
		slog.Error("telemetry", "error", err)
		os.Exit(1)
	}
	err = run(cfg, log)
	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = shutdown(flushCtx)
	if err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

// jwsCerts are the names scripts/pki-seed.sh gives the certificates that sign charge payloads. An indirect participant
// needs its own: it signs them, though its messages are signed by the one that settles for it.
var jwsCerts = map[string]string{"99000001": "wallet-jws", "99000002": "alfa-jws", "99000003": "beta-jws", "99000004": "gama-jws"}

func run(cfg config.Config, log *slog.Logger) error {
	if err := charge.CheckBase(cfg.PublicURL); err != nil {
		return fmt.Errorf("SPI_PUBLIC_URL does not fit in a dynamic QR code: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}
	if err := postgres.Migrate(ctx, pool); err != nil {
		return err
	}

	repo := postgres.NewRepository(pool)
	svc := spi.NewService(repo, cfg.PollWait)
	participants := pix.DefaultParticipants()
	charges := charge.New(repo, repo, participants, cfg.PublicURL)
	auto := automatic.New(svc, repo, repo, participants, log).WithQR(charges)
	proc := pix.NewProcessor(svc, repo, participants, automatic.Responder{Automatic: auto,
		Next: charge.Responder{Charges: charges, Next: pix.AccountResponder{Accounts: repo}}}, log)
	proc.Timeout = cfg.Timeout
	proc.Automatic = auto
	proc.OnSettled = func(ctx context.Context, p pix.Payment) error {
		return errors.Join(charges.OnSettled(ctx, p), auto.OnSettled(ctx, p))
	}
	proc.OnRejected = func(ctx context.Context, p pix.Payment) error {
		return errors.Join(charges.OnRejected(ctx, p), auto.OnRejected(ctx, p))
	}
	svc.SetHandler(proc)
	var guard *pki.Guard
	var rotation *pki.Rotation
	signingFaults := &pki.Faults{}
	if cfg.PKIMode {
		g, err := pki.New(pki.Config{Root: cfg.PKIRoot, Intermediate: cfg.PKIInter, ServerCert: cfg.PKIServerCert,
			ServerKey: cfg.PKIServerKey, STAURL: cfg.STAURL, STAToken: cfg.STAToken, Env: cfg.STAEnv,
			Refresh: cfg.PKIRefresh, MinRefresh: cfg.PKIMinRefresh})
		if err != nil {
			return err
		}
		guard = g
		proc.Verify = guard.VerifyMessage
		charges.WithCertificates(pki.Chains(cfg.PKISimDir, jwsCerts))
		rotation = &pki.Rotation{STAURL: cfg.STAURL, NextCert: filepath.Join(cfg.PKISimDir, "certs", "bc-sign-next.pem")}
		svc.Sign = pki.Signers(cfg.PKISimDir, map[string]string{pix.SPIISPB: "bc-sign", "99000002": "alfa-pia", "99000003": "beta-pia"}, rotation, signingFaults, pix.SPIISPB)
		svc.Seal = func(body []byte) ([]byte, error) { return svc.Sign(pix.SPIISPB, body) }
	}
	go proc.RunExpiry(ctx, min(time.Second, cfg.Timeout/2))
	go auto.RunPayer(ctx, time.Second)
	if cfg.DICTURL != "" {
		go dictfeed.New(cfg.DICTURL, repo, log).Run(ctx, time.Second)
		charges.WithKeys(charge.NewDICT(cfg.DICTURL))
		log.Info("telling the DICT of settled payments and checking charge keys there", "url", cfg.DICTURL)
	}
	go svc.RunRetention(ctx, time.Hour, cfg.Retention, func(deleted int64, err error) {
		if err != nil {
			log.Error("delete old messages", "error", err)
		} else if deleted > 0 {
			log.Info("deleted old messages", "count", deleted)
		}
	})
	faults := &fault.Set{}
	api := httpapi.New(svc, log, pool.Ping).WithParticipants(participants.Connected).WithFaults(faults).WithSites(auto.Public(charges.Public()))
	if cfg.Control {
		ctl := control.New(svc, repo, participants, faults)
		ctl.Charges = charges.Control()
		ctl.Automatic = auto.Control()
		handler := ctl.Handler()
		if rotation != nil {
			mux := http.NewServeMux()
			mux.Handle("/mock/signing", rotation)
			mux.Handle("/mock/signing-faults", signingFaults)
			mux.Handle("/mock/", handler)
			handler = mux
		}
		api.WithControl(handler)
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           telemetry.Handler(api.Handler(), "spi-mock"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// A read waits for messages (long polling), so the write timeout must exceed the wait.
		WriteTimeout: cfg.PollWait + 30*time.Second,
		IdleTimeout:  60 * time.Second,
	}
	servers := []*http.Server{srv}
	errCh := make(chan error, 3)
	if cfg.PKIMode {
		api.WithAuth(guard)
		srv.Handler = telemetry.Handler(api.APIHandler(), "spi-mock")
		srv.TLSConfig = guard.TLSConfig()
		go func() {
			log.Info("SPI mock listening with mTLS", "addr", cfg.Addr, "env", cfg.STAEnv)
			errCh <- srv.ListenAndServeTLS("", "")
		}()
	} else {
		go func() {
			log.Info("SPI mock listening", "addr", cfg.Addr)
			errCh <- srv.ListenAndServe()
		}()
	}
	if cfg.AdminAddr != "" {
		admin := &http.Server{
			Addr:              cfg.AdminAddr,
			Handler:           telemetry.Handler(api.AdminHandler(), "spi-mock"),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		servers = append(servers, admin)
		go func() {
			log.Info("SPI mock admin listening", "addr", cfg.AdminAddr)
			errCh <- admin.ListenAndServe()
		}()
	}

	if cfg.PKIMode && cfg.QRAddr != "" {
		// payers have no client certificate, so the locations are a site of their own, not the mTLS port
		pair, err := tls.LoadX509KeyPair(cfg.QRCert, cfg.QRKey)
		if err != nil {
			return fmt.Errorf("the certificate of the QR code site: %w", err)
		}
		site := &http.Server{
			Addr:              cfg.QRAddr,
			Handler:           telemetry.Handler(api.SiteHandler(), "spi-mock"),
			TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}},
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		servers = append(servers, site)
		go func() {
			log.Info("SPI mock QR code site listening", "addr", cfg.QRAddr)
			errCh <- site.ListenAndServeTLS("", "")
		}()
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var errs []error
	for _, s := range servers {
		if err := s.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
