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
