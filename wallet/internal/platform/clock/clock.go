// Package clock is the time the services run on: the real one, moved by an offset that the tests set to make a
// deadline come (development only, see docs/architecture.md). PKI, signatures and timeouts keep the real time.
package clock

import (
	"sync/atomic"
	"time"
)

var offset atomic.Int64

func Now() time.Time { return time.Now().Add(Offset()) }

func Offset() time.Duration { return time.Duration(offset.Load()) }

func Set(d time.Duration) { offset.Store(int64(d)) }

// Change is a move of the clock: to an instant, from which it keeps running, or by an offset from the real time.
type Change struct {
	Instant *time.Time
	Offset  string
}

// OffsetOf is the offset the change asks for.
func OffsetOf(c Change) (time.Duration, error) {
	switch {
	case (c.Instant == nil) == (c.Offset == ""):
		return 0, errBadChange
	case c.Instant != nil:
		return time.Until(*c.Instant), nil
	}
	return time.ParseDuration(c.Offset)
}
