package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Pop, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 408 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 91 || got.Steps != 170 || got.Runs != 89) {
			t.Fatal(got)
		}
	}
	// An independent list has a permanent identity for each push.
	// Popping a saved head can lose a newer push.
	type state struct {
		pc, value, next          [3]int
		head, saved, result, out int
	}
	paths := 0
	var walk func(worldSSA, state)
	walk = func(s worldSSA, w state) {
		if s.W1 != w.out || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		var seen [3]addrSSA
		live := 0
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
			live++
			check(w.next[id], s.W2[p.off].F1)
		}
		check(w.head, s.W0)
		if w.pc[2] == 1 {
			check(w.saved, packSSA(s.Roots.G2[0].r0))
		}
		if live != s.W3 || live == 2 && seen[1] == seen[2] {
			t.Fatal(s, w)
		}
		if w.pc == [3]int{2, 2, 3} {
			paths++
			return
		}
		for i, pc := range w.pc {
			label, n := m.Offer(s, i)
			if i == 2 && pc < 3 && label != []string{"pop", "unlink", "report"}[pc] {
				t.Fatal(label, s, w)
			}
			for v := range n {
				x := w
				x.pc[i]++
				if i < 2 {
					if pc == 1 {
						x.next[i+1] = w.head
						x.value[i+1] = v + 1
						x.head = i + 1
					}
				} else {
					switch pc {
					case 0:
						x.saved = w.head
						if w.head == 0 {
							x.pc[2] = 2
						}
					case 1:
						x.result = w.value[w.saved]
						x.head = w.next[w.saved]
					case 2:
						x.out = w.result
					}
				}
				walk(m.Resume(s, st.Choice{Actor: i, Label: label, Variant: v}), x)
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 408 {
		t.Fatal(paths)
	}
}
