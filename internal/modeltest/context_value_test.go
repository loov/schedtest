package modeltest

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestContextValues checks value lookup and cancellation causes across context
// wrappers.
func TestContextValues(t *testing.T) {
	// key distinguishes the scenario's value from unrelated context bindings.
	type key struct{}
	m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
		parent, cancel := context.WithCancelCause(context.Background())
		ctx := context.WithValue(parent, key{}, &item{n: 4})
		detached := context.WithoutCancel(ctx)
		child, stop := context.WithCancel(ctx)
		s.Go("", func(*schedtest.Actor) { defer cancel(io.EOF) })
		s.Go("", func(*schedtest.Actor) {
			<-child.Done()
			defer stop()
			if child.Err() != context.Canceled || context.Cause(child) != io.EOF || child.Value(key{}).(*item).n != 4 {
				panic("child")
			}
			if detached.Done() != nil || detached.Err() != nil || context.Cause(detached) != nil || detached.Value(key{}).(*item).n != 4 {
				panic("detached")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestTimeoutCause checks that the context reports DeadlineExceeded while
// retaining the supplied cause.
func TestTimeoutCause(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		ctx, stop := context.WithTimeoutCause(context.Background(), time.Second, io.EOF)
		s.Go("", func(*schedtest.Actor) {
			defer stop()
			<-ctx.Done()
			if ctx.Err() != context.DeadlineExceeded || context.Cause(ctx) != io.EOF {
				panic("cause")
			}
		})
	}, schedtest.Options{})
}

func TestDetachedDeadline(t *testing.T) {
	type key struct{}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("child", func(a *schedtest.Actor) {
			for _, delay := range []time.Duration{0, time.Second} {
				parent, cancel := context.WithTimeout(context.Background(), delay)
				detached := context.WithoutCancel(context.WithValue(parent, key{}, 1))
				child, stop := context.WithTimeoutCause(context.WithValue(detached, key{}, 2), 2*time.Second, io.EOF)
				<-child.Done()
				if child.Err() != context.DeadlineExceeded || context.Cause(child) != io.EOF || detached.Value(key{}) != 1 {
					a.Fatal("detached child lost its own deadline or inherited value")
				}
				stop()
				cancel()
			}
		})
	}, schedtest.Options{Verify: true})
}
