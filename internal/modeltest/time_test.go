package modeltest

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestTimeArithmetic checks Time comparisons, Sub and the integer
// Duration methods on the logical clock.
func TestTimeArithmetic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			start := time.Now()
			time.Sleep(1500 * time.Millisecond)
			now := time.Now()
			d := now.Sub(start)
			if d != 1500*time.Millisecond || d.Milliseconds() != 1500 || d.Microseconds() != 1500000 || d.Nanoseconds() != 1500000000 {
				panic("wrong duration")
			}
			if !now.After(start) || start.After(now) || !start.Equal(start) || now.Equal(start) {
				panic("wrong order")
			}
			if start.Compare(now) != -1 || now.Compare(start) != 1 || now.Compare(now) != 0 {
				panic("wrong compare")
			}
		})
	}, schedtest.Options{})
}

// TestLongTicker checks that a ticker whose second tick lies past the end
// of the clock does not tick in the past.
func TestLongTicker(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		tick := time.NewTicker(math.MaxInt64 / 3 * 2)
		s.Go("", func(a *schedtest.Actor) {
			if first, second := <-tick.C, <-tick.C; !second.After(first) {
				a.Fatal("second tick before the first")
			}
		})
	}, schedtest.Options{})
}

// TestLastClock checks a difference that fits even when one operand
// falls exactly at the end of the model clock.
func TestLastClock(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("clock", func(a *schedtest.Actor) {
			const span = time.Duration(math.MaxInt64 - (1 << 59))
			end := time.Now().Add(span)
			prev := end.Add(-time.Second)
			if end.Sub(prev) != time.Second || prev.Sub(end) != -time.Second || time.Until(end) != span || time.Since(end) != -span {
				a.Fatalf("wrong clock difference %d %d %d %d", end.Sub(prev), prev.Sub(end), time.Until(end), time.Since(end))
			}
		})
	}, schedtest.Options{})
}

func TestBeyondClock(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("clock", func(a *schedtest.Actor) {
			now := time.Now()
			last := now.Add(math.MaxInt64)
			for _, d := range []time.Duration{1, time.Second, 1 << 59} {
				prev := now.Add(math.MaxInt64 - d)
				if !prev.Before(last) || !last.After(prev) || last.Compare(prev) != 1 || prev == last ||
					last.Sub(prev) != d || prev.Sub(last) != -d || time.Until(last) != math.MaxInt64 ||
					!last.Add(-d).Equal(prev) || !prev.Add(d).Equal(last) {
					a.Fatal("wrong time beyond clock")
				}
			}
		})
	})
}

func TestDeadlineBeyondClock(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("clock", func(a *schedtest.Actor) {
			now := time.Now()
			d := now.Add(math.MaxInt64 - 1)
			ctx, cancel := context.WithDeadline(context.Background(), d)
			defer cancel()
			child, stop := context.WithTimeout(ctx, math.MaxInt64)
			defer stop()
			for _, c := range []context.Context{ctx, child} {
				if got, ok := c.Deadline(); !ok || !got.Equal(d) {
					a.Fatal("wrong deadline")
				}
			}
		})
	})
}
