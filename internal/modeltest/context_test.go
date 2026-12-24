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

// TestContextPropagationLimit pins a documented gap in the interpreter.
// Go allows an observer of parent.Done to see child.Err() == nil while
// cancellation is still propagating. Update docs/model.md when the model
// starts exploring that order.
func TestContextPropagationLimit(t *testing.T) {
	m, err := (schedtest.ModelConfig{Interpret: true}).Compile(func(s *schedtest.Scenario) {
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		child, stop := context.WithCancel(parent)
		grandchild, release := context.WithCancel(child)
		done := parent.Done()
		s.Go("cancel", func(*schedtest.Actor) { cancel() })
		s.Go("observe", func(*schedtest.Actor) {
			defer stop()
			defer release()
			<-done
			if child.Err() == nil || context.Cause(grandchild) != parent.Err() {
				panic("observed cancellation in progress")
			}
			select {
			case <-grandchild.Done():
			default:
				panic("grandchild still running")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
		t.Fatal(err)
	}
}
