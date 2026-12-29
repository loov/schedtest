package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if !opts.Exhaustive && !opts.Verify && (got.States != 83 || got.Steps != 132 || got.Runs != 57) {
			t.Fatal(got, err)
		}
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got, err)
		}
	}
	// Model allocation identity by actor, independently of physical
	// offsets and execution order. Slot zero is the setup allocation.
	type state struct {
		pc            [2]int
		length, value [3]int
		current       int
	}
	paths := 0
	var walk func(worldSSA, state)
	walk = func(s worldSSA, w state) {
		h := s.W1
		if h.addr != s.W2 || int(h.n) != w.length[w.current] {
			t.Fatal(s, w)
		}
		if w.current != 0 && (h.addr.base != 3 || h.limit != 3 || s.W3[h.addr.off] != w.value[w.current]) {
			t.Fatal(s, w)
		}
		if w.pc == [2]int{4, 4} {
			paths++
			return
		}
		for i, pc := range w.pc {
			if pc == 4 {
				continue
			}
			label, n := m.Offer(s, i)
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.length[i+1], x.value[i+1] = v+1, v+1
				case 2:
					x.current = i + 1
				case 3:
					x.value[x.current] += w.value[i+1]
				}
				walk(m.Resume(s, st.Choice{Actor: i, Label: label, Variant: v}), x)
			}
		}
	}
	walk(m.Initial, state{length: [3]int{1}})
	if paths != 280 {
		t.Fatal(paths)
	}
}
