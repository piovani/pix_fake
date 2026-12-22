// Command reports is for operations: it lists the book transfers whose report the SPI refused, and puts one back in line to be
// sent again once its cause is fixed.
//
//	reports list
//	reports resend <payment-id>
//	reports balance-check   fails when the money does not add up
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"pixfake/wallet/internal/channel"
	"pixfake/wallet/internal/customer"
	"pixfake/wallet/internal/invariant"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
	"pixfake/wallet/internal/pixkey"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/platform/db"
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] == "resend" && len(os.Args) != 3) || !slices.Contains([]string{"list", "resend", "balance-check"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "usage: reports list | reports resend <payment-id> | reports balance-check")
		os.Exit(2)
	}
	cfg := config.Load()
	clients, err := channel.Setup(cfg)
	if err != nil {
		slog.Error("channel", "err", err)
		os.Exit(1)
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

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
