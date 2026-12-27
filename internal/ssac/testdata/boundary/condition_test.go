package boundary_test

import (
	"errors"
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseCondition(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, skip := range []bool{false, true} {
			m, err := st.CompileCase(skip, func(s *st.Scenario, skip bool) {
				var mu sync.Mutex
				c := sync.NewCond(&mu)
				var open bool
				s.Go("wait", func(*st.Actor) {
					mu.Lock()
					for !open {
						c.Wait()
					}
					mu.Unlock()
				})
				s.Go("open", func(*st.Actor) {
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
			stats, err := m.Explore(st.Options{Exhaustive: true})
			if !skip {
				if err != nil || !stats.Complete || stats.Runs != 7 {
					t.Fatal(stats, err)
				}
				continue
			}
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || f.Cause != st.Deadlock(0) {
				t.Fatal(err)
			}
			_, err = m.Explore(st.Options{Schedule: st.Schedule(f.Reproducer())})
			r, ok := errors.AsType[*st.Failure](err)
			if !ok || r.Cause != f.Cause {
				t.Fatal(f, err)
			}
		}
	})
}
