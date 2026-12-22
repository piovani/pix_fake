package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

func notificationMock(t *testing.T, method, path, body string, out any) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx(t), method, os.Getenv("WALLET_E2E_NOTIFICATION_URL")+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s = %d", method, path, resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

// A Pix received while the notification service fails is told once, when it answers again.
func TestNotificationSurvivesTheServiceFailing(t *testing.T) {
	e := setup(t)
	if e.spi == "" || os.Getenv("WALLET_E2E_NOTIFICATION_URL") == "" {
		t.Skip("WALLET_E2E_SPI_URL and WALLET_E2E_NOTIFICATION_URL are needed")
	}
	notificationMock(t, http.MethodPost, "/mock/faults", `{"status":503,"count":2}`, nil)
	t.Cleanup(func() { notificationMock(t, http.MethodPost, "/mock/faults", `{"count":0}`, nil) })
	before := e.balance(t).AvailableCents
	sent := e.bankPays(t, `{"from":"99000002","to":"99000001","to_account":"00123456","amount":"3.21","key":"ana.souza@example.com"}`)
	payment := e.waitReceived(t, sent)
	if payment == nil || e.balance(t).AvailableCents != before+321 {
		t.Fatalf("received: %v", payment)
	}

	told := 0
	eventually(t, "the notification of the Pix received", func() bool {
		var out struct {
			Notifications []struct {
				Event string         `json:"event"`
				Data  map[string]any `json:"data"`
			} `json:"notifications"`
		}
		notificationMock(t, http.MethodGet, "/mock/notifications?accountId="+payment.AccountId, "", &out)
		told = 0
		for _, n := range out.Notifications {
			if n.Event == "pix.received" && n.Data["paymentId"] == payment.Id {
				told++
			}
		}
		return told > 0
	})
	if told != 1 {
		t.Fatalf("told %d times", told)
	}
	var left struct {
		Count int `json:"count"`
	}
	notificationMock(t, http.MethodGet, "/mock/faults", "", &left)
	if left.Count != 0 {
		t.Fatalf("%d failures never happened: the test proved nothing about them", left.Count)
	}
}
