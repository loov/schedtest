package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestStackRootsLayout(t *testing.T) {
	checkRootStack(t, snapshot_StackRoots_machineSSA(), [3][2]int{{1, 7}, {1, 8}, {1, 10}}, func(s snapshot_StackRoots_worldSSA, id int) [2]int { return s.Actors[id].local0 }, func(s snapshot_StackRoots_worldSSA) [2]int { return s.Shared.X2 })
}
func TestStackSwapRootsLayout(t *testing.T) {
	checkRootStack(t, snapshot_StackSwapRoots_machineSSA(), [3][2]int{{1, 7}, {2, 9}, {6, 11}}, func(s snapshot_StackSwapRoots_worldSSA, id int) [2]int { return s.Actors[id].local0 }, func(s snapshot_StackSwapRoots_worldSSA) [2]int { return s.Shared.X2 })
}

// Each active writer owns its array until it returns. Only the last
// published result survives. Check both ownership and replay at every step.
func checkRootStack[S comparable](t *testing.T, m schedtest.Machine[S], values [3][2]int, local func(S, int) [2]int, result func(S) [2]int) {
	paths := 0
	var walk func(S, [2]int, int)
	walk = func(s S, steps [2]int, published int) {

		var shared [2]int
		for id, step := range steps {
			var want [2]int
			if step > 0 {
				want = values[min(step, 3)-1]
				want[1] += id
				if step == 4 {
					if id == published {
						shared = want
					}
					want = [2]int{}
				}
			}
			if got := local(s, id); got != want {
				t.Fatal("writer", id, steps, got, want)
			}
		}
		if got := result(s); got != shared {
			t.Fatal("published", steps, got, shared)
		}
		if steps == [2]int{4, 4} {
			paths++
			return
		}
		for id, step := range steps {
			if step == 4 {
				continue
			}
			label, n := m.Offer(s, id)
			if n != 1 {
				t.Fatal("missing step", id, steps, s)
			}
			c := schedtest.Choice{Actor: id, Label: label}
			next := m.Resume(s, c)
			after, owner := steps, published
			after[id]++
			if step == 0 {
				owner = id
			}
			walk(next, after, owner)
			if m.Resume(s, c) != next {
				t.Fatal("replay changed after exploring another order", steps, c)
			}
		}
	}
	walk(m.Initial, [2]int{}, -1)
	if paths != 70 {
		t.Fatal(paths)
	}
}
