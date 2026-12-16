package modeltest

import (
	"context"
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
