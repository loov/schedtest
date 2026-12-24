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

// A timer publishes its child's error before waiting to remove it
// from the parent. For two simultaneous timers the parent wins.
func TestDeadlineDuringParentCancel(t *testing.T) {
	for _, timer := range []bool{false, true} {
		m, err := schedtest.CompileCase(timer, func(s *schedtest.Scenario, timer bool) {
			var parent context.Context
			var cancel context.CancelFunc
			if timer {
				parent, cancel = context.WithTimeoutCause(context.Background(), time.Second, context.Canceled)
			} else {
				parent, cancel = context.WithCancel(context.Background())
				s.Go("cancel", func(*schedtest.Actor) { cancel() })
			}
			child, stop := context.WithTimeout(context.WithValue(parent, 1, 2), time.Second)
			d, _ := child.Deadline()
			done := parent.Done()
			var won bool
			s.Go("observe", func(*schedtest.Actor) {
				defer cancel()
				defer stop()
				<-done
				early := time.Until(d) > 0
				time.Sleep(2 * time.Second)
				won = early && child.Err() == context.DeadlineExceeded
				if timer {
					<-child.Done()
					if context.Cause(child) != context.Canceled {
						panic("lost parent cause")
					}
				}
			})
			if !timer {
				s.Cover("child deadline wins", func() bool { return won })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
			t.Errorf("timer=%v: %v", timer, err)
		}
	}
}
