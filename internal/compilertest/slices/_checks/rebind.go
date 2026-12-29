package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 75 || got.Steps != 112 || got.Runs != 47 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		got, err := m.Explore(st.Options{Reduction: reduce, Verify: true})
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	}
	// Zero denotes the left array. The new view and pointer always
	// agree at an explicit step. Each saved pointer keeps its old target.
	type state struct {
		pc, old [2]int
		values  [3]int
		current int
	}
	paths := 0
	var walk func(worldSSA, state)
	walk = func(s worldSSA, want state) {
		if s.W0 != [2]int{want.values[0]} || s.W1 != [4]int{0, want.values[1], want.values[2]} {
			t.Fatal(s, want)
		}
		base := wordSSA(0)
		if want.current != 0 {
			base = 1
		}
		p := addrSSA{base, wordSSA(want.current)}
		if s.W2 != (sliceSSA{p, 1, 2}) || s.W3 != p || m.Check(s) != nil {
			t.Fatal(s, want)
		}
		if want.pc == [2]int{3, 3} {
			paths++
			return
		}
		for i, pc := range want.pc {
			if pc == 3 {
				continue
			}
			label, n := m.Offer(s, i)
			acc := m.Mutation.Access(&s, i)
			if acc.Unknown || acc.Read != []uint64{4, 4, 15}[pc] || acc.Write != []uint64{0, 12, 3}[pc] || m.Access(s, i).Read != 15 {
				t.Fatal(pc, acc, m.Access(s, i))
			}
			for v := range n {
				x := want
				x.pc[i]++
				switch pc {
				case 0:
					x.old[i] = x.current
				case 1:
					x.current = v + 1
				case 2:
					x.values[x.old[i]]++
					x.values[x.current] += 6
				}
				walk(m.Resume(s, st.Choice{Actor: i, Label: label, Variant: v}), x)
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 80 {
		t.Fatal(paths)
	}
}
