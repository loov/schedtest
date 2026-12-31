package boundary_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseCondition(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, skip := range []bool{false, true} {
			m, err := schedtest.CompileCase(skip, func(s *schedtest.Scenario, skip bool) {
				var mu sync.Mutex
				c := sync.NewCond(&mu)
				var open bool
				s.Go("wait", func(*schedtest.Actor) {
					mu.Lock()
					for !open {
						c.Wait()
					}
					mu.Unlock()
				})
				s.Go("open", func(*schedtest.Actor) {
					mu.Lock()
					open = true
					if !skip {
						c.Signal()
					}
					mu.Unlock()
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(schedtest.Options{Exhaustive: true})
			if !skip {
				if err != nil || !stats.Complete || stats.Runs != 7 {
					t.Fatal(stats, err)
				}
				continue
			}
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || f.Cause != schedtest.Deadlock(0) {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
			r, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || r.Cause != f.Cause {
				t.Fatal(f, err)
			}
		}
	})
}
