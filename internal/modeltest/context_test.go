package modeltest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// closer exercises deferred interface dispatch when a canceled actor returns.
type closer interface {
	// Close runs when the actor returns from its cancellation wait.
	Close()
}

// countClose counts deferred calls through the closer interface.
type countClose struct{ n int }

// Close records one invocation of the deferred method.
func (c *countClose) Close() { c.n++ }

// TestCancellation races explicit cancellation against the parent deadline and
// checks the child's error and deadline.
func TestCancellation(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		child, stop := context.WithCancel(parent)
		var counter countClose
		var c closer = &counter
		s.Go("", func(*schedtest.Actor) { cancel() })
		s.Go("", func(*schedtest.Actor) {
			defer stop()
			defer c.Close()
			<-child.Done()
			if child.Err() != parent.Err() || (child.Err() != context.Canceled && child.Err() != context.DeadlineExceeded) {
				panic("wrong cancellation")
			}
			if _, ok := child.Deadline(); !ok {
				panic("lost deadline")
			}
		})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// TestCancelHistory checks that a receive from Done traces back to the
// cancel that closed it.
func TestCancelHistory(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		s.Go("", func(a *schedtest.Actor) { a.Step("cancel"); cancel() })
		s.Go("", func(*schedtest.Actor) { <-ctx.Done(); panic("done") })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	canceled := 0
	for _, e := range f.Events {
		if e.Choice.Label == "cancel" {
			canceled = e.Step
		}
	}
	// If cancellation came first, Done reads the shared closed channel
	// before the receive. The dependency then goes through that read.
	if canceled == 0 || !slices.ContainsFunc(f.CausalChain(len(f.Events)), func(e schedtest.Event) bool { return e.Step == canceled }) {
		t.Fatal(f.Events)
	}
}

// TestCancelFuncConversion checks that a cancel function stored as a
// plain function still cancels its context.
func TestCancelFuncConversion(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			var stop func() = cancel
			cause, cancelCause := context.WithCancelCause(context.Background())
			var stopCause func(error) = cancelCause
			stop()
			stopCause(context.DeadlineExceeded)
			<-ctx.Done()
			if context.Cause(cause) != context.DeadlineExceeded {
				panic("wrong cause")
			}
		})
	}, schedtest.Options{})
}

// Go closes a parent's Done channel before walking its children. The
// child can still be live when a waiter wakes, but must be canceled
// before cancel returns or Cause acquires the parent's mutex.
func TestContextPropagation(t *testing.T) {
	for how := range 4 {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, how, func(s *schedtest.Scenario, how int) {
			var parent context.Context
			var cancel context.CancelFunc
			if how == 3 {
				parent, cancel = context.WithTimeout(context.Background(), time.Second)
			} else {
				parent, cancel = context.WithCancel(context.Background())
			}
			child, stop := context.WithCancel(parent)
			grandchild, release := context.WithCancel(child)
			done := parent.Done()
			s.Go("cancel", func(*schedtest.Actor) {
				switch how {
				case 0:
					cancel()
					if grandchild.Err() == nil {
						panic("cancel returned early")
					}
				case 1:
					defer cancel()
				case 2:
					go cancel()
				}
			})
			var early bool
			s.Go("observe", func(a *schedtest.Actor) {
				defer stop()
				defer release()
				<-done
				early = child.Err() == nil
				switch a.Choose("observe", 4) {
				case 0:
					if context.Cause(parent) != parent.Err() {
						panic("wrong parent cause")
					}
				case 1:
					_, cancelNew := context.WithCancel(parent)
					defer cancelNew()
				case 2:
					context.AfterFunc(parent, func() {})
				case 3:
					cancel()
				}
				if context.Cause(grandchild) != parent.Err() {
					panic("wrong cause")
				}
				select {
				case <-grandchild.Done():
				default:
					panic("grandchild still running")
				}
			})
			s.Cover("child still live", func() bool { return early })
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}

// A deadline must finish the walk even if every actor waits on a child.
func TestContextDeadlinePropagation(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		parent, cancel := context.WithTimeoutCause(context.Background(), time.Second, context.Canceled)
		child, stop := context.WithCancel(context.WithValue(parent, 1, 2))
		callback := make(chan struct{})
		context.AfterFunc(child, func() { close(callback) })
		timer := make(chan struct{})
		time.AfterFunc(time.Second, func() { close(timer) })
		s.Go("wait", func(*schedtest.Actor) {
			defer cancel()
			defer stop()
			<-child.Done()
			<-callback
			<-timer
			if child.Err() != context.DeadlineExceeded || context.Cause(child) != context.Canceled {
				panic("wrong cancellation")
			}
		})
	}, schedtest.Options{})
}

func TestContextTimerScript(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		child, stop := context.WithCancel(parent)
		time.AfterFunc(time.Second, func() {})
		s.Go("wait", func(*schedtest.Actor) { <-child.Done(); stop(); cancel() })
	})
	if err != nil {
		t.Fatal(err)
	}
	var script schedtest.Script
	script.Advance(time.Second)
	script.Run("timer")
	path, err := script.Resolve(m)
	if err != nil || len(path) != 2 || path[1].Label != "timer" {
		t.Fatal(path, err)
	}
}

// An unused deadline propagation slot has no actor waiting on it.
func TestIdleContextPropagation(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Eventually(func() bool { return false })
		s.Go("actor", func(*schedtest.Actor) {
			_, cancel := context.WithTimeout(context.Background(), time.Second)
			cancel()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Waits) != 0 || len(f.WaitFor) != 0 {
		t.Fatal(err)
	}
}

// Acquiring a canceled context's mutex must not finish another parent's
// pending cancellation, even when both parents have the same cause.
func TestContextCancellationIsolation(t *testing.T) {
	for how := range 4 {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, how, func(s *schedtest.Scenario, how int) {
			parent, cancel := context.WithCancel(context.Background())
			child, release := context.WithCancel(parent)
			other, stop := context.WithCancel(context.Background())
			stop()
			wrapped := context.WithValue(other, 1, 2)
			s.Go("cancel", func(*schedtest.Actor) { cancel() })
			var live bool
			s.Go("observe", func(*schedtest.Actor) {
				defer release()
				<-parent.Done()
				switch how {
				case 0:
					_ = context.Cause(wrapped)
				case 1:
					stop()
				case 2:
					_, cancelNew := context.WithCancel(wrapped)
					defer cancelNew()
				case 3:
					context.AfterFunc(wrapped, func() {})
				}
				live = child.Err() == nil
			})
			s.Cover("unrelated child still live", func() bool { return live })
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}

// Two parents can close Done before either cancellation reaches a child.
// Both orders of completing the walks must remain possible.
func TestConcurrentContextPropagation(t *testing.T) {
	for how := range 3 {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, how, func(s *schedtest.Scenario, how int) {
			var p, q context.Context
			var cancelP, cancelQ context.CancelFunc
			if how == 0 {
				p, cancelP = context.WithCancel(context.Background())
				s.Go("cancel p", func(*schedtest.Actor) { cancelP() })
			} else {
				p, cancelP = context.WithTimeout(context.Background(), time.Second)
			}
			if how < 2 {
				q, cancelQ = context.WithCancel(context.Background())
				s.Go("cancel q", func(*schedtest.Actor) { cancelQ() })
			} else {
				q, cancelQ = context.WithTimeout(context.Background(), time.Second)
			}
			a, stopA := context.WithCancel(context.WithValue(p, 1, 2))
			b, stopB := context.WithCancel(q)
			var firstA, firstB bool
			s.Go("observe", func(actor *schedtest.Actor) {
				defer cancelP()
				defer cancelQ()
				defer stopA()
				defer stopB()
				<-p.Done()
				<-q.Done()
				if a.Err() != nil || b.Err() != nil {
					return
				}
				actor.Step("both pending")
				firstA = a.Err() != nil && b.Err() == nil
				firstB = b.Err() != nil && a.Err() == nil
			})
			s.Cover("first a", func() bool { return firstA })
			s.Cover("first b", func() bool { return firstB })
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}

// A winning cancel removes the child under the parent's mutex. If the
// parent already closed Done, it must finish its walk before that returns.
func TestCancelRemovesChild(t *testing.T) {
	for how := range 4 {
		m, err := schedtest.CompileCase(how, func(s *schedtest.Scenario, how int) {
			p, cancel := context.WithCancel(context.Background())
			wrapped := context.WithValue(p, 1, 2)
			c, stop := context.WithCancelCause(wrapped)
			sibling, release := context.WithCancel(p)
			own := errors.New("own")
			if how == 2 {
				_, end := context.WithCancel(c)
				s.Go("release", func(*schedtest.Actor) { end() })
			}
			var endTimer context.CancelFunc
			if how == 3 {
				_, endTimer = context.WithTimeout(wrapped, time.Hour)
			}
			done := p.Done()
			s.Go("cancel", func(*schedtest.Actor) { cancel() })
			s.Go("observe", func(*schedtest.Actor) {
				defer release()
				<-done
				func() {
					if how == 3 {
						endTimer()
						return
					}
					if how == 1 {
						defer stop(own)
						return
					}
					stop(own)
				}()
				if (how == 3 || context.Cause(c) == own) && sibling.Err() == nil {
					panic("live sibling")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}

// A removed ordinary child and a timer born expired both skip the
// parent's lock on a second cancel. TestCancelRemovesChild covers
// the opposite case for a timer created with a future deadline.
func TestRepeatedCancelLeavesSiblingLive(t *testing.T) {
	for _, expired := range []bool{false, true} {
		m, err := schedtest.CompileCase(expired, func(s *schedtest.Scenario, expired bool) {
			p, cancel := context.WithCancel(context.Background())
			var stop context.CancelFunc
			if expired {
				_, stop = context.WithTimeout(p, 0)
			} else {
				_, stop = context.WithCancel(p)
				stop()
			}
			sibling, release := context.WithCancel(p)
			done := p.Done()
			var live bool
			s.Go("cancel", func(*schedtest.Actor) { cancel() })
			s.Go("observe", func(*schedtest.Actor) {
				defer release()
				<-done
				stop()
				live = sibling.Err() == nil
			})
			s.Cover("sibling still live", func() bool { return live })
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Errorf("expired=%v: %v", expired, err)
		}
	}
}

// Cause, registering or removing a child and repeating a cancel all
// need the mutex that a parent holds while walking its children.
func TestCanDuringCancel(t *testing.T) {
	for how := range 4 {
		m, err := schedtest.CompileCase(how, func(s *schedtest.Scenario, how int) {
			p, cancel := context.WithCancel(context.Background())
			wrapped := context.WithValue(p, 1, 2)
			child, stop := context.WithCancel(wrapped)
			s.Go("cancel", func(*schedtest.Actor) { cancel() })
			s.Invariant(func() bool {
				locked := p.Err() != nil && child.Err() == nil
				ready := s.Can(func() bool {
					switch how {
					case 0:
						_ = context.Cause(wrapped)
					case 1:
						_, release := context.WithCancel(wrapped)
						release()
					case 2:
						cancel()
					case 3:
						stop()
					}
					return true
				})
				return ready != locked
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Errorf("case %d: %v", how, err)
		}
	}
}

//schedtest:requires context.Cause(parent) == nil || child.Err() != nil
func checkCause(parent, child context.Context) {}

func TestReadOnlyCauseDuringCancel(t *testing.T) {
	for kind := range 3 {
		m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind int) {
			parent, cancel := context.WithCancel(context.Background())
			wrapped := context.WithValue(parent, 1, 2)
			child, stop := context.WithCancel(wrapped)
			s.Go("cancel", func(*schedtest.Actor) { cancel(); stop(); checkCause(parent, child) })
			switch kind {
			case 0:
				s.Invariant(func() bool { return context.Cause(parent) == nil || child.Err() != nil })
			case 1:
				s.Go("reader", func(*schedtest.Actor) { <-parent.Done(); checkCause(wrapped, child) })
			case 2:
				s.Invariant(func() bool { return child.Err() == nil || context.Cause(wrapped) != nil })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Exhaustive: true})
		if kind == 2 && err != nil || kind != 2 && !errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("case %d: %v", kind, err)
		}
	}
}
