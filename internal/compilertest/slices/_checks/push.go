package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Push, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 151 || got.Steps != 200 || got.Runs != 73) {
			t.Fatal(got)
		}
	}
	// Simulate the list with immutable writer IDs. Every node has
	// at most one predecessor and a writer can only publish once.
	type state struct {
		pc          [2]int
		value, next [3]int
		head, sum   int
	}
	var walk func(worldSSA, state)
	walk = func(s worldSSA, w state) {
		if s.W1 != w.sum {
			t.Fatal(s, w)
		}
		seen := [3]addrSSA{}
		var check func(int, addrSSA)
		check = func(id int, p addrSSA) {
			if id == 0 || seen[id].base != 0 {
				if p != seen[id] {
					t.Fatal(s, w)
				}
				return
			}
			if p.base != 3 || int(p.off) >= s.W3 || s.W2[p.off].F0 != w.value[id] {
				t.Fatal(s, w)
			}
			seen[id] = p
			check(w.next[id], s.W2[p.off].F1)
		}
		check(w.head, s.W0)
		for i, pc := range w.pc {
			if pc == 2 || pc == 3 {
				check(i+1, packSSA(s.Roots[i].r1))
			}
		}
		if seen[1].base != 0 && seen[1] == seen[2] {
			t.Fatal(s, w)
		}
		for j := range s.W2 {
			p := addrSSA{base: 3, off: wordSSA(j)}
			if (seen[1] == p || seen[2] == p) != (j < s.W3) {
				t.Fatal(s, w)
			}
		}
		for i, pc := range w.pc {
			label, n := m.Offer(s, i)
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.value[i+1] = v + 1
					x.next[i+1] = w.head
				case 2:
					x.head = i + 1
				case 3:
					x.value[w.head] += 3
					x.sum += x.value[i+1]
				}
				walk(m.Resume(s, st.Choice{Actor: i, Label: label, Variant: v}), x)
			}
		}
	}
	walk(m.Initial, state{})
}
