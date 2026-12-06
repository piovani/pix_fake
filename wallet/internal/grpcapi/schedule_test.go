package grpcapi

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/schedule"
)

type fakeSchedules struct {
	sch       schedule.Schedule
	err       error
	in        schedule.ScheduleInput
	cancelled string // "series:<id>" or "occurrence:<id>"
}

func (f *fakeSchedules) SchedulePayment(_ context.Context, in schedule.ScheduleInput) (schedule.Schedule, error) {
	f.in = in
	return f.sch, f.err
}
func (f *fakeSchedules) Get(context.Context, string) (schedule.Schedule, error) { return f.sch, f.err }
func (f *fakeSchedules) List(context.Context, string, schedule.Kind) ([]schedule.Schedule, error) {
	return []schedule.Schedule{f.sch}, f.err
}
func (f *fakeSchedules) Cancel(_ context.Context, id string) (schedule.Schedule, error) {
	f.cancelled = "series:" + id
	return f.sch, f.err
}
func (f *fakeSchedules) CancelOccurrence(_ context.Context, id string) (schedule.Schedule, error) {
	f.cancelled = "occurrence:" + id
	return f.sch, f.err
}

func dialSchedules(t *testing.T, s Schedules) walletv1.ScheduleServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := New(fakeLedger{}, nil, nil)
	RegisterSchedules(srv, s)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return walletv1.NewScheduleServiceClient(conn)
}

func TestSchedulePayment(t *testing.T) {
	at := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	f := &fakeSchedules{sch: schedule.Schedule{
		ID: "s1", AccountID: "a1", Kind: schedule.KindKey, Key: "k", AmountCents: 700, Message: "rent", Frequency: schedule.Monthly,
		CreatedAt: at, Occurrences: []schedule.Occurrence{
			{ID: "o1", Seq: 1, Date: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), AmountCents: 700, Status: schedule.Executed, PaymentID: "p1", UpdatedAt: at},
			{ID: "o2", Seq: 2, Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), AmountCents: 700, Status: schedule.Scheduled, UpdatedAt: at},
		},
	}}
	client := dialSchedules(t, f)
	res, err := client.SchedulePayment(ctx5(t), &walletv1.SchedulePaymentRequest{
		AccountId: "a1", Key: "k", AmountCents: 700, Message: "rent", Date: "2026-12-05",
		Frequency: walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_MONTHLY, EndDate: "2027-01-05", RequestId: "r1",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := schedule.ScheduleInput{AccountID: "a1", Key: "k", AmountCents: 700, Message: "rent",
		Date: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), Frequency: schedule.Monthly,
		Until: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), RequestID: "r1"}
	if f.in != want {
		t.Fatalf("input = %+v", f.in)
	}
	s := res.ScheduledPayment
	if s.Id != "s1" || s.Frequency != walletv1.ScheduleFrequency_SCHEDULE_FREQUENCY_MONTHLY ||
		s.Status != walletv1.ScheduleStatus_SCHEDULE_STATUS_ACTIVE || len(s.Occurrences) != 2 ||
		s.Occurrences[0].Date != "2026-12-05" || s.Occurrences[0].PaymentId != "p1" ||
		s.Occurrences[0].Status != walletv1.OccurrenceStatus_OCCURRENCE_STATUS_EXECUTED || s.CancelledAt != nil {
		t.Fatalf("scheduled = %v", s)
	}

	if _, err := client.SchedulePayment(ctx5(t), &walletv1.SchedulePaymentRequest{Date: "2026-12-05"}); err != nil || f.in.Frequency != schedule.Once {
		t.Fatalf("unspecified frequency is once: %v, %+v", err, f.in)
	}
	_, err = client.SchedulePayment(ctx5(t), &walletv1.SchedulePaymentRequest{Date: "05/12/2026"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("bad date: %v", err)
	}
	_, err = client.SchedulePayment(ctx5(t), &walletv1.SchedulePaymentRequest{Date: "2026-12-05", EndDate: "x"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("bad end date: %v", err)
	}
}

func TestCancelScheduledPayment(t *testing.T) {
	f := &fakeSchedules{sch: schedule.Schedule{ID: "s1", Kind: schedule.KindKey, Occurrences: []schedule.Occurrence{{ID: "o1"}}}}
	client := dialSchedules(t, f)

	if _, err := client.CancelScheduledPayment(ctx5(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "s1"}); err != nil || f.cancelled != "series:s1" {
		t.Fatalf("series: %v, %q", err, f.cancelled)
	}
	if _, err := client.CancelScheduledPayment(ctx5(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "s1", OccurrenceId: "o1"}); err != nil || f.cancelled != "occurrence:o1" {
		t.Fatalf("occurrence: %v, %q", err, f.cancelled)
	}
	f.cancelled = ""
	_, err := client.CancelScheduledPayment(ctx5(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "s1", OccurrenceId: "o9"})
	if status.Code(err) != codes.NotFound || f.cancelled != "" {
		t.Fatalf("occurrence of another series: %v", err)
	}

	// the series of the Pix Automático are not served here
	f.sch.Kind = "AUTOMATIC"
	if _, err := client.GetScheduledPayment(ctx5(t), &walletv1.GetScheduledPaymentRequest{ScheduledPaymentId: "s1"}); status.Code(err) != codes.NotFound {
		t.Fatalf("get automatic: %v", err)
	}
	if _, err := client.CancelScheduledPayment(ctx5(t), &walletv1.CancelScheduledPaymentRequest{ScheduledPaymentId: "s1"}); status.Code(err) != codes.NotFound || f.cancelled != "" {
		t.Fatalf("cancel automatic: %v", err)
	}
}

func TestScheduleErrors(t *testing.T) {
	tests := []struct {
		err  error
		want codes.Code
	}{
		{schedule.ErrInvalid, codes.InvalidArgument},
		{schedule.ErrNotFound, codes.NotFound},
		{ledger.ErrAccountNotFound, codes.NotFound},
		{schedule.ErrNotCancellable, codes.FailedPrecondition},
		{schedule.ErrRequestConflict, codes.AlreadyExists},
		{context.DeadlineExceeded, codes.Internal},
	}
	for _, tt := range tests {
		client := dialSchedules(t, &fakeSchedules{err: tt.err})
		_, err := client.ListScheduledPayments(ctx5(t), &walletv1.ListScheduledPaymentsRequest{AccountId: "a1"})
		if status.Code(err) != tt.want {
			t.Errorf("%v: got %v, want %v", tt.err, err, tt.want)
		}
	}
}
