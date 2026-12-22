// Command worker is the wallet's second process. It applies what the SPI stream says about the payments the wallet
// sent, and runs the periodic jobs: resend what the SPI did not take, finish interrupted book transfers, report them,
// reconcile the wallet's keys with the DICT every 6 hours, and execute the scheduled payments that are due (Pix
// Agendado) and the charges of the Pix Automático. It also answers the payments and returns other banks send to the
// wallet and credits them when the SPI settles. For the MED, it follows the infraction reports and refunds the DICT has
// against the wallet: blocks the money reported, and returns it when a refund asks; and the contests of its customers:
// reports them (or opens a funds recovery), asks for the refund when the other bank agrees, and records what came back.
// The DICT's event notifications tell it when a funds recovery moves on.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"pixfake/wallet/internal/lifecycle"
	"pixfake/wallet/internal/locrec"
	"pixfake/wallet/internal/pixapi"
	"pixfake/wallet/internal/webhook"
	"sync"
	"syscall"
	"time"

	"pixfake/wallet/internal/automatic"
	"pixfake/wallet/internal/channel"
	"pixfake/wallet/internal/cob"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/notify"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/platform/db"
	"pixfake/wallet/internal/platform/telemetry"
	"pixfake/wallet/internal/schedule"
)

const (
	everyTick = 5 * time.Second
	// A reconciliation that finds a difference asks the DICT for a CID file per key type, and the DICT allows 40 a day
	// (CIDS_FILES_WRITE): every 6 hours, with 5 key types, stays at 20 even when a difference persists.
	keysCheckEvery = 6 * time.Hour
)

func main() {
	cfg := config.Load()
	clients, err := channel.Setup(cfg)
	if err != nil {
		slog.Error("channel", "err", err)
		os.Exit(1)
	}
	log, shutdown, err := telemetry.Setup(context.Background(), "wallet-worker", cfg.OTLP)
	if err != nil {
		slog.Error("telemetry", "err", err)
		os.Exit(1)
	}
	slog.SetDefault(log)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			slog.Warn("telemetry flush", "err", err)
		}
	}()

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

	accounts := customer.Ledger(pool).WithLimits(cfg.Limits)
	dict := pix.NewDictClient(cfg.DictBaseURL, cfg.ISPB, clients.Dict...)
	spi := pix.NewSPIClient(cfg.SPIBaseURL, cfg.ISPB, clients.SPI...)
	keyStore := pixkey.NewPostgres(pool)
	keys := pixkey.New(accounts, dict, keyStore, cfg.ISPB).WithClaims(dict, keyStore)
	payments := payment.New(accounts, keys, dict, spi, payment.NewPostgres(pool), cfg.ISPB).WithRisk(cfg.Risk)
	// checks the charges of the pacs.008 QRDN the wallet receives; the worker serves no location, so there is no signer
	payments.WithOwnCharges(cob.New(accounts, keys, payments, cob.NewPostgres(pool), nil, cfg.PublicHost, cfg.QRCity))
	fraud := med.New(dict, accounts, payments, med.NewPostgres(pool), med.Contact{Email: cfg.MEDContactEmail, Phone: cfg.MEDContactPhone})
	if err := fraud.ObserveDeadlines(); err != nil {
		slog.Error("med metrics", "err", err)
		os.Exit(1)
	}
	scheduled, err := schedule.New(accounts, schedule.NewPostgres(pool)).WithRunAt(cfg.ScheduleRunAt)
	if err != nil {
		slog.Error("WALLET_SCHEDULE_RUN_AT", "err", err)
		os.Exit(1)
	}
	scheduled.Handle(schedule.KindKey, schedule.PayKey(payments))
	// Pix Automático: the pain.* of the stream, and the charges paid on their date
	auto := automatic.New(accounts, scheduled, payments, spi, automatic.NewPostgres(pool), cfg.ISPB).
		WithCity(cfg.PayerMunicipality).WithRetries(cfg.AutomaticRetries, cfg.AutomaticRetryEvery).
		WithAllowToday(cfg.ScheduleAllowToday)
	// ...and as the receiver's PSP: the answers to its customers' recurrences, and the pacs.008 AUTO that pay them
	recurrences := automatic.NewReceiver(accounts, payments, spi, automatic.NewPostgres(pool), cfg.ISPB)
	auto.WithReceiver(recurrences)
	// confirmations with no request: the journeys of a composite QR code of the wallet's customers
	recurrences.WithJourneys(locrec.New(locrec.NewPostgres(pool), automatic.NewPostgres(pool),
		cob.New(accounts, keys, payments, cob.NewPostgres(pool), nil, cfg.PublicHost, cfg.QRCity), nil, cfg.PublicHost, cfg.QRCity, cfg.ISPB))
	payments.WithMessages(auto).WithRecurringCharges(recurrences)
	scheduled.Handle(automatic.Kind, auto)

	hookOptions, err := channel.WebhookOptions(cfg)
	if err != nil {
		slog.Error("webhook certificates", "err", err)
		os.Exit(1)
	}
	hooks := webhook.New(webhook.NewPostgres(pool), keys, hookOptions).WithRender(func(ctx context.Context, id string) ([]byte, error) {
		p, err := payments.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		returns, err := payments.ReturnsOf(ctx, id)
		if err != nil {
			return nil, err
		}
		return pixapi.CallbackBody(p, returns)
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("worker started", "spi", cfg.SPIBaseURL, "ispb", cfg.ISPB)
	var wg sync.WaitGroup
	wg.Add(6)
	if cfg.NotificationURL != "" {
		notifications := notify.New(pool, cfg.NotificationURL)
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					sweep(ctx, "notifications", notifications.Sweep)
				}
			}
		}()
	}
	go func() {
		defer wg.Done()
		// docs/security/data-retention.md: the periods are years and days, an hour late is on time
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			if changed, err := lifecycle.Sweep(ctx, pool, clock.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("job failed", "job", "retention", "err", err)
			} else if len(changed) > 0 {
				slog.Info("personal data no longer kept", "rows", changed)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := hooks.Sweep(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("job failed", "job", "webhooks", "err", err)
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		if err := payments.Consume(ctx, spi); err != nil {
			slog.Error("consume stopped", "err", err)
			stop()
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(everyTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				sweep(ctx, "resend", payments.SendPending)
				sweep(ctx, "finish-book", payments.CompleteBookTransfers)
				sweep(ctx, "report-book", payments.ReportBookTransfers)
				sweep(ctx, "orphans", payments.ReleaseOrphans)
				sweep(ctx, "med-reports", fraud.SyncReports)
				sweep(ctx, "med-refunds", fraud.SyncRefunds)
				sweep(ctx, "med-returns", fraud.ProcessRefunds)
				sweep(ctx, "med-contests", fraud.SyncContests)
				sweep(ctx, "med-events", fraud.SyncEvents)
				sweep(ctx, "claims", keys.SweepClaims)
				sweep(ctx, "limits", accounts.ApplyLimits)
			}
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(cfg.ScheduleEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				sweep(ctx, "scheduled", scheduled.RunDue)
				sweep(ctx, "automatic-track", auto.Track)
			}
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(keysCheckEvery)
		defer tick.Stop()
		for {
			checkKeys(ctx, keys)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	wg.Wait()
	slog.Info("worker stopped")
}

// checkKeys logs only how many keys disagree, by kind: the keys are CPFs, emails and phones, kept out of the logs.
// `cmd/keys check` lists them.
func checkKeys(ctx context.Context, keys *pixkey.Service) {
	findings, err := keys.Check(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("job failed", "job", "keys-check", "err", err)
		}
		return
	}
	if len(findings) == 0 {
		return
	}
	count := map[pixkey.Divergence]int{}
	for _, f := range findings {
		count[f.Kind]++
	}
	slog.WarnContext(ctx, "keys of the wallet disagree with the DICT, see cmd/keys check", "count", len(findings),
		"missing_in_dict", count[pixkey.MissingInDict], "data_differs", count[pixkey.DataDiffers], "only_in_dict", count[pixkey.OnlyInDict])
}

func sweep(ctx context.Context, did string, job func(context.Context) (int, error)) {
	switch n, err := job(ctx); {
	case err != nil && ctx.Err() == nil:
		slog.Warn("job failed", "job", did, "err", err)
	case n > 0:
		slog.Info("job done", "job", did, "count", n)
	}
}
