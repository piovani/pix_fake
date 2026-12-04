package pix

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

const recoveryXMLBody = `<FundsRecovery><FlowType>AUTOMATED</FlowType><RootTransactionId>E1</RootTransactionId><SituationType>SCAM</SituationType>` +
	`<ReportDetails>golpe</ReportDetails><ContactInformation><Email>med@wallet.example</Email><Phone>+5511900000000</Phone></ContactInformation>` +
	`<Id>fr1</Id><Status>AWAITING_ANALYSIS</Status><ReporterParticipant>99000001</ReporterParticipant>` +
	`<CreationTime>2026-11-27T10:00:00.000Z</CreationTime><LastModified>2026-11-27T10:00:00.000Z</LastModified></FundsRecovery>`

func TestFundsRecovery(t *testing.T) {
	c := medServer(t, func(r *http.Request, body string) (int, string) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/funds-recoveries":
			if !strings.Contains(body, "<CreateFundsRecoveryRequest><Participant>99000001</Participant><FundsRecovery><FlowType>AUTOMATED</FlowType>"+
				"<RootTransactionId>E1</RootTransactionId><SituationType>SCAM</SituationType><ReportDetails>golpe</ReportDetails>"+
				"<ContactInformation><Email>med@wallet.example</Email><Phone>+5511900000000</Phone></ContactInformation></FundsRecovery>") {
				t.Errorf("create body = %s", body)
			}
			return 201, `<CreateFundsRecoveryResponse>` + recoveryXMLBody + `<TrackingGraph><FundsRecoveryId>fr1</FundsRecoveryId></TrackingGraph></CreateFundsRecoveryResponse>`
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/funds-recoveries/fr1":
			return 200, `<GetFundsRecoveryResponse>` + recoveryXMLBody + `</GetFundsRecoveryResponse>`
		case r.URL.Path == "/api/v2/funds-recoveries/fr1/refund":
			if !strings.Contains(body, "<RefundFundsRecoveryRequest><Participant>99000001</Participant><FundsRecoveryId>fr1</FundsRecoveryId>") {
				t.Errorf("refund body = %s", body)
			}
			return 200, `<RefundFundsRecoveryResponse>` + strings.Replace(recoveryXMLBody, "AWAITING_ANALYSIS", "REFUNDING", 1) + `</RefundFundsRecoveryResponse>`
		case r.URL.Path == "/api/v2/funds-recoveries/fr1/cancel":
			if !strings.Contains(body, "<CancelFundsRecoveryRequest><Participant>99000001</Participant><FundsRecoveryId>fr1</FundsRecoveryId>") {
				t.Errorf("cancel body = %s", body)
			}
			return 200, `<CancelFundsRecoveryResponse>` + strings.Replace(recoveryXMLBody, "AWAITING_ANALYSIS", "CANCELLED", 1) + `</CancelFundsRecoveryResponse>`
		case r.URL.Path == "/api/v2/funds-recoveries/fr1/refunds":
			return 200, `<ListFundsRecoveryRefundsResponse><Refunds>` + refundXMLBody + `</Refunds></ListFundsRecoveryRefundsResponse>`
		case r.URL.Path == "/api/v2/infraction-reports/r1":
			return 200, `<GetInfractionReportResponse>` + reportXMLBody + `</GetInfractionReportResponse>`
		}
		t.Errorf("request = %s %s", r.Method, r.URL)
		return 404, ""
	})
	ctx := context.Background()
	f, err := c.CreateFundsRecovery(ctx, NewFundsRecovery{RootTransactionID: "E1", SituationType: "SCAM", Details: "golpe",
		ContactEmail: "med@wallet.example", ContactPhone: "+5511900000000"})
	if err != nil || f.ID != "fr1" || f.Status != "AWAITING_ANALYSIS" || f.Reporter != "99000001" || f.RootTransactionID != "E1" ||
		!f.Modified.Equal(time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("create = %+v, %v", f, err)
	}
	if f, err := c.GetFundsRecovery(ctx, "fr1"); err != nil || f.Details != "golpe" {
		t.Fatalf("get = %+v, %v", f, err)
	}
	if f, err := c.RefundFundsRecovery(ctx, "fr1"); err != nil || f.Status != "REFUNDING" {
		t.Fatalf("refund = %+v, %v", f, err)
	}
	if f, err := c.CancelFundsRecovery(ctx, "fr1"); err != nil || f.Status != "CANCELLED" {
		t.Fatalf("cancel = %+v, %v", f, err)
	}
	if refunds, err := c.FundsRecoveryRefunds(ctx, "fr1"); err != nil || len(refunds) != 1 || refunds[0].ID != "f1" {
		t.Fatalf("refunds = %+v, %v", refunds, err)
	}
	if r, err := c.GetInfractionReport(ctx, "r1"); err != nil || r.ID != "r1" {
		t.Fatalf("report = %+v, %v", r, err)
	}
}

func TestListEventNotifications(t *testing.T) {
	c := medServer(t, func(r *http.Request, _ string) (int, string) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v2/event-notifications" || q.Get("Participant") != "99000001" {
			t.Errorf("request = %s", r.URL)
		}
		if q.Get("Cursor") == "" {
			return 200, `<ListEventNotificationsResponse><HasMoreElements>true</HasMoreElements><NextCursor>Mg</NextCursor><EventNotifications>` +
				`<EventNotification><Id>2</Id><Event>FUNDS_RECOVERY_ANALYSED</Event><EntityType>FUNDS_RECOVERY</EntityType><EntityId>fr1</EntityId>` +
				`<Timestamp>2026-11-27T10:00:00.000Z</Timestamp><Participant>99000001</Participant></EventNotification>` +
				`</EventNotifications></ListEventNotificationsResponse>`
		}
		if q.Get("Cursor") != "Mg" {
			t.Errorf("cursor = %s", q.Get("Cursor"))
		}
		return 400, `<problem><type>https://dict.pi.rsfn.net.br/api/v2/error/BadRequest</type><title>Bad Request</title></problem>`
	})
	ctx := context.Background()
	page, err := c.ListEventNotifications(ctx, "")
	if err != nil || !page.HasMore || page.NextCursor != "Mg" || len(page.Events) != 1 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if e := page.Events[0]; e.ID != 2 || e.Type != EventRecoveryAnalysed || e.EntityType != "FUNDS_RECOVERY" || e.EntityID != "fr1" ||
		!e.Time.Equal(time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("event = %+v", e)
	}
	if _, err := c.ListEventNotifications(ctx, "Mg"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestFundsRecoveryErrors(t *testing.T) {
	c := medServer(t, func(r *http.Request, _ string) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/fr2") {
			return 200, `<GetFundsRecoveryResponse><FundsRecovery><Id>fr2</Id><LastModified>yesterday</LastModified></FundsRecovery></GetFundsRecoveryResponse>`
		}
		if r.URL.Path == "/api/v2/event-notifications" {
			return 200, `<ListEventNotificationsResponse><EventNotifications><EventNotification><Id>1</Id><Timestamp>x</Timestamp>` +
				`</EventNotification></EventNotifications></ListEventNotificationsResponse>`
		}
		return 400, `<problem><type>https://dict.pi.rsfn.net.br/api/v2/error/FundsRecoveryForTransactionAlreadyExists</type>` +
			`<title>FundsRecovery for transaction already exists</title></problem>`
	})
	ctx := context.Background()
	_, err := c.CreateFundsRecovery(ctx, NewFundsRecovery{RootTransactionID: "E1"})
	var api *APIError
	if !errors.As(err, &api) || api.Kind != "FundsRecoveryForTransactionAlreadyExists" || !errors.Is(err, ErrBadRequest) {
		t.Fatalf("create: %v", err)
	}
	for _, call := range []func() error{
		func() error { _, err := c.GetFundsRecovery(ctx, "fr2"); return err },
		func() error { _, err := c.ListEventNotifications(ctx, ""); return err },
		func() error { _, err := c.FundsRecoveryRefunds(ctx, "fr1"); return err },
		func() error { _, err := c.GetInfractionReport(ctx, "r1"); return err },
	} {
		if call() == nil {
			t.Fatal("an error was not reported")
		}
	}
}
