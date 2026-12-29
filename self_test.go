package schedtest

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest/internal/search/visited"
)

// TestWorkerClaims checks that workers with separate page caches publish
// shared pages under the lock and claim each ID exactly once.
func TestWorkerClaims(t *testing.T) {
	Check(t, func(s *Scenario) {
		var mu sync.Mutex
		shared := visited.NewIDs()
		var claims atomic.Int32
		var done sync.WaitGroup
		done.Add(2)
		s.Group("worker", 2, func(*Actor) {
			defer done.Done()
			ids := shared
			for _, id := range []uint32{1, 4097, 1} {
				if !ids.Mark(id, &mu) {
					claims.Add(1)
				}
			}
		})
		s.Go("join", func(*Actor) {
			done.Wait()
			if claims.Load() != 2 || !shared.Mark(1, &mu) || !shared.Mark(4097, &mu) {
				panic("inconsistent page claims")
			}
		})
	}, Options{})
}

// TestWorkerFailurePublication checks that concurrent finishes add both
// workers' statistics and publish one consistent error, path and callback.
func TestWorkerFailurePublication(t *testing.T) {
	Check(t, func(s *Scenario) {
		p := new(pool)
		var done sync.WaitGroup
		done.Add(2)
		s.Group("finish", 2, func(a *Actor) {
			defer done.Done()
			i := a.Index()
			err := context.Canceled
			kind := noCallback
			if i == 1 {
				err, kind = context.DeadlineExceeded, traceCallback
			}
			p.finish(Stats{Steps: i + 1, Runs: 1, States: 1}, err, []Choice{{Actor: i}}, kind)
		})
		s.Go("join", func(*Actor) {
			done.Wait()
			if !p.stopped.Load() || p.stats.Steps != 3 || p.stats.States != 2 || p.stats.Runs != 2 {
				panic("lost result")
			}
			if (p.callback == traceCallback) != (p.path[0].Actor == 1) || (p.callback == traceCallback) != (p.err == context.DeadlineExceeded) {
				panic("mixed failure")
			}
		})
	}, Options{})
}
