package slices

import (
	"fmt"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 75 || got.Steps != 120 || got.Runs != 53 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		if got, err := m.Explore(st.Options{Reduction: reduce, Verify: true}); err != nil || !got.Complete {
			t.Fatal(reduce, got, err)
		}
	}
	// Compute every prefix independently, including interleavings where
	// another actor overwrites an appended element before its owner reads it.
	type actor struct {
		pc, spare int
		private   [2]int
	}
	type state struct {
		cells  [3]int
		actors [2]actor
	}
	var walk func(worldSSA, state)
	paths := 0
	walk = func(s worldSSA, want state) {
		if s.W0 != want.cells {
			t.Fatal(s.W0, want)
		}
		done := true
		for i, a := range want.actors {
			label, n := m.Offer(s, i)
			if a.pc == 4 {
				if n != 0 {
					t.Fatal("actor should have stopped")
				}
				continue
			}
			done = false
			if label != []string{fmt.Sprintf("writer[%d]", i), "capacity", "grow", "write"}[a.pc] || n != []int{1, 2, 1, 1}[a.pc] {
				t.Fatal(i, a, label, n)
			}
			if m.Access(s, i).Read&1 == 0 {
				t.Fatal("missing invariant read", i, a)
			}
			access := m.Mutation.Access(&s, i)
			if access.Unknown || access.Write != []uint64{0, 0, 1, 1}[a.pc] {
				t.Fatal(i, a, access)
			}
			for variant := range n {
				c := st.Choice{Actor: i, Label: label, Variant: variant}
				x := want
				u := &x.actors[i]
				u.pc++
				switch a.pc {
				case 1:
					u.spare = variant
				case 2:
					if a.spare == 0 {
						u.private = [2]int{x.cells[1], x.cells[1] + 1}
					} else {
						x.cells[2] = x.cells[1] + 1
					}
				case 3:
					if a.spare == 0 {
						x.cells[1] += a.private[0] + a.private[1]
					} else {
						x.cells[1] = 2 * (x.cells[1] + x.cells[2])
					}
					x.cells[0] += 2
				}
				next := m.Resume(s, c)
				walk(next, x)
				if m.Resume(s, c) != next {
					t.Fatal("restored frame changed", s, c)
				}
			}
		}
		if done {
			paths++
		}
	}
	walk(m.Initial, state{})
	if paths != 280 {
		t.Fatal(paths)
	}
}
