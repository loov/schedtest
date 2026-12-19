package modeltest

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/loov/schedtest"
)

// TestErrgroup checks that Wait returns the first error and that the
// group's context is canceled with it.
func TestErrgroup(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		boom := errors.New("boom")
		s.Go("", func(*schedtest.Actor) {
			g, ctx := errgroup.WithContext(context.Background())
			g.SetLimit(1)
			g.Go(func() error { return boom })
			g.Go(func() error {
				<-ctx.Done()
				return ctx.Err()
			})
			if err := g.Wait(); err != boom || context.Cause(ctx) != boom {
				panic("wrong error")
			}
		})
	}, schedtest.Options{})
}

// TestSemaphore checks that a weighted semaphore admits at most its size.
func TestSemaphore(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		sem := semaphore.NewWeighted(2)
		inside := 0
		for range 3 {
			s.Go("", func(a *schedtest.Actor) {
				if err := sem.Acquire(context.Background(), 1); err != nil {
					panic(err)
				}
				inside++
				a.Step("inside")
				inside--
				sem.Release(1)
			})
		}
		s.Invariant(func() bool { return inside <= 2 })
	}, schedtest.Options{})
}
