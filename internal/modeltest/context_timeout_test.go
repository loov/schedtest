package modeltest

import (
	"context"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestNegativeContextTimeout(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
			defer cancel()
			caused, stop := context.WithTimeoutCause(context.Background(), -time.Second, context.Canceled)
			defer stop()
			for _, x := range []context.Context{ctx, caused} {
				d, ok := x.Deadline()
				if !ok || !d.Before(time.Now()) || x.Err() == nil {
					panic("past deadline")
				}
			}
		})
	}, schedtest.Options{})
}

func TestContextBeforeZero(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			zero := time.Time{}
			p, cancel := context.WithDeadline(context.Background(), zero)
			defer cancel()
			for _, d := range []time.Duration{-time.Hour, -1 << 63} {
				want := zero.Add(d)
				q, stop := context.WithDeadlineCause(p, want, context.Canceled)
				got, ok := q.Deadline()
				stop()
				if !ok || got != want {
					panic("earlier deadline lost")
				}
				r, end := context.WithDeadline(q, zero)
				got, ok = r.Deadline()
				end()
				if !ok || got != want {
					panic("inherited deadline lost")
				}
			}
		})
	}, schedtest.Options{})
}

func TestLastDeadline(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		const year = 365 * 24 * time.Hour
		ctx, cancel := context.WithTimeout(context.Background(), 280*year)
		timer := time.NewTimer(279 * year)
		s.Go("", func(*schedtest.Actor) {
			defer cancel()
			<-ctx.Done()
			select {
			case <-timer.C:
			default:
				panic("earlier timer missing")
			}
		})
	}, schedtest.Options{})
}
