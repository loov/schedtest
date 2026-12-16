package modeltest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

// TestErrorChain checks error identity and matching through wrapping and
// joining.
func TestErrorChain(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan error, 1)
		s.Go("", func(*schedtest.Actor) {
			cause := errors.New("oops")
			wrapped := fmt.Errorf("read: %w", cause)
			if errors.Unwrap(wrapped) != cause || errors.Is(cause, errors.New("oops")) {
				panic("identity")
			}
			ch <- errors.Join(nil, wrapped, context.Canceled)
		})
		s.Go("", func(*schedtest.Actor) {
			err := <-ch
			if !errors.Is(err, context.Canceled) || errors.Unwrap(err) != nil || err.Error() != "read: oops\ncontext canceled" {
				panic("join")
			}
		})
	}, schedtest.Options{})
}

// reason gives a package-level value a pointer method for replacement testing.
type reason string

var shutdown = reason("shutdown")

// err panics if execution reaches the original method.
func (r *reason) err() error { panic("not modeled") }

// reasonError converts the replacement's receiver into an error with the same
// text.
func reasonError(r *reason) error { return errors.New(string(*r)) }

// TestReplacementReceiver checks that the replacement can read a global
// through its pointer receiver.
func TestReplacementReceiver(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.reason.err": schedtest.Replacement(reasonError)}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if shutdown.err().Error() != "shutdown" {
				panic("wrong reason")
			}
		})
	}, schedtest.Options{})
}
