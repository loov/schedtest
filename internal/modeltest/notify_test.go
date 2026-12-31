package modeltest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestCancelCallback races cancellation against stopping a callback and checks
// that stopping succeeds at most once.
func TestCancelCallback(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			fired := make(chan struct{})
			stop := context.AfterFunc(ctx, func() { close(fired) })
			s.Go("", func(*schedtest.Actor) { cancel() })
			s.Go("", func(*schedtest.Actor) {
				if !stop() {
					<-fired
				}
				if stop() {
					panic("stopped twice")
				}
			})
		}, schedtest.Options{})
	}
}

// TestNotifyAfterCancel checks that registering on an already canceled context
// starts the callback immediately.
func TestNotifyAfterCancel(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			done := make(chan int)
			stop := context.AfterFunc(ctx, func() { done <- 1 })
			defer stop()
			if stop() || <-done != 1 {
				panic("missed cancellation")
			}
		})
	}, schedtest.Options{})
}

// TestTimerChannels checks timer channel visibility, delivery times and the
// effects of stopping and resetting timers.
func TestTimerChannels(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				tm := time.NewTimer(time.Second)
				defer tm.Stop()
				if cap(tm.C) != 0 || len(tm.C) != 0 || !tm.Stop() || tm.Stop() {
					panic("stop")
				}
				start := time.Now()
				tm.Reset(2 * time.Second)
				if (<-tm.C).Before(start.Add(2 * time.Second)) {
					panic("early delivery")
				}
				if tm.Stop() {
					panic("stale delivery")
				}
				tick := time.NewTicker(time.Second)
				defer tick.Stop()
				<-tick.C
				tick.Reset(time.Second)
				<-tick.C
				tick.Stop()
				<-time.After(time.Second)
			})
		}, schedtest.Options{})
	}
}

// TestTickerStopDrains checks that a tick buffered before Ticker.Stop is not
// received afterwards, as in Go 1.23 and later.
func TestTickerStopDrains(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				tick := time.NewTicker(time.Second)
				time.Sleep(2 * time.Second)
				tick.Stop()
				select {
				case <-tick.C:
					panic("stale tick after Stop")
				default:
				}
			})
		}, schedtest.Options{})
	}
}

func TestTimerKeepsOriginalChannel(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("timer", func(a *schedtest.Actor) {
				tm := time.NewTimer(time.Second)
				c := tm.C
				tm.C = nil
				<-c
				a.Step("expired")
				tm.Reset(time.Second)
				<-c
			})
			s.Go("ticker", func(a *schedtest.Actor) {
				tk := time.NewTicker(time.Second)
				c := tk.C
				tk.C = make(chan time.Time)
				<-c
				tk.Stop()
			})
		}, schedtest.Options{})
	}
}

func TestCanRejectsCallback(t *testing.T) {
	for _, late := range []bool{false, true} {
		m, err := schedtest.CompileCase(late, func(s *schedtest.Scenario, late bool) {
			ctx, cancel := context.WithCancel(context.Background())
			if late {
				cancel()
			} else {
				context.AfterFunc(ctx, func() {})
			}
			s.Go("", func(*schedtest.Actor) {
				s.Can(func() bool {
					if late {
						context.AfterFunc(ctx, func() {})
					} else {
						cancel()
					}
					return true
				})
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || !strings.Contains(err.Error(), "go in Can probe") {
			t.Errorf("late %t: %v", late, err)
		}
	}
}

// Done closes before the walk reaches AfterFunc. The stop may still win
// even when the callback is the only child keeping that walk pending.
func TestCancelCallbackAfterDone(t *testing.T) {
	for how := range 3 {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, how, func(s *schedtest.Scenario, how int) {
			var ctx context.Context
			var cancel context.CancelFunc
			if how == 1 {
				ctx, cancel = context.WithTimeout(context.Background(), time.Second)
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}
			var child context.Context
			var release context.CancelFunc
			if how == 2 {
				child, release = context.WithCancel(ctx)
			}
			fired := make(chan struct{}, 1)
			var early bool
			stop := context.AfterFunc(context.WithValue(ctx, 1, 2), func() {
				early = how == 2 && child.Err() == nil
				fired <- struct{}{}
			})
			if how != 1 {
				s.Go("cancel", func(*schedtest.Actor) {
					cancel()
					if stop() {
						panic("callback still pending after cancel returned")
					}
				})
			}
			var stopped, ran bool
			s.Go("observe", func(*schedtest.Actor) {
				defer cancel()
				if how == 2 {
					defer release()
				}
				<-ctx.Done()
				stopped = stop()
				if !stopped {
					<-fired
					ran = true
				}
				if stopped && how == 2 && child.Err() == nil {
					panic("stop returned before parent released its lock")
				}
			})
			s.Invariant(func() bool { return !stopped || len(fired) == 0 })
			s.Cover("stop won", func() bool { return stopped })
			s.Cover("callback won", func() bool { return ran })
			if how == 2 {
				s.Cover("callback before child", func() bool { return early })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}
