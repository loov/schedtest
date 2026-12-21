package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestConcurrentExplore checks that searches sharing one compiled machine
// do not disturb each other. Run it with -race.
func TestConcurrentExplore(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		n := 0
		for i := range 3 {
			s.Go("add", func(a *schedtest.Actor) {
				mu.Lock()
				v := n
				mu.Unlock()
				a.Step("pause")
				mu.Lock()
				n = v + 1 + i
				mu.Unlock()
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	reductions := []schedtest.Reduction{
		schedtest.ReductionNone,
		schedtest.ReductionPartialOrder,
		schedtest.ReductionDynamicOrder,
		schedtest.ReductionDPOR,
		schedtest.ReductionEntry,
	}
	want := make([]schedtest.Stats, len(reductions))
	for i, r := range reductions {
		if want[i], err = m.Explore(schedtest.Options{Reduction: r}); err != nil {
			t.Fatal(r, err)
		}
	}
	var wg sync.WaitGroup
	for i, r := range reductions {
		// Two searches of each reduction overlap with each other and with
		// the other reductions.
		for range 2 {
			wg.Go(func() {
				for range 15 {
					got, err := m.Explore(schedtest.Options{Reduction: r})
					if err != nil || got != want[i] {
						t.Errorf("reduction %d: %+v %v, want %+v", r, got, err, want[i])
						return
					}
				}
			})
		}
	}
	wg.Wait()
}

// TestWrappedResume checks that partial order runs a Resume the caller
// wrapped instead of the recording one that would bypass it.
func TestWrappedResume(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		n := 0
		s.Group("add", 2, func(a *schedtest.Actor) { a.Step("add"); n++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	resume, steps := m.Resume, 0
	m.Resume = func(s schedtest.ModelState, c schedtest.Choice) schedtest.ModelState {
		steps++
		return resume(s, c)
	}
	st, err := m.Explore(schedtest.Options{Reduction: schedtest.ReductionPartialOrder})
	if err != nil || steps < st.Steps {
		t.Fatal(st, steps, err)
	}
}
