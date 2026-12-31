package schedtest

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest/internal/search"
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
		p := new(search.Pool)
		var done sync.WaitGroup
		done.Add(2)
		s.Group("finish", 2, func(a *Actor) {
			defer done.Done()
			i := a.Index()
			err := context.Canceled
			kind := search.NoCallback
			if i == 1 {
				err, kind = context.DeadlineExceeded, search.TraceCallback
			}
			p.Finish(Stats{Steps: i + 1, Runs: 1, States: 1}, err, []Choice{{Actor: i}}, kind)
		})
		s.Go("join", func(*Actor) {
			done.Wait()
			if !p.Stopped.Load() || p.Stats.Steps != 3 || p.Stats.States != 2 || p.Stats.Runs != 2 {
				panic("lost result")
			}
			if (p.Callback == search.TraceCallback) != (p.Path[0].Actor == 1) || (p.Callback == search.TraceCallback) != (p.Err == context.DeadlineExceeded) {
				panic("mixed failure")
			}
		})
	}, Options{})
}
