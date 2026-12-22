package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type closureLock struct{ mu sync.Mutex }

func (l *closureLock) Lock() { func() { l.mu.Lock() }() }

// TestGroupPrivateObject checks that the order in which the members of a group
// reach an object of their own costs no states. The first kind allocates none.
func TestGroupPrivateObject(t *testing.T) {
	t.Parallel()
	for _, n := range []int{2, 3} {
		type input struct {
			kind string
			bad  bool
			n    int
		}
		states := map[string]int{}
		for _, in := range []input{{"none", false, n}, {"closure", false, n}, {"cell", false, n}, {"none", true, n}, {"closure", true, n}, {"cell", true, n}} {
			m, err := schedtest.CompileCase(in, func(s *schedtest.Scenario, in input) {
				var lock closureLock
				total := 0
				s.Group("worker", in.n, func(*schedtest.Actor) {
					// The cell holds what tells the members apart.
					first := total
					var cell *int
					if in.kind == "cell" {
						cell = new(int)
						*cell = first
					}
					for range 2 {
						if in.kind == "closure" {
							lock.Lock()
						} else {
							lock.mu.Lock()
						}
						total++
						if in.bad && total == 2*in.n && first == 1 && (cell == nil || *cell == 1) {
							panic("found")
						}
						lock.mu.Unlock()
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			if in.bad {
				if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil {
					t.Errorf("%d members, %s: the failure is missing", n, in.kind)
				}
				continue
			}
			states[in.kind] = m.Search(t, schedtest.Options{Symmetry: true, Verify: true}).States
		}
		if states["closure"] != states["none"] || states["cell"] != states["none"] {
			t.Errorf("%d members: %v", n, states)
		}
	}
}
