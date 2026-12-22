// Command clock moves the clock of a development wallet: api and worker follow within a second.
//
//	clock set <duration>   such as 24h or -1h, from the real time
//	clock at <instant>     RFC 3339; it keeps running from there
//	clock reset
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"pixfake/wallet/internal/platform/clock"
	"pixfake/wallet/internal/platform/config"
	"pixfake/wallet/internal/platform/db"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cfg := config.Load()
	if !cfg.ClockControl {
		return fmt.Errorf("WALLET_CLOCK_CONTROL=true is needed: the clock is only moved in development")
	}
	var change clock.Change
	switch {
	case len(args) == 2 && args[0] == "set":
		change.Offset = args[1]
	case len(args) == 2 && args[0] == "at":
		t, err := time.Parse(time.RFC3339, args[1])
		if err != nil {
			return err
		}
		change.Instant = &t
	case len(args) == 1 && args[0] == "reset":
		change.Offset = "0"
	default:
		return fmt.Errorf("usage: clock set <duration> | clock at <instant> | clock reset")
	}
	d, err := clock.OffsetOf(change)
	if err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := clock.Save(ctx, pool, d); err != nil {
		return err
	}
	fmt.Println(clock.Now().Format(time.RFC3339))
	return nil
}
