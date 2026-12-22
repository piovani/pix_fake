package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	walletv1 "pixfake/wallet/gen/wallet/v1"
	"pixfake/wallet/internal/ledger"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

type fakePayments struct {
	resolved     [2]string
	paid         payment.PayInput
	listed       payment.ListInput
	returned     payment.ReturnInput
	statementFor payment.StatementInput
	statement    payment.Statement
	resolution   payment.Resolution
	qrResolution payment.QRResolution
	qrInput      payment.StaticQRInput
	payment      payment.Payment
	page         payment.Page
	err          error
}

func (f *fakePayments) ResolveKey(_ context.Context, accountID, key string) (payment.Resolution, error) {
	f.resolved = [2]string{accountID, key}
	return f.resolution, f.err
}

func (f *fakePayments) ResolveQRCode(_ context.Context, accountID, payload string) (payment.QRResolution, error) {
	f.resolved = [2]string{accountID, payload}
	return f.qrResolution, f.err
}

func (f *fakePayments) StaticQRCode(_ context.Context, in payment.StaticQRInput) (string, error) {
	f.qrInput = in
	return "000201...6304ABCD", f.err
}

func (f *fakePayments) Pay(_ context.Context, in payment.PayInput) (payment.Payment, error) {
	f.paid = in
	return f.payment, f.err
}

func (f *fakePayments) Return(_ context.Context, in payment.ReturnInput) (payment.Payment, error) {
	f.returned = in
	return f.payment, f.err
}

func (f *fakePayments) Statement(_ context.Context, in payment.StatementInput) (payment.Statement, error) {
	f.statementFor = in
	return f.statement, f.err
}

func (f *fakePayments) Get(context.Context, string) (payment.Payment, error) { return f.payment, f.err }

func (f *fakePayments) Receipt(context.Context, string) (payment.Receipt, error) {
	return payment.Receipt{Payment: f.payment}, f.err
}

func (f *fakePayments) List(_ context.Context, in payment.ListInput) (payment.Page, error) {
	f.listed = in
	return f.page, f.err
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

var testPayee = payment.Payee{
	Name: "Carla Dias", TaxID: "39053344705", Participant: "99000002", Branch: "0001", AccountNumber: "00456789",
	AccountType: pix.AccountChecking, Key: "carla@example.com",
}

func TestResolveKeyAndCreatePayment(t *testing.T) {
	created := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	f := &fakePayments{
		resolution: payment.Resolution{ID: "res-1", Payee: testPayee},
		payment: payment.Payment{
			ID: "pay-1", AccountID: "acc", Direction: payment.Outbound, Type: payment.TypePix, Status: payment.Pending,
			AmountCents: 2590, EndToEndID: "E99000001202611211200abcdefghijk", Counterparty: testPayee, Message: "lunch", CreatedAt: created,
		},
	}
	client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f))

	r, err := client.ResolveKey(ctx5(t), &walletv1.ResolveKeyRequest{AccountId: "acc", Key: "carla@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if f.resolved != [2]string{"acc", "carla@example.com"} || r.GetResolutionId() != "res-1" || r.GetBookTransfer() {
		t.Fatalf("resolved %v: %v", f.resolved, r)
	}
	p := r.GetPayee()
	if p.GetName() != "Carla Dias" || p.GetTaxId() != "39053344705" || p.GetParticipant() != "99000002" || p.GetAccountType() != "CACC" || p.GetKey() != "carla@example.com" {
		t.Errorf("payee = %v", p)
	}

	res, err := client.CreatePayment(ctx5(t), &walletv1.CreatePaymentRequest{ResolutionId: "res-1", AmountCents: 2590, Message: "lunch"})
	if err != nil {
		t.Fatal(err)
	}
	if f.paid != (payment.PayInput{ResolutionID: "res-1", AmountCents: 2590, Message: "lunch"}) {
		t.Fatalf("paid %+v", f.paid)
	}
	got := res.GetPayment()
	if got.GetId() != "pay-1" || got.GetDirection() != walletv1.PaymentDirection_PAYMENT_DIRECTION_OUTBOUND ||
		got.GetType() != walletv1.PaymentType_PAYMENT_TYPE_PIX || got.GetStatus() != walletv1.PaymentStatus_PAYMENT_STATUS_PENDING ||
		got.GetAmountCents() != 2590 || got.GetEndToEndId() != "E99000001202611211200abcdefghijk" || got.GetMessage() != "lunch" ||
		got.GetCounterparty().GetName() != "Carla Dias" || !got.GetCreatedAt().AsTime().Equal(created) || got.GetFinishedAt() != nil {
		t.Errorf("payment = %v", got)
	}
}

func TestResolveKeyBookTransfer(t *testing.T) {
	f := &fakePayments{resolution: payment.Resolution{ID: "res-2", BookTransfer: true, Payee: testPayee}}
	r, err := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f)).ResolveKey(ctx5(t), &walletv1.ResolveKeyRequest{AccountId: "acc", Key: "k"})
	if err != nil || !r.GetBookTransfer() || r.GetResolutionId() != "res-2" {
		t.Fatalf("%v, %v", r, err)
	}
}

func TestQRCodes(t *testing.T) {
	f := &fakePayments{
		qrResolution: payment.QRResolution{
			Resolution: payment.Resolution{ID: "res-3", Payee: testPayee, AmountCents: 2590, TxID: "pedido42"}, Info: "Pedido 42",
		},
		payment: payment.Payment{ID: "pay-3", Initiation: payment.InitiationStatic, TxID: "pedido42"},
	}
	client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f))

	r, err := client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	if err != nil {
		t.Fatal(err)
	}
	if f.resolved != [2]string{"acc", "000201"} || r.GetResolutionId() != "res-3" || r.GetAmountCents() != 2590 ||
		r.GetTxId() != "pedido42" || r.GetInfo() != "Pedido 42" || r.GetPayee().GetName() != "Carla Dias" || r.GetBookTransfer() ||
		r.GetAmountEditable() {
		t.Fatalf("resolved %v: %v", f.resolved, r)
	}
	f.qrResolution = payment.QRResolution{Resolution: payment.Resolution{ID: "res-4"}, SuggestedCents: 500, PayerRequest: "Pedido?"}
	r, err = client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	if err != nil || !r.GetAmountEditable() || r.GetAmountCents() != 500 || r.GetPayerRequest() != "Pedido?" ||
		r.GetChargeExpiresAt() != nil {
		t.Fatalf("editable: %v, %v", r, err)
	}
	expires := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	f.qrResolution = payment.QRResolution{Resolution: payment.Resolution{ID: "res-5"}, ExpiresAt: expires}
	r, err = client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	if err != nil || !r.GetChargeExpiresAt().AsTime().Equal(expires) {
		t.Fatalf("dynamic: %v, %v", r, err)
	}
	if r.GetDueDate() != "" || r.GetDueAmount() != nil {
		t.Fatalf("an immediate charge with a due date: %v", r)
	}
	f.qrResolution = payment.QRResolution{
		Resolution: payment.Resolution{ID: "res-6", AmountCents: 10210}, ExpiresAt: expires,
		DueDate: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
		Due:     &pix.DueAmount{Original: 10000, Rebate: 1, Discount: 2, Interest: 13, Fine: 200, Final: 10210},
	}
	r, err = client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{AccountId: "acc", Payload: "000201"})
	if d := r.GetDueAmount(); err != nil || r.GetDueDate() != "2026-12-03" || r.GetAmountCents() != 10210 || r.GetAmountEditable() ||
		d.GetOriginalCents() != 10000 || d.GetRebateCents() != 1 || d.GetDiscountCents() != 2 || d.GetInterestCents() != 13 ||
		d.GetFineCents() != 200 || d.GetFinalCents() != 10210 {
		t.Fatalf("due date: %v, %v", r, err)
	}

	q, err := client.CreateStaticQRCode(ctx5(t), &walletv1.CreateStaticQRCodeRequest{
		AccountId: "acc", Key: "k", AmountCents: 100, TxId: "t1", Info: "i",
	})
	want := payment.StaticQRInput{AccountID: "acc", Key: "k", AmountCents: 100, TxID: "t1", Info: "i"}
	if err != nil || q.GetPayload() != "000201...6304ABCD" || f.qrInput != want {
		t.Fatalf("created %+v: %v, %v", f.qrInput, q, err)
	}

	p, err := client.GetPayment(ctx5(t), &walletv1.GetPaymentRequest{PaymentId: "pay-3"})
	if err != nil || p.GetPayment().GetInitiation() != "QRES" || p.GetPayment().GetTxId() != "pedido42" {
		t.Fatalf("payment = %v, %v", p, err)
	}
}

func TestGetPaymentRejected(t *testing.T) {
	finished := time.Date(2026, 11, 21, 12, 0, 5, 0, time.UTC)
	f := &fakePayments{payment: payment.Payment{
		ID: "pay-1", Status: payment.Rejected, RejectCode: "AC07", RejectReason: "The receiving account is closed.", FinishedAt: finished,
	}}
	res, err := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f)).GetPayment(ctx5(t), &walletv1.GetPaymentRequest{PaymentId: "pay-1"})
	if err != nil {
		t.Fatal(err)
	}
	p := res.GetPayment()
	if p.GetStatus() != walletv1.PaymentStatus_PAYMENT_STATUS_REJECTED || p.GetRejectCode() != "AC07" || p.GetRejectReason() == "" || !p.GetFinishedAt().AsTime().Equal(finished) {
		t.Errorf("payment = %v", p)
	}
}

func TestListPayments(t *testing.T) {
	f := &fakePayments{page: payment.Page{
		Payments:  []payment.Payment{{ID: "a", Status: payment.Settled}, {ID: "b", Status: payment.Pending}},
		NextToken: "next",
	}}
	client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f))

	res, err := client.ListPayments(ctx5(t), &walletv1.ListPaymentsRequest{
		AccountId: "acc", PageSize: 2, PageToken: "tok",
		Statuses: []walletv1.PaymentStatus{walletv1.PaymentStatus_PAYMENT_STATUS_PENDING, walletv1.PaymentStatus_PAYMENT_STATUS_UNSPECIFIED, walletv1.PaymentStatus_PAYMENT_STATUS_REJECTED},
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.listed.AccountID != "acc" || f.listed.PageSize != 2 || f.listed.PageToken != "tok" ||
		len(f.listed.Statuses) != 2 || f.listed.Statuses[0] != payment.Pending || f.listed.Statuses[1] != payment.Rejected {
		t.Errorf("listed %+v", f.listed)
	}
	if len(res.GetPayments()) != 2 || res.GetPayments()[0].GetId() != "a" || res.GetNextPageToken() != "next" ||
		res.GetPayments()[0].GetStatus() != walletv1.PaymentStatus_PAYMENT_STATUS_SETTLED {
		t.Errorf("response = %v", res)
	}
}

func TestPaymentErrors(t *testing.T) {
	tests := []struct {
		err  error
		want codes.Code
	}{
		{payment.ErrInvalid, codes.InvalidArgument},
		{payment.ErrQRCodeInvalid, codes.InvalidArgument},
		{payment.ErrQRCodeUnsupported, codes.Unimplemented},
		{payment.ErrChargeUnavailable, codes.FailedPrecondition},
		{ledger.ErrAccountNotFound, codes.NotFound},
		{payment.ErrKeyNotFound, codes.NotFound},
		{payment.ErrResolutionNotFound, codes.NotFound},
		{payment.ErrPaymentNotFound, codes.NotFound},
		{payment.ErrResolutionConflict, codes.AlreadyExists},
		{payment.ErrRequestConflict, codes.AlreadyExists},
		{payment.ErrNotReturnable, codes.FailedPrecondition},
		{payment.ErrReturnTooLarge, codes.FailedPrecondition},
		{ledger.ErrInsufficientFunds, codes.FailedPrecondition},
		{payment.ErrKeyNotRecorded, codes.Internal},
		{&pix.APIError{Status: 429}, codes.ResourceExhausted},
		{&pix.APIError{Status: 503}, codes.Unavailable},
		{errors.New("connection refused to 10.0.0.5"), codes.Internal},
	}
	for _, tt := range tests {
		client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, &fakePayments{err: tt.err}))
		_, e1 := client.ResolveKey(ctx5(t), &walletv1.ResolveKeyRequest{})
		_, e2 := client.CreatePayment(ctx5(t), &walletv1.CreatePaymentRequest{})
		_, e3 := client.GetPayment(ctx5(t), &walletv1.GetPaymentRequest{})
		_, e4 := client.ListPayments(ctx5(t), &walletv1.ListPaymentsRequest{})
		_, e5 := client.ReturnPayment(ctx5(t), &walletv1.ReturnPaymentRequest{})
		_, e6 := walletv1.NewAccountServiceClient(dialAll(t, fakeLedger{}, nil, &fakePayments{err: tt.err})).GetStatement(ctx5(t), &walletv1.GetStatementRequest{})
		_, e7 := client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{})
		_, e8 := client.CreateStaticQRCode(ctx5(t), &walletv1.CreateStaticQRCodeRequest{})
		for _, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8} {
			if status.Code(err) != tt.want || strings.Contains(err.Error(), "10.0.0.5") {
				t.Errorf("%v: want %v, got %v", tt.err, tt.want, err)
			}
		}
	}
}

func TestChargeUnavailableReasons(t *testing.T) {
	tests := []struct {
		err    error
		reason string
	}{
		{payment.ErrChargeConcluded, "CHARGE_CONCLUDED"},
		{fmt.Errorf("%w (REMOVIDA_PELO_PSP)", payment.ErrChargeRemoved), "CHARGE_REMOVED"},
		{fmt.Errorf("%w at 2026-12-04T15:00:00Z", payment.ErrChargeExpired), "CHARGE_EXPIRED"},
		{payment.ErrChargeNotFound, "CHARGE_NOT_FOUND"},
		{payment.ErrChargeUnavailable, ""},
	}
	for _, tt := range tests {
		client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, &fakePayments{err: tt.err}))
		_, err := client.ResolveQRCode(ctx5(t), &walletv1.ResolveQRCodeRequest{})
		st := status.Convert(err)
		if st.Code() != codes.FailedPrecondition {
			t.Errorf("%v: code %v", tt.err, st.Code())
			continue
		}
		var got []string
		for _, d := range st.Details() {
			if info, ok := d.(*errdetails.ErrorInfo); ok && info.GetDomain() == "pixfake.wallet" {
				got = append(got, info.GetReason())
			}
		}
		if tt.reason == "" && len(got) != 0 || tt.reason != "" && (len(got) != 1 || got[0] != tt.reason) {
			t.Errorf("%v: reasons %v; want %q", tt.err, got, tt.reason)
		}
	}
}

func TestPaymentServiceIsOptional(t *testing.T) {
	if _, err := walletv1.NewPaymentServiceClient(dial(t, fakeLedger{})).GetPayment(ctx5(t), &walletv1.GetPaymentRequest{}); status.Code(err) != codes.Unimplemented {
		t.Errorf("without the module: %v", err)
	}
}

func TestReturnPayment(t *testing.T) {
	f := &fakePayments{payment: payment.Payment{
		ID: "ret-1", Direction: payment.Outbound, Type: payment.TypeReturn, Status: payment.Pending, AmountCents: 400,
		OriginalPaymentID: "pay-1", EndToEndID: "D99000001202611211200abcdefghijk",
	}}
	client := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f))

	res, err := client.ReturnPayment(ctx5(t), &walletv1.ReturnPaymentRequest{PaymentId: "pay-1", AmountCents: 400, RequestId: "req"})
	if err != nil {
		t.Fatal(err)
	}
	if f.returned != (payment.ReturnInput{PaymentID: "pay-1", AmountCents: 400, RequestID: "req"}) {
		t.Fatalf("input %+v", f.returned)
	}
	p := res.GetPayment()
	if p.GetType() != walletv1.PaymentType_PAYMENT_TYPE_RETURN || p.GetOriginalPaymentId() != "pay-1" || p.GetAmountCents() != 400 ||
		p.GetStatus() != walletv1.PaymentStatus_PAYMENT_STATUS_PENDING {
		t.Errorf("payment = %v", p)
	}
}

func TestGetPaymentReturnedCents(t *testing.T) {
	f := &fakePayments{payment: payment.Payment{ID: "pay-1", Direction: payment.Inbound, Type: payment.TypePix, Status: payment.Settled, AmountCents: 1050, ReturnedCents: 400}}
	res, err := walletv1.NewPaymentServiceClient(dialAll(t, fakeLedger{}, nil, f)).GetPayment(ctx5(t), &walletv1.GetPaymentRequest{PaymentId: "pay-1"})
	if err != nil || res.GetPayment().GetReturnedCents() != 400 {
		t.Fatalf("%v, %v", res, err)
	}
}

func TestGetStatement(t *testing.T) {
	at := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	f := &fakePayments{statement: payment.Statement{
		Entries: []payment.Entry{
			{ID: "9", Credit: true, AmountCents: 1050, PaymentID: "pay-1", CounterpartyName: "Carlos Mendes", CreatedAt: at},
			{ID: "8", AmountCents: 200, CreatedAt: at},
		},
		NextToken: "next",
	}}
	client := walletv1.NewAccountServiceClient(dialAll(t, fakeLedger{}, nil, f))

	res, err := client.GetStatement(ctx5(t), &walletv1.GetStatementRequest{AccountId: "acc", PageSize: 2, PageToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if f.statementFor != (payment.StatementInput{AccountID: "acc", PageSize: 2, PageToken: "tok"}) {
		t.Fatalf("input %+v", f.statementFor)
	}
	e := res.GetEntries()
	if len(e) != 2 || res.GetNextPageToken() != "next" {
		t.Fatalf("response = %v", res)
	}
	if e[0].GetId() != "9" || e[0].GetType() != walletv1.EntryType_ENTRY_TYPE_CREDIT || e[0].GetAmountCents() != 1050 ||
		e[0].GetPaymentId() != "pay-1" || e[0].GetCounterpartyName() != "Carlos Mendes" || !e[0].GetCreatedAt().AsTime().Equal(at) {
		t.Errorf("entry 0 = %v", e[0])
	}
	if e[1].GetType() != walletv1.EntryType_ENTRY_TYPE_DEBIT || e[1].GetPaymentId() != "" {
		t.Errorf("entry 1 = %v", e[1])
	}
}

func TestGetStatementUnimplemented(t *testing.T) {
	_, err := walletv1.NewAccountServiceClient(dial(t, fakeLedger{})).GetStatement(ctx5(t), &walletv1.GetStatementRequest{AccountId: "acc"})
	if status.Code(err) != codes.Unimplemented {
		t.Errorf("err = %v", err)
	}
}
