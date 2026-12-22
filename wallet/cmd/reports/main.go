// Command reports is for operations: it lists the book transfers whose report the SPI refused, and puts one back in line to be
// sent again once its cause is fixed.
//
//	reports list
//	reports resend <payment-id>
//	reports balance-check   fails when the money does not add up
//	reports audit <account-id>   what was done to the account, by whom and when
//	reports statement <account-id> [--from 2026-12-01] [--to 2027-01-01]   the statement as CSV
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

	"pixfake/wallet/internal/channel"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/invariant"
	"pixfake/wallet/internal/lifecycle"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/audit"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/platform/db"
)

func main() {
	if len(os.Args) < 2 || ((os.Args[1] == "resend" || os.Args[1] == "export-customer") && len(os.Args) != 3) || ((os.Args[1] == "statement" || os.Args[1] == "audit") && len(os.Args) < 3) || !slices.Contains([]string{"list", "resend", "balance-check", "statement", "audit", "export-customer"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "usage: reports list | reports resend <payment-id> | reports balance-check | reports export-customer <customer-id> | reports audit <account-id> | reports statement <account-id> [--from date] [--to date]")
		os.Exit(2)
	}
	cfg := config.Load()
	clients, err := channel.Setup(cfg)
	if err != nil {
		slog.Error("channel", "err", err)
		os.Exit(1)
	}
	ctx := audit.WithActor(context.Background(), "cli")
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if os.Args[1] == "export-customer" {
		if err := lifecycle.Export(ctx, pool, os.Args[2], os.Stdout); err != nil {
			slog.Error("export", "err", err)
			os.Exit(1)
		}
		return
	}

	if os.Args[1] == "audit" {
		trail, err := audit.Of(ctx, pool, os.Args[2])
		if err != nil {
			slog.Error("audit", "err", err)
			os.Exit(1)
		}
		for _, e := range trail {
			details, _ := json.Marshal(e.Details)
			fmt.Printf("%s\t%s\t%s\t%s\t%s\n", e.At.UTC().Format(time.RFC3339), e.Actor, e.Action, e.SubjectID, details)
		}
		return
	}

	if os.Args[1] == "balance-check" {
		findings, err := invariant.Check(ctx, pool)
		if err != nil {
			slog.Error("balance check", "err", err)
			os.Exit(1)
		}
		for _, f := range findings {
			fmt.Println(f)
		}
		if len(findings) > 0 {
			os.Exit(1)
		}
		return
	}

	accounts := customer.Ledger(pool)
	dict := pix.NewDictClient(cfg.DictBaseURL, cfg.ISPB, clients.Dict...)
	keys := pixkey.New(accounts, dict, pixkey.NewPostgres(pool), cfg.ISPB)
	payments := payment.New(accounts, keys, dict, pix.NewSPIClient(cfg.SPIBaseURL, cfg.ISPB, clients.SPI...), payment.NewPostgres(pool), cfg.ISPB)

	switch os.Args[1] {
	case "statement":
		in := payment.StatementInput{AccountID: os.Args[2]}
		flags := flag.NewFlagSet("statement", flag.ExitOnError)
		from, to := flags.String("from", "", "first day, or instant, included"), flags.String("to", "", "day, or instant, not included")
		_ = flags.Parse(os.Args[3:])
		var ferr, terr error
		in.From, ferr = parseDate(*from)
		in.To, terr = parseDate(*to)
		if err := errors.Join(ferr, terr); err != nil {
			slog.Error("statement", "err", err)
			os.Exit(2)
		}
		if err := payments.ExportStatement(ctx, os.Stdout, in); err != nil {
			slog.Error("statement", "err", err)
			os.Exit(1)
		}
	case "list":
		refused, err := payments.RejectedReports(ctx)
		if err != nil {
			slog.Error("list", "err", err)
			os.Exit(1)
		}
		for _, p := range refused {
			fmt.Printf("%s\t%s\t%s\t%d\n", p.ID, p.EndToEndID, p.ReportReason, p.AmountCents)
		}
	case "resend":
		ok, err := payments.ResendReport(ctx, os.Args[2])
		if err != nil {
			slog.Error("resend", "err", err)
			os.Exit(1)
		}
		if !ok {
			fmt.Fprintln(os.Stderr, "that payment has no refused report")
			os.Exit(1)
		}
		fmt.Println("the worker will send it again")
	}
}

// parseDate reads a day of Brasília or an RFC 3339 instant; empty is no bound.
func parseDate(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	brasilia, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.Time{}, err
	}
	return time.ParseInLocation(time.DateOnly, s, brasilia)
}
