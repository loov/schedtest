package schedtest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

func reach[S comparable](m search.Machine[S]) (reached, terminal map[S]bool, order []S) {
	reached, terminal = map[S]bool{}, map[S]bool{}
	for queue := []S{m.Initial}; len(queue) > 0; {
		s := queue[0]
		queue = queue[1:]
		offers := search.Offers(&m, s)
		if len(offers) == 0 {
			terminal[s] = true
		}
		for _, a := range offers {
			for v := range a.Count {
				a.Choice.Variant = v
				if next := m.Resume(s, a.Choice); !reached[next] {
					reached[next] = true
					order = append(order, next)
					queue = append(queue, next)
				}
			}
		}
	}
	return reached, terminal, order
}

// laneProgram runs three interchangeable workers. Each takes the steps
// p[0] and p[1], and the shared cell must not reach p[2].
func laneProgram(s *Scenario, p [3]int) {
	slots := make([]int, 3)
	var mu sync.Mutex
	shared := 0
	for id := range 3 {
		s.Go("worker", func(a *Actor) {
			for _, op := range p[:2] {
				switch op {
				case 0:
					a.Step("own")
					slots[id]++
				case 1:
					a.Step("load")
					slots[id] += shared
				case 2:
					a.Step("store")
					shared = slots[id] + 1
				case 3:
					mu.Lock()
					shared += slots[id] + 1
					mu.Unlock()
				case 4:
					slots[id] = shared
					a.Step("pause")
				}
				// An Invariant would rule out partial order with symmetry.
				if shared == p[2] {
					panic("bad")
				}
			}
		})
	}
	Lanes(s, 0, slots)
}

// TestLaneReductions compares the reductions of an interpreted machine with
// plain reachability. The lane walk belongs to the machine and runs only
// with its own checks, so compare whether the search finds a bad state. Every
// reduction also has to save steps somewhere, or the test would pass even if
// all of them fell back to a plain search.
func TestLaneReductions(t *testing.T) {
	modes := []struct {
		o    Options
		over int // the mode with one reduction less
	}{
		{Options{}, 0},
		{Options{Symmetry: true}, 0},
		{Options{Reduction: ReductionPartialOrder}, 0},
		{Options{Reduction: ReductionPartialOrder, Symmetry: true}, 1},
		{Options{Reduction: ReductionDPOR, Symmetry: true}, 0},
		{Options{Reduction: ReductionEntry}, 0},
	}
	saves := make([]bool, len(modes))
	failing := 0
	for code := range 25 {
		for _, bad := range []int{2, 3, 5} {
			p := [3]int{code / 5, code % 5, bad}
			m, err := CompileCase(p, laneProgram)
			if err != nil {
				t.Fatal(err)
			}
			reached, _, _ := reach(modelMachine(m))
			want := false
			for s := range reached {
				want = want || m.Check(s) != nil
			}
			if want {
				failing++
			}
			steps := make([]int, len(modes))
			for i, mode := range modes {
				st, err := m.Explore(mode.o)
				if (err != nil) != want {
					t.Errorf("%v, reduction %d, symmetry %v: want failure %v, got %v", p, mode.o.Reduction, mode.o.Symmetry, want, err)
				}
				steps[i] = st.Steps
				saves[i] = saves[i] || !want && steps[i] < steps[mode.over]
			}
		}
	}
	if failing == 0 {
		t.Error("no program fails")
	}
	for i, mode := range modes[1:] {
		if !saves[i+1] {
			t.Errorf("reduction %d, symmetry %v never saves a step", mode.o.Reduction, mode.o.Symmetry)
		}
	}
}
