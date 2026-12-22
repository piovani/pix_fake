// Command api runs the wallet's gRPC API, and on HTTP its API Pix and the locations of its dynamic QR codes. The worker (cmd/worker) is a separate process.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"pixfake/wallet/internal/backoffice"
	"pixfake/wallet/internal/locrec"
	"pixfake/wallet/internal/webhook"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/channel"
	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/contact"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/grpcapi"
	"pixfake/wallet/internal/identity"
	"pixfake/wallet/internal/jws"
	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/oauth"
	"pixfake/wallet/internal/openfinance"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixapi"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/platform/db"
	"pixfake/wallet/internal/platform/telemetry"
	"pixfake/wallet/internal/schedule"
)

func main() {
	cfg := config.Load()
	clients, err := channel.Setup(cfg)
	if err != nil {
		slog.Error("channel", "err", err)
		os.Exit(1)
	}
	log, shutdown, err := telemetry.Setup(context.Background(), "wallet-api", cfg.OTLP)
	if err != nil {
		slog.Error("telemetry", "err", err)
		os.Exit(1)
	}
	slog.SetDefault(log)
	defer flush(shutdown)

	if err := cob.CheckHost(cfg.PublicHost); err != nil {
		slog.Error("WALLET_PUBLIC_HOST does not fit in a dynamic QR code", "err", err)
		os.Exit(1)
	}
	if !pix.ValidMunicipality(cfg.PayerMunicipality) {
		slog.Error("WALLET_PAYER_MUNICIPALITY is not a code of the IBGE table (7 digits)", "value", cfg.PayerMunicipality)
		os.Exit(1)
	}

	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}

	pool, err := db.Connect(context.Background(), cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := clock.Start(context.Background(), pool, cfg.ClockControl, cfg.ClockOffset); err != nil {
		log.Error("clock", "err", err)
		os.Exit(1)
	}

	lis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		slog.Error("listen", "addr", cfg.GRPCAddr, "err", err)
		os.Exit(1)
	}
	httpLis, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		slog.Error("listen", "addr", cfg.HTTPAddr, "api", "pix", "err", err)
		os.Exit(1)
	}
	pkiOn := cfg.PKIMode == "on"
	if pkiOn {
		cfg.QRLocationScheme = "https"
	}
	accounts := customer.Ledger(pool).WithLimits(cfg.Limits)
	dict := pix.NewDictClient(cfg.DictBaseURL, cfg.ISPB, clients.Dict...)
	keyStore := pixkey.NewPostgres(pool)
	keys := pixkey.New(accounts, dict, keyStore, cfg.ISPB).WithClaims(dict, keyStore)
	payments := payment.New(accounts, keys, dict, pix.NewSPIClient(cfg.SPIBaseURL, cfg.ISPB, clients.SPI...), payment.NewPostgres(pool), cfg.ISPB).WithRisk(cfg.Risk).WithCity(cfg.QRCity).
		WithCharges(pix.NewLocationClient(cfg.QRLocationScheme, clients.Locations...)).WithMunicipality(cfg.PayerMunicipality).
		WithWithdrawalLimits(cfg.WithdrawalDayLimitCents, cfg.WithdrawalNightLimitCents)
	jku := cfg.QRLocationScheme + "://" + cfg.PublicHost + "/qr/v2/jwks"
	var signer *jws.Signer
	var site *tls.Certificate
	if pkiOn {
		signer, site, err = siteIdentity(cfg, jku)
	} else {
		signer, err = newSigner(cfg.QRSigningKeyFile, jku)
	}
	if err != nil {
		slog.Error("signing key", "file", cfg.QRSigningKeyFile, "err", err)
		os.Exit(1)
	}
	charges := cob.New(accounts, keys, payments, cob.NewPostgres(pool), signer, cfg.PublicHost, cfg.QRCity).
		WithPastDue(cfg.CobVAllowPastDue).WithISPB(cfg.ISPB)
	payments.WithOwnCharges(charges)
	recurrences := automatic.NewReceiver(accounts, payments, pix.NewSPIClient(cfg.SPIBaseURL, cfg.ISPB, clients.SPI...), automatic.NewPostgres(pool),
		cfg.ISPB).WithAllowToday(cfg.ScheduleAllowToday)
	schedules := schedule.New(accounts, schedule.NewPostgres(pool)).WithAllowToday(cfg.ScheduleAllowToday)
	auto := automatic.New(accounts, schedules, payments, pix.NewSPIClient(cfg.SPIBaseURL, cfg.ISPB, clients.SPI...),
		automatic.NewPostgres(pool), cfg.ISPB).WithCity(cfg.PayerMunicipality).
		WithLocations(pix.NewLocationClient(cfg.QRLocationScheme, clients.Locations...))
	payments.WithRecurrences(auto)
	auto.WithReceiver(recurrences)
	customers := customer.New(customer.NewPostgres(pool))
	contests := med.New(dict, accounts, payments, med.NewPostgres(pool), med.Contact{Email: cfg.MEDContactEmail, Phone: cfg.MEDContactPhone})
	if err := cfg.CheckServerMTLS(); err != nil {
		slog.Error("server identity", "err", err)
		os.Exit(1)
	}
	grpcOptions := []grpc.ServerOption{grpc.StatsHandler(otelgrpc.NewServerHandler())}
	hookOptions, err := channel.WebhookOptions(cfg)
	if err != nil {
		slog.Error("webhook certificates", "err", err)
		os.Exit(1)
	}
	pixServer := pixapi.New(charges, payments, signer.JWKS()).WithAccounts(accounts).WithRecurrences(recurrences).
		WithWebhooks(webhook.New(webhook.NewPostgres(pool), keys, hookOptions)).
		WithLocRec(locrec.New(locrec.NewPostgres(pool), automatic.NewPostgres(pool), charges, signer, cfg.PublicHost, cfg.QRCity, cfg.ISPB))
	if cfg.ServerMTLS == "on" {
		verifier, err := identity.NewVerifier(identity.Config{RootsFile: cfg.TLSRootsFile, CertFile: cfg.ServerCertFile, KeyFile: cfg.ServerKeyFile, Env: cfg.PKIEnv})
		if err != nil {
			slog.Error("server identity", "err", err)
			os.Exit(1)
		}
		grpcOptions = append(grpcOptions, grpcapi.Identity(verifier)...)
		pixServer.WithIdentity(verifier, customers).WithOAuth(oauth.NewIssuer())
		httpLis = tls.NewListener(httpLis, verifier.TLSConfig())
		slog.Info("the servers require a client certificate", "env", cfg.PKIEnv)
	} else {
		slog.Warn("the identity of a caller is a header: WALLET_SERVER_MTLS is off")
	}
	handler := pixServer.Handler()
	var qrWeb *http.Server
	if cfg.ServerMTLS == "on" || pkiOn {
		qrLis, err := net.Listen("tcp", cfg.QRAddr)
		if err != nil {
			slog.Error("listen", "addr", cfg.QRAddr, "api", "qr", "err", err)
			os.Exit(1)
		}
		if site != nil {
			qrLis = tls.NewListener(qrLis, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*site}})
		}
		qrWeb = &http.Server{Addr: cfg.QRAddr, Handler: onlyUnder(handler, "/qr/"), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			slog.Info("listening", "addr", cfg.QRAddr, "api", "qr")
			if err := qrWeb.Serve(qrLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("serve qr", "err", err)
			}
		}()
		handler = onlyUnder(handler, "/api/", "/oauth/")
	}
	web := &http.Server{Addr: cfg.HTTPAddr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		slog.Info("listening", "addr", cfg.HTTPAddr, "api", "pix")
		if err := web.Serve(httpLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serve http", "err", err)
		}
	}()

	grpcOptions = append(grpcOptions, grpcapi.Authorization(customers, grpcapi.NewOwners(payments, contests, schedules), cfg.RequireActor))
	srv := grpcapi.New(accounts, keys, payments, grpcOptions...)
	grpcapi.RegisterContests(srv, contests)
	grpcapi.RegisterSchedules(srv, schedules)
	grpcapi.RegisterContacts(srv, contact.New(contact.NewPostgres(pool), cfg.MaxContacts))
	grpcapi.RegisterAutomatic(srv, auto)
	var holder openfinance.Holder
	if cfg.OpenFinanceURL != "" {
		holder = openfinance.NewClient(cfg.OpenFinanceURL, cfg.OpenFinanceToken, cfg.OpenFinanceCNPJ, openfinance.DefaultHTTP())
	}
	grpcapi.RegisterOpenFinance(srv, openfinance.New(accounts, keys, dict, holder, openfinance.NewPostgres(pool), cfg.ISPB))
	if cfg.ClockControl {
		grpcapi.RegisterClock(srv, func(ctx context.Context, d time.Duration) error { return clock.Save(ctx, pool, d) })
	}

	var ops *http.Server
	if cfg.BackofficeOperators != "" {
		operators, err := backoffice.Operators(cfg.BackofficeOperators)
		if err != nil {
			slog.Error("backoffice", "err", err)
			os.Exit(1)
		}
		ops = &http.Server{Addr: cfg.BackofficeAddr, Handler: backoffice.New(contests, payments, accounts, operators).Handler(),
			ReadHeaderTimeout: 5 * time.Second}
		opsLis, err := net.Listen("tcp", cfg.BackofficeAddr)
		if err != nil {
			slog.Error("listen", "addr", cfg.BackofficeAddr, "api", "backoffice", "err", err)
			os.Exit(1)
		}
		go func() {
			slog.Info("listening", "addr", cfg.BackofficeAddr, "api", "backoffice")
			if err := ops.Serve(opsLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("serve backoffice", "err", err)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		slog.Info("shutting down")
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = web.Shutdown(shut)
		if ops != nil {
			_ = ops.Shutdown(shut)
		}
		if qrWeb != nil {
			_ = qrWeb.Shutdown(shut)
		}
		srv.GracefulStop()
	}()

	slog.Info("listening", "addr", cfg.GRPCAddr)
	if err := srv.Serve(lis); err != nil {
		slog.Error("serve", "err", err)
	}
}

func newSigner(file, jku string) (*jws.Signer, error) {
	if file == "" {
		slog.Warn("WALLET_QR_SIGNING_KEY_FILE is empty: the QR signing key is ephemeral, so run a single API instance")
		return jws.NewSigner(jku)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return jws.NewSignerFromPEM(data, jku)
}

// siteIdentity loads what the wallet's QR code site needs with PKI on: its CERTQRC and the certificate, with its
// chain, that signs the payloads. An ephemeral key has no certificate, so there is none here.
func siteIdentity(cfg config.Config, jku string) (*jws.Signer, *tls.Certificate, error) {
	if cfg.QRAddr == "" || cfg.QRCertFile == "" || cfg.QRKeyFile == "" || cfg.QRSignCertFile == "" || cfg.QRSignKeyFile == "" {
		return nil, nil, errors.New("WALLET_QR_ADDR, WALLET_QR_CERT, WALLET_QR_KEY, WALLET_QR_SIGN_CERT and WALLET_QR_SIGN_KEY are required with WALLET_PKI_MODE=on")
	}
	site, err := tls.LoadX509KeyPair(cfg.QRCertFile, cfg.QRKeyFile)
	if err != nil {
		return nil, nil, err
	}
	pair, err := tls.LoadX509KeyPair(cfg.QRSignCertFile, cfg.QRSignKeyFile)
	if err != nil {
		return nil, nil, err
	}
	var chain []*x509.Certificate
	for _, der := range pair.Certificate {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, nil, err
		}
		chain = append(chain, cert)
	}
	signer, err := newSigner(cfg.QRSignKeyFile, jku)
	if err != nil {
		return nil, nil, err
	}
	signer, err = signer.WithChain(chain)
	return signer, &site, err
}

func flush(shutdown func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		slog.Warn("telemetry flush", "err", err)
	}
}

// onlyUnder serves h for the paths that start with prefix and answers 404 to the rest, so a listener carries one of the two
// halves of the API Pix server.
func onlyUnder(h http.Handler, prefixes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, prefix := range prefixes {
			if strings.HasPrefix(r.URL.Path, prefix) {
				h.ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
}
