package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Exchange, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 2240 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 405 || got.Steps != 728 || got.Runs != 353) {
			t.Fatal(got)
		}
	}
	// Stable writer IDs model the reader's saved pointer independently
	// of relocation. Compare every prefix, including after replacement.
	type state struct {
		pc, values          [3]int
		saved, current, sum int
	}
	var walk func(worldSSA, state)
	paths := 0
	walk = func(s worldSSA, w state) {
		if s.W1 != w.sum || s.W0[0] != w.values[0] {
			t.Fatal(s, w)
		}
		var owners [3]int
		live := 0
		check := func(p addrSSA, id int) {
			if id == 0 {
				if p != (addrSSA{}) {
					t.Fatal(s, w)
				}
				return
			}
			if p.base != 3 || int(p.off) >= s.W4 || p.off%2 != 0 || s.W3[p.off] != w.values[id] {
				t.Fatal(s, w)
			}
			i := p.off / 2
			if owners[i] == 0 {
				owners[i] = id
				live++
			}
			if owners[i] != id {
				t.Fatal(s, w)
			}
		}
		check(s.W2.addr, w.current)
		if w.pc[0] == 1 {
			check(s.Roots.G0[0].r1, w.saved)
		}
		for i := 1; i < 3; i++ {
			if w.pc[i] == 2 {
				check(s.Roots.G1[i-1].r2.addr, i)
			}
		}
		if live*2 != s.W4 || live == 2 && owners[0] == owners[1] {
			t.Fatal(s, w)
		}
		if w.pc == [3]int{2, 3, 3} {
			paths++
			return
		}
		for i, pc := range w.pc {
			label, n := m.Offer(s, i)
			for v := range n {
				x := w
				x.pc[i]++
				if i == 0 {
					if pc == 0 {
						x.saved = w.current
					} else {
						x.values[w.saved] += 3
						x.sum += x.values[w.current]
					}
				} else if pc == 1 {
					x.current = i
					x.values[i] = v + 1
				} else if pc == 2 {
					x.sum += w.values[i]
				}
				c := st.Choice{Actor: i, Label: label, Variant: v}
				next := m.Resume(s, c)
				walk(next, x)
				if next != m.Resume(s, c) {
					t.Fatal(s, c)
				}
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 2240 {
		t.Fatal(paths)
	}
}
