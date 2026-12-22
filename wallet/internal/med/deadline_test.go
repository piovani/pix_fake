package med_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"pixfake/wallet/internal/med"
	"pixfake/wallet/internal/platform/clock"
)

func TestDeadlines(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.dict.report("r1", "OPEN", 3000)
	e.sync(t)
	t.Cleanup(func() { clock.Set(0) })
	created := e.local(t, "r1").CreatedAt

	for _, tt := range []struct {
		name          string
		at            time.Time
		soon, overdue int64
	}{
		{"fresh", created.Add(time.Hour), 0, 0},
		{"two days left", created.Add(med.AnalysisPeriod - med.DueSoon + time.Minute), 1, 0},
		{"past", created.Add(med.AnalysisPeriod + time.Minute), 0, 1},
	} {
		clock.Set(time.Until(tt.at))
		soon, overdue, err := e.svc.Deadlines(ctx)
		if err != nil || soon != tt.soon || overdue != tt.overdue {
			t.Errorf("%s: soon %d overdue %d, %v", tt.name, soon, overdue, err)
		}
	}
}

func TestDashboardShowsTheDeadlines(t *testing.T) {
	raw, err := os.ReadFile("../../../monitoring/dashboards/pix-overview.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct {
			ID      int
			Targets []struct{ Expr string }
		}
	}
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatal(err)
	}
	ids, shown := map[int]bool{}, false
	for _, p := range dashboard.Panels {
		if p.ID != 0 && ids[p.ID] {
			t.Errorf("two panels with id %d", p.ID)
		}
		ids[p.ID] = true
		for _, target := range p.Targets {
			shown = shown || strings.Contains(target.Expr, "wallet_med_reports_due")
		}
	}
	if !shown {
		t.Error("no panel reads wallet_med_reports_due")
	}
}
