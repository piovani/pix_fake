// Package scenarios are named walks through the environment, run by the simulator (its page, or make scenario) and by
// the end-to-end tests. They move the controlled clock instead of waiting, so the wallet needs
// WALLET_CLOCK_CONTROL=true and WALLET_SCHEDULE_EVERY short.
package scenarios

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	walletv1 "pixfake/wallet/gen/wallet/v1"
)

// The test data of the seeds.
const (
	anaID, anaAccount, anaTaxID = "0a1b2c3d-0001-4000-8000-000000000001", "00123456", "52998224725"
	brunoPhone                  = "+5511999990002" // of the wallet: no DICT statistics, so no fraud marker can be on him
	carlosPhone, carlosTaxID    = "+5521999990003", "39053344705"
	walletISPB, alfa, beta      = "99000001", "99000002", "99000003"
	mercadinhoAccount           = "00678901"
)

var brasilia = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return loc
}()

// World is what a scenario reaches: the wallet's gRPC, the DICT and the SPI mock's control port.
type World struct {
	Wallet *grpc.ClientConn
	DICT   DICT
	SPI    string
}

type Scenario struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	run     func(*run) error
}

// All are the scenarios, in the order they are listed.
var All = []Scenario{
	{"night-limit", 1, "A night limit refuses at 22h what passes at 10h", nightLimit},
	{"scheduled-on-holiday", 1, "A payment scheduled for a holiday is made on it", scheduledOnHoliday},
	{"automatic-without-balance", 1, "A Pix Automático charge finds no balance, then is paid on a retry", automaticWithoutBalance},
	{"contest-funds-recovery", 1, "A contested payment comes back through a funds recovery", contestFundsRecovery},
}

type Result struct {
	Steps []string `json:"steps"`
	Error string   `json:"error,omitempty"`
}

// one at a time: they share the clock
var mu sync.Mutex

// Run runs the named scenario, starting and ending on the real time.
func (w World) Run(ctx context.Context, name string) (Result, error) {
	for _, s := range All {
		if s.Name != name {
			continue
		}
		mu.Lock()
		defer mu.Unlock()
		r := &run{ctx: ctx, w: w,
			clock: walletv1.NewClockServiceClient(w.Wallet), accounts: walletv1.NewAccountServiceClient(w.Wallet),
			payments: walletv1.NewPaymentServiceClient(w.Wallet), schedules: walletv1.NewScheduleServiceClient(w.Wallet),
			automatic: walletv1.NewAutomaticServiceClient(w.Wallet), contests: walletv1.NewContestServiceClient(w.Wallet),
		}
		err := r.reset()
		if err == nil {
			err = s.run(r)
		}
		r.ctx = context.WithoutCancel(ctx)
		err = errors.Join(err, r.reset(), r.sleep(time.Second)) // until the worker reads it back
		out := Result{Steps: r.steps}
		if err != nil {
			out.Error = err.Error()
		}
		return out, nil
	}
	return Result{}, fmt.Errorf("no scenario named %q", name)
}

type run struct {
	ctx   context.Context
	w     World
	steps []string

	clock     walletv1.ClockServiceClient
	accounts  walletv1.AccountServiceClient
	payments  walletv1.PaymentServiceClient
	schedules walletv1.ScheduleServiceClient
	automatic walletv1.AutomaticServiceClient
	contests  walletv1.ContestServiceClient
}

func (r *run) say(format string, args ...any) {
	r.steps = append(r.steps, fmt.Sprintf(format, args...))
}

// --- time ---

func (r *run) now() (time.Time, error) {
	res, err := r.clock.GetClock(r.ctx, &walletv1.GetClockRequest{})
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock (is WALLET_CLOCK_CONTROL=true?): %w", err)
	}
	return res.GetNow().AsTime().In(brasilia), nil
}

// moveTo takes the three clocks to an instant.
func (r *run) moveTo(t time.Time) error {
	body := fmt.Sprintf(`{"instant":%q}`, t.UTC().Format(time.RFC3339))
	for _, base := range []string{r.w.DICT.URL, r.w.SPI} {
		if err := r.http(http.MethodPost, base+"/mock/clock", body, nil, http.StatusOK, nil); err != nil {
			return err
		}
	}
	if _, err := r.clock.SetClock(r.ctx, &walletv1.SetClockRequest{To: &walletv1.SetClockRequest_Instant{Instant: timestamppb.New(t)}}); err != nil {
		return err
	}
	r.say("clock moved to %s", t.In(brasilia).Format("2006-01-02 15:04"))
	return r.sleep(time.Second) // the worker reads the clock every 200ms
}

func (r *run) reset() error {
	var errs []error
	for _, base := range []string{r.w.DICT.URL, r.w.SPI} {
		errs = append(errs, r.http(http.MethodDelete, base+"/mock/clock", "", nil, http.StatusOK, nil))
	}
	_, err := r.clock.SetClock(r.ctx, &walletv1.SetClockRequest{})
	return errors.Join(append(errs, err)...)
}

// nextHour is the first time after now that the clocks of Brasília show hour.
func nextHour(now time.Time, hour int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, brasilia)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// --- waiting and calling ---

func (r *run) sleep(d time.Duration) error {
	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// until waits for something the services do on their own.
func (r *run) until(what string, done func() (bool, error)) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		ok, err := done()
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("waited too long for %s: %v", what, err)
		}
		if err := r.sleep(300 * time.Millisecond); err != nil {
			return err
		}
	}
}

func (r *run) http(method, url, body string, header map[string]string, want int, decode func([]byte) error) error {
	req, err := http.NewRequestWithContext(r.ctx, method, url, bytes.NewReader([]byte(body)))
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != want {
		return fmt.Errorf("%s %s = %d: %.300s", method, url, resp.StatusCode, raw)
	}
	if decode != nil {
		return decode(raw)
	}
	return nil
}

func (r *run) spi(method, path, body string, want int, out any) error {
	var decode func([]byte) error
	if out != nil {
		decode = func(raw []byte) error { return json.Unmarshal(raw, out) }
	}
	return r.http(method, r.w.SPI+path, body, map[string]string{"Content-Type": "application/json"}, want, decode)
}

// pay resolves a key and pays it from Ana's account.
func (r *run) pay(key string, cents int64) (*walletv1.Payment, error) {
	res, err := r.payments.ResolveKey(r.ctx, &walletv1.ResolveKeyRequest{AccountId: anaID, Key: key})
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", key, err)
	}
	paid, err := r.payments.CreatePayment(r.ctx, &walletv1.CreatePaymentRequest{ResolutionId: res.GetResolutionId(), AmountCents: cents,
		AcknowledgeRisk: true})
	return paid.GetPayment(), err
}

func (r *run) balance() (int64, error) {
	res, err := r.accounts.GetBalance(r.ctx, &walletv1.GetBalanceRequest{AccountId: anaID})
	return res.GetAvailableCents(), err
}

// receive has Banco Alfa pay Ana and waits for the money.
func (r *run) receive(cents int64) error {
	before, err := r.balance()
	if err != nil {
		return err
	}
	money := fmt.Sprintf(`{"from":%q,"to":%q,"to_account":%q,"amount":%q}`, alfa, walletISPB, anaAccount, reais(cents))
	if err := r.spi(http.MethodPost, "/mock/inbound/payments", money, http.StatusCreated, nil); err != nil {
		return err
	}
	return r.until("the money arriving", func() (bool, error) {
		b, err := r.balance()
		return b >= before+cents, fmt.Errorf("balance %d, %v", b, err)
	})
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func reais(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }
