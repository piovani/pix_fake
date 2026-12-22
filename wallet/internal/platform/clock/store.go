package clock

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errBadChange = errors.New("clock: give an instant or an offset")

const pollEvery = 200 * time.Millisecond

// Save writes the offset every process of this database runs on.
func Save(ctx context.Context, pool *pgxpool.Pool, d time.Duration) error {
	_, err := pool.Exec(ctx, `INSERT INTO clock_offset (singleton, offset_ns) VALUES (true, $1)
		ON CONFLICT (singleton) DO UPDATE SET offset_ns = $1`, int64(d))
	if err == nil {
		Set(d)
	}
	return err
}

func load(ctx context.Context, pool *pgxpool.Pool) error {
	var ns int64
	err := pool.QueryRow(ctx, `SELECT offset_ns FROM clock_offset`).Scan(&ns)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	if err == nil {
		Set(time.Duration(ns))
	}
	return err
}

// Start makes this process follow the controlled clock until ctx ends. With control off it does nothing, and an
// initial offset is an error: a clock must not be moved outside development.
func Start(ctx context.Context, pool *pgxpool.Pool, control bool, initial string) error {
	if !control {
		if initial != "" {
			return errors.New("clock: WALLET_CLOCK_OFFSET needs WALLET_CLOCK_CONTROL=true, which is for development only")
		}
		return nil
	}
	slog.WarnContext(ctx, "the clock can be moved: development only")
	if initial != "" {
		d, err := time.ParseDuration(initial)
		if err != nil {
			return err
		}
		if err := Save(ctx, pool, d); err != nil {
			return err
		}
	}
	if err := load(ctx, pool); err != nil {
		return err
	}
	go func() {
		t := time.NewTicker(pollEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := load(ctx, pool); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "read the clock", "err", err)
				}
			}
		}
	}()
	return nil
}
