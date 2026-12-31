package boundary_test

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseTryLock(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, x := range []int{1, 7} {
			m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, n int) {
				var mu sync.RWMutex
				var value int
				s.Go("read", func(a *schedtest.Actor) {
					mu.RLock()
					before := value
					a.Step("hold")
					if before != value {
						panic("write during read")
					}
					mu.RUnlock()
				})
				s.Go("write", func(a *schedtest.Actor) {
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
			for _, opts := range []schedtest.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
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
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var mu sync.Mutex
			var n int
			s.Go("holder", func(a *schedtest.Actor) {
				if mu.TryLock() {
					a.Step("held")
					mu.Unlock()
					n++
				}
			})
			s.Go("change", func(*schedtest.Actor) { n++ })
		})
		if err != nil {
			t.Fatal(err)
		}
		c := schedtest.Choice{Actor: 0}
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
