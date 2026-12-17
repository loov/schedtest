package schedtest

import (
	"sync"
	"testing"
)

var modelPool sync.Pool

func newBuffer() any { return new(int) }

func TestPoolPolicies(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		cfg := ModelConfig{Pools: map[string]string{"github.com/loov/schedtest.modelPool": Replacement(newBuffer)}, ReusePools: reuse}
		var scenario = func(s *Scenario) {
			s.Go("put", func(a *Actor) {
				p := modelPool.Get().(*int)
				*p = 17
				modelPool.Put(p)
				a.Step("reused")
				if *modelPool.Get().(*int) != 17 {
					a.Fatal("discarded")
				}
				if *modelPool.Get().(*int) != 0 {
					a.Fatal("stale")
				}
			})
		}
		m, err := cfg.Compile(scenario)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(Options{})
		if (err == nil) != reuse {
			t.Fatal(reuse, err)
		}
	}
}

func TestPoolInterleavings(t *testing.T) {
	cfg := ModelConfig{Pools: map[string]string{"github.com/loov/schedtest.modelPool": ""}, ReusePools: true}
	cfg.Check(t, func(s *Scenario) {
		taken := false
		s.Go("owner", func(*Actor) {
			modelPool.Put(new(int))
			modelPool.Get()
		})
		s.Go("borrower", func(*Actor) { taken = modelPool.Get() != nil })
		s.Cover("borrower wins", func() bool { return taken })
	}, Options{})
}
