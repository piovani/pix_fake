package e2e

import (
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/seed"
)

func scheduleClient(t *testing.T) walletv1.ScheduleServiceClient {
	t.Helper()
	conn, err := grpc.NewClient(os.Getenv("WALLET_E2E_GRPC_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return walletv1.NewScheduleServiceClient(conn)
}

func brasiliaDay(t *testing.T, plusDays int) string {
	t.Helper()
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	return time.Now().In(loc).AddDate(0, 0, plusDays).Format(time.DateOnly)
}

// scheduleToday schedules a payment for today, which only a wallet started with WALLET_SCHEDULE_ALLOW_TODAY=true takes
// (make e2e starts it so, with WALLET_SCHEDULE_RUN_AT=00:00: the worker executes it at its next look).
func scheduleToday(t *testing.T, c walletv1.ScheduleServiceClient, key string, cents int64) *walletv1.ScheduledPayment {
	t.Helper()
	res, err := c.SchedulePayment(ctx(t), &walletv1.SchedulePaymentRequest{
		AccountId: seed.AnaID, Key: key, AmountCents: cents, Message: "scheduled", Date: brasiliaDay(t, 0),
	})
	if status.Code(err) == codes.InvalidArgument {
		t.Skipf("the wallet does not take today's date (WALLET_SCHEDULE_ALLOW_TODAY): %v", err)
	}
	if err != nil {
		t.Fatalf("SchedulePayment: %v", err)
	}
	return res.ScheduledPayment
}

func waitOccurrence(t *testing.T, c walletv1.ScheduleServiceClient, id string, within time.Duration) *walletv1.ScheduledOccurrence {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		res, err := c.GetScheduledPayment(ctx(t), &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: id})
		if err != nil {
			t.Fatalf("GetScheduledPayment: %v", err)
		}
		if o := res.ScheduledPayment.Occurrences[0]; o.Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_SCHEDULED {
			return o
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduled payment %s not executed after %s: is the worker running? %v", id, within, res.ScheduledPayment)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestScheduledPaymentExecutes(t *testing.T) {
	e := setup(t)
	c := scheduleClient(t)
	before := e.balance(t)

	s := scheduleToday(t, c, carlosPhone, 123)
	if s.Status != walletv1.ScheduleStatus_SCHEDULE_STATUS_ACTIVE || len(s.Occurrences) != 1 ||
		s.Frequency != walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_ONCE {
		t.Fatalf("scheduled: %v", s)
	}
	o := waitOccurrence(t, c, s.Id, 30*time.Second)
	if o.Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_EXECUTED || o.PaymentId == "" || o.FailureReason != "" {
		t.Fatalf("occurrence: %v", o)
	}
	p := e.waitFinished(t, o.PaymentId, 60*time.Second)
	if p.Status != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED || p.AmountCents != 123 || p.Message != "scheduled" ||
		p.Counterparty.Name != "Carlos Mendes" {
		t.Fatalf("payment: %v", p)
	}
	if after := e.balance(t); after.AvailableCents != before.AvailableCents-123 {
		t.Errorf("balance %v -> %v, want 123 less", before, after)
	}
	got, err := c.GetScheduledPayment(ctx(t), &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: s.Id})
	if err != nil || got.ScheduledPayment.Status != walletv1.ScheduleStatus_SCHEDULE_STATUS_FINISHED {
		t.Fatalf("after: %v, %v", got, err)
	}
	_, err = c.CancelScheduledPayment(ctx(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: s.Id, OccurrenceId: o.Id})
	wantCode(t, "cancel an executed occurrence", err, codes.FailedPrecondition)
}

func TestScheduledPaymentFails(t *testing.T) {
	setup(t)
	c := scheduleClient(t)
	s := scheduleToday(t, c, uniqueEmail(t), 100)
	o := waitOccurrence(t, c, s.Id, 30*time.Second)
	if o.Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_FAILED || o.FailureReason != "KEY_NOT_FOUND" || o.PaymentId != "" {
		t.Fatalf("occurrence: %v", o)
	}
}

func TestScheduledPaymentCancel(t *testing.T) {
	setup(t)
	c := scheduleClient(t)
	req := &walletv1.SchedulePaymentRequest{
		AccountId: seed.AnaID, Key: carlosPhone, AmountCents: 2500, Message: "rent", Date: brasiliaDay(t, 1),
		Frequency: walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_WEEKLY, Count: 3, RequestId: requestID(t),
	}
	res, err := c.SchedulePayment(ctx(t), req)
	if err != nil {
		t.Fatalf("SchedulePayment: %v", err)
	}
	s := res.ScheduledPayment
	if len(s.Occurrences) != 3 || s.Occurrences[0].Date != brasiliaDay(t, 1) || s.Occurrences[2].Date != brasiliaDay(t, 15) {
		t.Fatalf("scheduled: %v", s)
	}
	again, err := c.SchedulePayment(ctx(t), req)
	if err != nil || again.ScheduledPayment.Id != s.Id {
		t.Fatalf("repeat: %v, %v", again, err)
	}

	one, err := c.CancelScheduledPayment(ctx(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: s.Id, OccurrenceId: s.Occurrences[1].Id})
	if err != nil || one.ScheduledPayment.Occurrences[1].Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_CANCELLED ||
		one.ScheduledPayment.Occurrences[0].Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_SCHEDULED ||
		one.ScheduledPayment.Status != walletv1.ScheduleStatus_SCHEDULE_STATUS_ACTIVE {
		t.Fatalf("cancel one: %v, %v", one, err)
	}
	all, err := c.CancelScheduledPayment(ctx(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: s.Id})
	if err != nil || all.ScheduledPayment.Status != walletv1.ScheduleStatus_SCHEDULE_STATUS_CANCELLED || all.ScheduledPayment.CancelledAt == nil {
		t.Fatalf("cancel all: %v, %v", all, err)
	}
	for _, o := range all.ScheduledPayment.Occurrences {
		if o.Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_CANCELLED {
			t.Errorf("occurrence %d: %v", o.Sequence, o.Status)
		}
	}

	list, err := c.ListScheduledPayments(ctx(t), &walletv1.ListScheduledPaymentsRequest{AccountId: seed.AnaID})
	if err != nil || len(list.ScheduledPayments) == 0 || list.ScheduledPayments[0].Id != s.Id {
		t.Fatalf("the newest must come first: %v, %v", list, err)
	}

	_, err = c.SchedulePayment(ctx(t), &walletv1.SchedulePaymentRequest{AccountId: seed.AnaID, Key: carlosPhone, AmountCents: 1, Date: brasiliaDay(t, -1)})
	wantCode(t, "a past date", err, codes.InvalidArgument)
	_, err = c.GetScheduledPayment(ctx(t), &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: requestID(t)})
	wantCode(t, "unknown", err, codes.NotFound)
}
