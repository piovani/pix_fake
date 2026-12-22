package pix_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"pixfake/mock/spi/internal/iso"
	"pixfake/mock/spi/internal/memstore"
	"pixfake/mock/spi/internal/pix"
)

// lateLookup lets a second copy of an order run to the end right after the first one found nothing.
type lateLookup struct {
	*memstore.Store
	id     string
	second func()
}

func (s *lateLookup) GetPayment(ctx context.Context, id string) (pix.Payment, error) {
	p, err := s.Store.GetPayment(ctx, id)
	if second := s.second; id == s.id && second != nil {
		s.second = nil
		second()
	}
	return p, err
}

func (e *env) raceOn(id string, second func()) {
	proc := pix.NewProcessor(e.svc, &lateLookup{Store: e.store, id: id, second: second}, pix.DefaultParticipants(),
		pix.AcceptAll{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	proc.SetClock(func() time.Time { return e.clock })
	e.svc.SetHandler(proc)
}

// The balance covers one copy: the other must get the first one's outcome, not AM04.
func TestConcurrentCopiesOfAnOrder(t *testing.T) {
	e := newEnv(t, nil)
	e.setBalance(alfa, 1000)
	o := order{sender: alfa, payee: wallet, amount: "10.00"}
	e.raceOn(e2eA, func() { e.sendOrder(o) })
	e.sendOrder(o)
	if sts := e.readStatuses(alfa); len(sts) != 0 {
		t.Fatalf("payer got %+v; want nothing while the order waits for the receiver", sts)
	}
	if p := e.position(alfa); p.BlockedCents != 1000 {
		t.Fatalf("position = %+v", p)
	}
}

func TestConcurrentCopiesOfAReturn(t *testing.T) {
	e := paidToWallet(t)
	e.setBalance(wallet, 1050)
	req := returnReq{sender: wallet, destinatario: alfa}
	e.raceOn(rtr1, func() { e.sendReturn(req) })
	e.sendReturn(req)
	for _, st := range e.readStatuses(wallet) {
		if st.Status == iso.StatusRejected {
			t.Fatalf("a copy was refused: %s", st.ReasonCode())
		}
	}
}
