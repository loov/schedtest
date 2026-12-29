package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if !opts.Exhaustive && !opts.Verify && (got.States != 63 || got.Steps != 84 || got.Runs != 33) {
			t.Fatal(got, err)
		}
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 80 {
			t.Fatal(got, err)
		}
	}
	// Keep every version of the buffer in the oracle. The first
	// writer may update an old allocation after the second growth.
	type state struct {
		pc, version, delta [2]int
		data               [3][3]int
		current, sum       int
	}
	var walk func(worldSSA, state)
	paths := 0
	walk = func(s worldSSA, w state) {
		h := s.W2
		if s.W1 != w.sum || int(h.n) != w.current+1 || int(h.limit) != 1<<w.current {
			t.Fatal(s, w)
		}
		if w.current > 0 {
			if h.addr.base != 3 || [3]int(s.W3[h.addr.off:h.addr.off+3]) != w.data[w.current] {
				t.Fatal(s, w)
			}
		}
		if w.pc == [2]int{3, 3} {
			paths++
			return
		}
		for i, pc := range w.pc {
			if pc == 3 {
				continue
			}
			label, n := m.Offer(s, i)
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.current++
					x.delta[i] = v + 1
					x.version[i] = x.current
					x.data[x.current] = w.data[w.current]
					x.data[x.current][x.current] = v + 1
				case 2:
					x.data[x.version[i]][0] += x.delta[i]
					x.sum += x.data[x.current][0]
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
