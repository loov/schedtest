package modeltest

import (
	"errors"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestParallelLaneDeadlock(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var mu sync.Mutex
		slots := make([]int, 4)
		padding := make([]int, 3000) // force a paged heap
		for i := range slots {
			s.Go("actor", func(a *schedtest.Actor) {
				slots[i] = a.Choose("write", 20) + 1
				mu.Lock()
				padding[0] = slots[i]
			})
		}
		schedtest.Lanes(s, 0, slots)
	}
	for range 10 {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{Symmetry: true, Workers: 4})
		if failure == nil {
			t.Fatal("missing deadlock")
		}
		if _, ok := errors.AsType[schedtest.Deadlock](failure); !ok {
			t.Fatal(failure)
		}
	}
}
