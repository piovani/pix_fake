// Package notify sends what is in the outbox to the notification service. The outbox is filled by the database, in the
// transaction of the event, so a notification survives the service being down; its id makes a second send harmless.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pixfake/wallet/internal/platform/clock"
)

const (
	batch    = 50
	maxDelay = time.Hour
)

type Sender struct {
	pool *pgxpool.Pool
	url  string
	http *http.Client
	now  func() time.Time
}

func New(pool *pgxpool.Pool, baseURL string) *Sender {
	return &Sender{pool: pool, url: strings.TrimRight(baseURL, "/") + "/notifications", http: &http.Client{Timeout: 5 * time.Second}, now: clock.Now}
}

type message struct {
	ID        string         `json:"id"`
	AccountID string         `json:"accountId"`
	Event     string         `json:"event"`
	Channel   string         `json:"channel"`
	Data      map[string]any `json:"data"`
	attempts  int
}

// Sweep sends what is due and returns how many the service took. It stops at the first that fails for a reason of the
// service, not of the message: the rest would fail the same way.
func (s *Sender) Sweep(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text, account_id::text, event, data, attempts FROM notification_outbox
		WHERE sent_at IS NULL AND failed_at IS NULL AND next_at <= $1 ORDER BY created_at, id LIMIT $2`, s.now(), batch)
	if err != nil {
		return 0, err
	}
	due, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m message, err error) {
		m.Channel = "push"
		return m, row.Scan(&m.ID, &m.AccountID, &m.Event, &m.Data, &m.attempts)
	})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, m := range due {
		status, err := s.send(ctx, m)
		switch {
		case err == nil && status < 300:
			if _, err := s.pool.Exec(ctx, `UPDATE notification_outbox SET sent_at = $2 WHERE id = $1`, m.ID, s.now()); err != nil {
				return sent, err
			}
			sent++
		case err == nil && status == http.StatusBadRequest:
			// sending it again would be refused again
			slog.ErrorContext(ctx, "notification refused", "id", m.ID, "event", m.Event)
			if _, err := s.pool.Exec(ctx, `UPDATE notification_outbox SET failed_at = $2 WHERE id = $1`, m.ID, s.now()); err != nil {
				return sent, err
			}
		default:
			delay := min(time.Second<<min(m.attempts, 12), maxDelay)
			_, uerr := s.pool.Exec(ctx, `UPDATE notification_outbox SET attempts = attempts + 1, next_at = $2 WHERE id = $1`, m.ID, s.now().Add(delay))
			if err == nil {
				err = fmt.Errorf("notify: the service answered %d", status)
			}
			return sent, errors.Join(err, uerr)
		}
	}
	return sent, nil
}

func (s *Sender) send(ctx context.Context, m message) (int, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}
