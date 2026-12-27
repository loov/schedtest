package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseTryLock(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, x := range []int{1, 7} {
			m, err := st.CompileCase(x, func(s *st.Scenario, n int) {
				var mu sync.RWMutex
				var value int
				s.Go("read", func(a *st.Actor) {
					mu.RLock()
					before := value
					a.Step("hold")
					if before != value {
						panic("write during read")
					}
					mu.RUnlock()
				})
				s.Go("write", func(a *st.Actor) {
					if !mu.TryLock() {
						a.Step("miss")
						return
					}
					defer mu.Unlock()
					value = n
					a.Step("write")
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
				got, err := m.Explore(opts)
				if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 44 {
					t.Fatal(x, opts, got, err)
				}
			}
		}
	})
}

// Resuming Step runs through the unlock and the increment. A reduction
// must see both writes even though there is a separate unlock PC.
func TestCaseTryLockAccess(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var mu sync.Mutex
			var n int
			s.Go("holder", func(a *st.Actor) {
				if mu.TryLock() {
					a.Step("held")
					mu.Unlock()
					n++
				}
			})
			s.Go("change", func(*st.Actor) { n++ })
		})
		if err != nil {
			t.Fatal(err)
		}
		c := st.Choice{Actor: 0}
		try := m.Resume(m.Initial, c)
		held := m.Resume(try, c)
		lock := m.Access(try, 0)
		count := m.Access(m.Initial, 1)
		release := m.Access(held, 0)
		if lock.Unknown || count.Unknown || release.Unknown || lock.Write == 0 || count.Write == 0 ||
			lock.Write&count.Write != 0 || release.Write != lock.Write|count.Write || release.Read&count.Read != count.Read {
			t.Fatal(lock, count, release)
		}
		if _, n := m.Offer(m.Resume(held, c), 0); n != 0 {
			t.Fatal("unlock added an extra step")
		}
	})
}
