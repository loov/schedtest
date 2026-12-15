package model_test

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
		s.Go(func() {
			cause := errors.New("oops")
			wrapped := fmt.Errorf("read: %w", cause)
			if errors.Unwrap(wrapped) != cause || errors.Is(cause, errors.New("oops")) {
				panic("identity")
			}
			ch <- errors.Join(nil, wrapped, context.Canceled)
		})
		s.Go(func() {
			err := <-ch
			if !errors.Is(err, context.Canceled) || errors.Unwrap(err) != nil || err.Error() != "read: oops\ncontext canceled" {
				panic("join")
			}
		})
	})
}
