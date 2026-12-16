package modeltest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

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

type reason string

var shutdown = reason("shutdown")

func (r *reason) err() error      { panic("not modeled") }
func reasonError(r *reason) error { return errors.New(string(*r)) }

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
