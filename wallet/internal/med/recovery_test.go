package med_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/payment"
	"pixfake/wallet/internal/pix"
)

// The fake DICT's funds recoveries, the way the DICT runs them: one per root transaction, ever, with a report on the
// root against Banco Alfa; the events go to the wallet.

func (d *fakeDICT) GetInfractionReport(_ context.Context, id string) (pix.InfractionReport, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.reports[id]
	if !ok {
		return pix.InfractionReport{}, &pix.APIError{Status: 404, Kind: "NotFound"}
	}
	return r, nil
}

func (d *fakeDICT) ListEventNotifications(_ context.Context, cursor string) (pix.EventsPage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return pix.EventsPage{}, d.fail
	}
	var after int64
	if cursor != "" {
		if d.rejectCursor {
			d.rejectCursor = false
			return pix.EventsPage{}, &pix.APIError{Status: 400, Kind: "BadRequest"}
		}
		after, _ = strconv.ParseInt(cursor, 10, 64)
	}
	var page pix.EventsPage
	for _, e := range d.events {
		if e.ID <= after {
			continue
		}
		if len(page.Events) == d.eventsPerPage {
			page.HasMore, page.NextCursor = true, strconv.FormatInt(page.Events[len(page.Events)-1].ID, 10)
			break
		}
		page.Events = append(page.Events, e)
	}
	return page, nil
}

func (d *fakeDICT) event(typ, recoveryID string) {
	d.events = append(d.events, pix.Event{ID: int64(len(d.events) + 1), Type: typ, EntityType: "FUNDS_RECOVERY", EntityID: recoveryID, Time: d.tick()})
}

func (d *fakeDICT) CreateFundsRecovery(_ context.Context, f pix.NewFundsRecovery) (pix.FundsRecovery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuseRecovery != nil {
		return pix.FundsRecovery{}, d.refuseRecovery
	}
	id := "fr-" + f.RootTransactionID[len(f.RootTransactionID)-2:]
	if _, ok := d.recoveries[id]; ok {
		return pix.FundsRecovery{}, &pix.APIError{Status: 400, Kind: "FundsRecoveryForTransactionAlreadyExists"}
	}
	d.contact = f
	fr := pix.FundsRecovery{ID: id, RootTransactionID: f.RootTransactionID, SituationType: f.SituationType, Details: f.Details,
		Status: "AWAITING_ANALYSIS", Reporter: "99000001", Modified: d.tick()}
	d.recoveries[id] = fr
	d.reports["root-"+id] = pix.InfractionReport{
		ID: "root-" + id, TransactionID: f.RootTransactionID, Reason: "REFUND_REQUEST", SituationType: f.SituationType, Status: "OPEN",
		Reporter: "99000001", Counterparty: "99000002", FundsRecoveryID: id, AmountCents: 5000, Modified: d.tick(),
	}
	if d.loseAnswer {
		d.loseAnswer = false
		return pix.FundsRecovery{}, pix.ErrUnavailable
	}
	return fr, nil
}

func (d *fakeDICT) GetFundsRecovery(_ context.Context, id string) (pix.FundsRecovery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return pix.FundsRecovery{}, d.fail
	}
	f, ok := d.recoveries[id]
	if !ok {
		return pix.FundsRecovery{}, &pix.APIError{Status: 404, Kind: "NotFound"}
	}
	return f, nil
}

func (d *fakeDICT) RefundFundsRecovery(_ context.Context, id string) (pix.FundsRecovery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return pix.FundsRecovery{}, d.fail
	}
	if d.failRefund {
		d.failRefund = false
		return pix.FundsRecovery{}, pix.ErrUnavailable
	}
	f := d.recoveries[id]
	if f.Status != "ANALYSED" {
		return pix.FundsRecovery{}, &pix.APIError{Status: 400, Kind: "FundsRecoveryOperationInvalid"}
	}
	f.Status = "COMPLETED"
	for _, r := range d.reports {
		if r.FundsRecoveryID == id && r.AnalysisResult == "AGREED" {
			d.refunds["refund-"+r.ID] = pix.Refund{ID: "refund-" + r.ID, TransactionID: r.TransactionID, Reason: "FRAUD", AmountCents: r.AmountCents,
				Status: "OPEN", Requesting: r.Reporter, Contested: r.Counterparty, ReportID: r.ID, FundsRecoveryID: id, Modified: d.tick()}
			f.Status = "REFUNDING"
		}
	}
	f.Modified = d.tick()
	d.recoveries[id] = f
	return f, nil
}

func (d *fakeDICT) CancelFundsRecovery(_ context.Context, id string) (pix.FundsRecovery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.recoveries[id]
	if f.Status == "COMPLETED" {
		return pix.FundsRecovery{}, &pix.APIError{Status: 400, Kind: "FundsRecoveryOperationInvalid", Detail: "completed"}
	}
	f.Status, f.Modified = "CANCELLED", d.tick()
	d.recoveries[id] = f
	for _, r := range d.reports {
		if r.FundsRecoveryID == id {
			r.Status, r.Modified = "CANCELLED", d.tick()
			d.reports[r.ID] = r
		}
	}
	return f, nil
}

func (d *fakeDICT) FundsRecoveryRefunds(_ context.Context, id string) ([]pix.Refund, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []pix.Refund
	for _, f := range d.refunds {
		if f.FundsRecoveryID == id {
			out = append(out, f)
		}
	}
	return out, nil
}

// analysed closes the reports of a funds recovery with result and tells the wallet.
func (d *fakeDICT) analysed(id, result string) {
	for _, r := range d.reports {
		if r.FundsRecoveryID == id {
			d.setReport(r.ID, func(r *pix.InfractionReport) { r.Status, r.AnalysisResult = "CLOSED", result })
		}
	}
	f := d.recoveries[id]
	f.Status, f.Modified = "ANALYSED", d.tick()
	d.recoveries[id] = f
	d.event(pix.EventRecoveryAnalysed, id)
}

// refundClosed closes the refund of the root of a funds recovery and completes it.
func (d *fakeDICT) refundClosed(id string, close func(f *pix.Refund)) {
	ref := d.refunds["refund-root-"+id]
	ref.Status, ref.Modified = "CLOSED", d.tick()
	close(&ref)
	d.refunds[ref.ID] = ref
	f := d.recoveries[id]
	f.Status, f.Modified = "COMPLETED", d.tick()
	d.recoveries[id] = f
	d.event(pix.EventRecoveryCompleted, id)
}

func (e *env) recover(t *testing.T) med.Contest {
	t.Helper()
	c, err := e.svc.Contest(context.Background(), med.ContestInput{PaymentID: sentID, Situation: "SCAM", Details: "golpe", RequestID: contReq, TrackFunds: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) syncEvents(t *testing.T) int {
	t.Helper()
	n, err := e.svc.SyncEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) contestNow(t *testing.T, id string) med.Contest {
	t.Helper()
	c, err := e.svc.GetContest(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRecoveryRefunded(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	c := e.recover(t)
	if c.Status != med.ContestReported || c.FundsRecoveryID != "fr-77" || !c.TrackFunds || c.ReportID != "" {
		t.Fatalf("contest = %+v", c)
	}
	if got := e.dict.contact; got.ContactEmail != contact.Email || got.ContactPhone != contact.Phone || got.SituationType != "SCAM" || got.Details != "golpe" {
		t.Fatalf("funds recovery asked = %+v", got)
	}
	if _, err := e.svc.Contest(ctx, med.ContestInput{PaymentID: sentID, Situation: "SCAM", Details: "golpe", RequestID: contReq}); !errors.Is(err, med.ErrRequestConflict) {
		t.Fatalf("the same request without tracking: %v", err)
	}
	// The report the funds recovery opened is not one of the wallet's contests.
	if n := e.syncContests(t); n != 0 {
		t.Fatalf("changed %d", n)
	}

	e.dict.analysed(c.FundsRecoveryID, "AGREED")
	if n := e.syncEvents(t); n != 1 {
		t.Fatalf("acted on %d events", n)
	}
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRefundRequested || e.dict.recoveries[c.FundsRecoveryID].Status != "REFUNDING" {
		t.Fatalf("after the analysis = %+v, %+v", c, e.dict.recoveries[c.FundsRecoveryID])
	}

	const rtr = "D99000002202611271000RETURN00007"
	e.payments.received[rtr] = payment.Payment{ID: "r", Type: payment.TypeReturn, Direction: payment.Inbound, Status: payment.Settled, AmountCents: 3500, EndToEndID: rtr}
	e.dict.refundClosed(c.FundsRecoveryID, func(f *pix.Refund) { f.AnalysisResult, f.RefundTransactionID = "PARTIALLY_ACCEPTED", rtr })
	// The refund closed shows in the list of refunds too, but the funds recovery is what ends the contest.
	if n := e.syncContests(t); n != 0 {
		t.Fatalf("changed %d", n)
	}
	if n := e.syncEvents(t); n != 1 {
		t.Fatalf("acted on %d events", n)
	}
	c = e.contestNow(t, c.ID)
	if c.Status != med.ContestRefunded || c.RefundedCents != 3500 || c.ReturnID != rtr || c.RefundID != "refund-root-fr-77" {
		t.Fatalf("after the refund = %+v", c)
	}
	if n := e.syncEvents(t); n != 0 {
		t.Fatalf("the events were acted on again: %d", n)
	}
}

func TestRecoveryNothingAgreed(t *testing.T) {
	e := contestEnv(t)
	c := e.recover(t)
	e.dict.analysed(c.FundsRecoveryID, "DISAGREED")
	e.syncEvents(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRejected || c.Rejection == "" {
		t.Fatalf("contest = %+v", c)
	}
	if got := e.dict.recoveries[c.FundsRecoveryID].Status; got != "COMPLETED" {
		t.Fatalf("funds recovery = %s", got)
	}
}

func TestRecoveryRefundRejected(t *testing.T) {
	e := contestEnv(t)
	c := e.recover(t)
	e.dict.analysed(c.FundsRecoveryID, "AGREED")
	e.syncEvents(t)
	e.dict.refundClosed(c.FundsRecoveryID, func(f *pix.Refund) { f.AnalysisResult, f.RejectionReason = "REJECTED", "NO_BALANCE" })
	e.syncEvents(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRejected || c.Rejection != "The account that received the payment has no money left to give back." {
		t.Fatalf("contest = %+v", c)
	}
}

func TestRecoveryRefundsAskedAgainAfterAFailure(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	c := e.recover(t)
	e.dict.analysed(c.FundsRecoveryID, "AGREED")
	e.dict.mu.Lock()
	e.dict.events = nil // the event was missed
	e.dict.mu.Unlock()
	if n := e.syncContests(t); n != 0 {
		t.Fatalf("changed %d; the funds recovery is read again only after a while", n)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE med_contests SET updated_at = now() - interval '2 hours' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	e.dict.fail = pix.ErrUnavailable
	if _, err := e.svc.SyncContests(ctx); err == nil {
		t.Fatal("sync with the DICT down did not fail")
	}
	e.dict.fail = nil
	if n := e.syncContests(t); n != 1 {
		t.Fatalf("changed %d", n)
	}
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRefundRequested {
		t.Fatalf("contest = %+v", c)
	}
	// read, it waits another while
	if n := e.syncContests(t); n != 0 {
		t.Fatalf("changed %d", n)
	}
}

func TestRecoveryRefundCallFailed(t *testing.T) {
	e := contestEnv(t)
	c := e.recover(t)
	e.dict.analysed(c.FundsRecoveryID, "AGREED")
	e.dict.failRefund = true
	e.syncEvents(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestAgreed {
		t.Fatalf("contest = %+v", c)
	}
	backdate(t, e, c.ID)
	e.syncContests(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRefundRequested {
		t.Fatalf("contest = %+v", c)
	}
}

func TestCancelRecovery(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	c := e.recover(t)
	c, err := e.svc.CancelContest(ctx, c.ID)
	if err != nil || c.Status != med.ContestCancelled || e.dict.recoveries[c.FundsRecoveryID].Status != "CANCELLED" {
		t.Fatalf("cancel = %+v, %v", c, err)
	}
	// One funds recovery per payment, ever: tracking it again is refused; a report is still possible.
	again, err := e.svc.Contest(ctx, med.ContestInput{PaymentID: sentID, Situation: "SCAM", RequestID: "9f1e2d3c-4b5a-4968-8776-5a4b3c2d1e0f", TrackFunds: true})
	if err != nil || again.Status != med.ContestRejected || again.Rejection == "" {
		t.Fatalf("track again = %+v, %v", again, err)
	}
	if r, err := e.svc.Contest(ctx, med.ContestInput{PaymentID: sentID, Situation: "SCAM", RequestID: "af1e2d3c-4b5a-4968-8776-5a4b3c2d1e0f"}); err != nil || r.Status != med.ContestReported {
		t.Fatalf("report = %+v, %v", r, err)
	}
}

func TestCancelCompletedRecovery(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	c := e.recover(t)
	f := e.dict.recoveries[c.FundsRecoveryID]
	f.Status = "COMPLETED"
	e.dict.recoveries[f.ID] = f
	if _, err := e.svc.CancelContest(ctx, c.ID); !errors.Is(err, med.ErrNotCancellable) {
		t.Fatalf("cancel = %v", err)
	}
}

func TestRecoveryWhoseAnswerWasLost(t *testing.T) {
	e := contestEnv(t)
	e.dict.loseAnswer = true
	c := e.recover(t)
	if c.Status != med.ContestOpening {
		t.Fatalf("contest = %+v", c)
	}
	backdate(t, e, c.ID)
	e.syncContests(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestReported || c.FundsRecoveryID != "fr-77" {
		t.Fatalf("contest = %+v; want the funds recovery the DICT made", c)
	}
}

func TestRecoveryRefusedByTheDICT(t *testing.T) {
	e := contestEnv(t)
	e.dict.refuseRecovery = &pix.APIError{Status: 400, Kind: "FundsRecoveryTransactionNotIndexed", Detail: "not settled"}
	c := e.recover(t)
	if c.Status != med.ContestOpening {
		t.Fatalf("the DICT not knowing the payment yet: %+v", c)
	}
	e.dict.refuseRecovery = &pix.APIError{Status: 400, Kind: "FundsRecoveryTransactionNotEligible", Detail: "nothing left"}
	backdate(t, e, c.ID)
	e.syncContests(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRejected || c.Rejection != "The DICT refused the funds recovery: nothing left" {
		t.Fatalf("contest = %+v", c)
	}
}

func TestEventsReadFromWhereTheyStopped(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	for range 3 {
		e.dict.event(pix.EventRecoveryCompleted, "fr-unknown") // of no contest: ignored
	}
	c := e.recover(t)
	e.dict.analysed(c.FundsRecoveryID, "AGREED")
	if n := e.syncEvents(t); n != 1 {
		t.Fatalf("acted on %d", n)
	}
	pos, err := e.store.EventPosition(ctx, "event-notifications")
	if err != nil || pos.LastID != 4 || pos.Cursor != "2" {
		t.Fatalf("position = %+v, %v", pos, err)
	}

	// The cursor no longer works: the events are read from the start, and the ones done skipped.
	e.dict.rejectCursor = true
	e.dict.refundClosed(c.FundsRecoveryID, func(f *pix.Refund) { f.AnalysisResult, f.RefundTransactionID = "TOTALLY_ACCEPTED", "D1" })
	if n := e.syncEvents(t); n != 1 {
		t.Fatalf("acted on %d", n)
	}
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRefunded || c.RefundedCents != 5000 {
		t.Fatalf("contest = %+v", c)
	}
}

// The wallet as a counterparty of another participant's funds recovery: the report it opened is handled like any
// other, and the events of the funds recovery are applied to it.
func TestReportOfAnotherRecovery(t *testing.T) {
	e := newEnv(t)
	e.dict.report("r1", "OPEN", 3000)
	e.dict.setReport("r1", func(r *pix.InfractionReport) { r.FundsRecoveryID = "fr-alfa" })
	e.sync(t)
	if r := e.local(t, "r1"); r.FundsRecoveryID != "fr-alfa" || r.BlockStatus != med.BlockHeld {
		t.Fatalf("local report = %+v", r)
	}

	e.dict.reports["r1"] = func(r pix.InfractionReport) pix.InfractionReport {
		r.SituationType, r.Details = "COERCION", "sob ameaça"
		return r
	}(e.dict.reports["r1"])
	e.dict.event(pix.EventRecoveryUpdated, "fr-alfa")
	if n := e.syncEvents(t); n != 1 {
		t.Fatalf("acted on %d", n)
	}
	if r := e.local(t, "r1"); r.Situation != "COERCION" || r.Details != "sob ameaça" || r.Status != med.ReportAcknowledged {
		t.Fatalf("after the update = %+v", r)
	}

	e.dict.setReport("r1", func(r *pix.InfractionReport) { r.Status = "CANCELLED" })
	e.dict.event(pix.EventRecoveryCancelled, "fr-alfa")
	e.syncEvents(t)
	if r := e.local(t, "r1"); r.Status != med.ReportCancelled || r.BlockStatus != med.BlockReleased || e.accounts.available != 10000 {
		t.Fatalf("after the cancellation = %+v, available %d", r, e.accounts.available)
	}
	// SyncReports sees the same cancellation and does nothing more.
	if n := e.sync(t); n != 0 {
		t.Fatalf("acted on %d", n)
	}
}

func TestEventsWhileTheDICTIsDown(t *testing.T) {
	e := newEnv(t)
	e.dict.fail = pix.ErrUnavailable
	if _, err := e.svc.SyncEvents(context.Background()); !errors.Is(err, pix.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestRecoveryCancelledWhoseAnswerWasLost(t *testing.T) {
	ctx := context.Background()
	e := contestEnv(t)
	c := e.recover(t)
	// cancelled in the DICT, but the answer never reached the wallet
	f := e.dict.recoveries[c.FundsRecoveryID]
	f.Status = "CANCELLED"
	e.dict.recoveries[f.ID] = f
	if _, err := e.pool.Exec(ctx, `UPDATE med_contests SET updated_at = now() - interval '2 hours' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	e.syncContests(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestCancelled {
		t.Fatalf("contest = %+v", c)
	}
}

func TestRecoveryFoundAfterItWasAnalysed(t *testing.T) {
	e := contestEnv(t)
	e.dict.loseAnswer = true
	c := e.recover(t)
	e.dict.analysed("fr-77", "AGREED")
	backdate(t, e, c.ID)
	e.syncContests(t)
	if c = e.contestNow(t, c.ID); c.Status != med.ContestRefundRequested || c.FundsRecoveryID != "fr-77" {
		t.Fatalf("contest = %+v", c)
	}
	// The event of the analysis comes after: nothing more to do.
	if n := e.syncEvents(t); n != 0 {
		t.Fatalf("acted on %d", n)
	}
}
