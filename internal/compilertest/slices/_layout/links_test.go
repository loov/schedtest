package slices

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestLayoutBoundary(t *testing.T) {
	m := fixed_Boundary_machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}, {Exhaustive: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 6 {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	for _, id := range []int{0, 1, 1, 0} {
		label, _ := m.Offer(s, id)
		s = m.Resume(s, st.Choice{Label: label, Actor: id})
	}
	if s.W1 != 8 || s.W2.limit != 2 || s.W3[s.W2.addr.off] != 2 {
		t.Fatal(s)
	}
}

func TestLayoutChain(t *testing.T) {
	m := fixed_Chain_machineSSA()
	if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Initial
	for _, label := range []string{"writer", "again", "observe"} {
		s = m.Resume(s, st.Choice{Label: label})
	}
	if s.W1 != 437 || s.W2.addr.base == s.W3.addr.base || s.W3.addr.off != 1 {
		t.Fatal(s)
	}
}

func TestLayoutLinks(t *testing.T) {
	m := fixed_Links_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 94 || got.Steps != 148 || got.Runs != 61) {
			t.Fatal(got)
		}
	}
	// Give each allocation the identity of its writer. This calculation
	// never moves values and does not depend on the collector's ordering.
	type state struct {
		pc, choice, saved [2]int
		values            [3]int
		links             [2]int
		sum               int
	}
	paths := 0
	var walk func(fixed_Links_worldSSA, state)
	walk = func(s fixed_Links_worldSSA, w state) {
		if s.W1 != w.sum || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		for i, owner := range w.links {
			p := s.W0[i]
			if owner == 0 {
				if p != (fixed_Links_addrSSA{}) {
					t.Fatal(s, w)
				}
			} else if p.base != 3 || s.W2[p.off] != w.values[owner] {
				t.Fatal(s, w)
			}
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
			if n != 1 && pc != 1 || pc == 1 && n != 2 {
				t.Fatal(s, i, n)
			}
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.values[i+1] = v + 1
					x.choice[i] = v
					x.links[v] = i + 1
				case 2:
					x.saved[i] = w.links[w.choice[i]]
				case 3:
					x.values[w.saved[i]] += 3
					x.sum += x.values[w.links[w.choice[i]]]
				}
				c := st.Choice{Actor: i, Label: label, Variant: v}
				next := m.Resume(s, c)
				walk(next, x)
				if next != m.Resume(s, c) {
					t.Fatal("unstable replay", c, s)
				}
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 280 {
		t.Fatal(paths)
	}
}

func TestLayoutRelay(t *testing.T) {
	m := fixed_Relay_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 89 || got.Steps != 144 || got.Runs != 61) {
			t.Fatal(got)
		}
	}
	// Give each allocation the identity of its writer. This calculation
	// never moves values and does not depend on the collector's ordering.
	type state struct {
		pc, choice, saved [2]int
		values            [3]int
		links             [2]int
		sum               int
	}
	paths := 0
	var walk func(fixed_Relay_worldSSA, state)
	walk = func(s fixed_Relay_worldSSA, w state) {
		if s.W1 != w.sum || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		if owner := w.links[0]; owner != 0 {
			if s.W2.addr.base != 3 || s.W2.n != 2 {
				t.Fatal(s, w)
			}
			p, q := s.W3[s.W2.addr.off], s.W3[s.W2.addr.off+1]
			if p != q || p.base != 6 || s.W5[p.off] != w.values[owner] {
				t.Fatal(s, w)
			}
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
			if n != 1 && pc != 1 || pc == 1 && n != 2 {
				t.Fatal(s, i, n)
			}
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.values[i+1] = v + 1
					x.links[0] = i + 1
				case 2:
					x.saved[i] = w.links[0]
				case 3:
					x.values[w.saved[i]]++
					x.sum += x.values[w.links[0]]
				}
				c := st.Choice{Actor: i, Label: label, Variant: v}
				next := m.Resume(s, c)
				walk(next, x)
				if next != m.Resume(s, c) {
					t.Fatal("unstable replay", c, s)
				}
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 280 {
		t.Fatal(paths)
	}
}

func TestLayoutDeep(t *testing.T) {
	m := fixed_Deep_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 4 || got.Steps != 4 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for _, label := range []string{"owner", "keep", "load", "clear"} {
		s = m.Resume(s, st.Choice{Label: label})
		switch label {
		case "owner":
			if s.W0[0] != s.W0[1] || s.W3 == 0 || s.W5 == 0 || s.W4[0] != 7 {
				t.Fatal(s)
			}
		case "keep":
			if s.W0[0] != (fixed_Deep_addrSSA{}) || s.W0[1].base == 0 || s.W4[0] != 11 {
				t.Fatal(s)
			}
		default:
			if s.W1 != 11 || s.W3 != 0 || s.W5 != 0 || s.W4 != [2]int{} || s.W2 != [2]fixed_Deep_addrSSA{} {
				t.Fatal(s)
			}
		}
	}
}

func TestLayoutSetup(t *testing.T) {
	m := fixed_Setup_machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	if s.W2 != [3]fixed_Setup_addrSSA{{1, 0}, {2, 1}, {}} {
		t.Fatal(s)
	}
	s = m.Resume(s, st.Choice{Label: "writer"})
	if s.W2[0] != s.W2[2] {
		t.Fatal(s)
	}
	s = m.Resume(s, st.Choice{Label: "write"})
	if s.W0 != 2 || s.W1[1] != 3 || s.W2[0] != (fixed_Setup_addrSSA{}) || !s.W3[0] {
		t.Fatal(s)
	}
	s.W1[1]++
	if m.Check(s) == nil {
		t.Fatal("invariant missed indirect write")
	}
}

func TestLayoutBulk(t *testing.T) {
	m := fixed_Bulk_machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	for _, label := range []string{"owner", "extend", "alias", "empty"} {
		s = m.Resume(s, st.Choice{Label: label})
		switch label {
		case "owner", "extend":
			if s.W4[0] != 9 || s.W5 == 0 {
				t.Fatal(s)
			}
		default:
			if s.W4 != [2]int{} || s.W5 != 0 {
				t.Fatal("unreachable scalar survived", s)
			}
		}
	}
	if s.W2 != 24 {
		t.Fatal(s)
	}
}

func TestLayoutRecursive(t *testing.T) {
	m := fixed_Recursive_machineSSA()
	checkNativeTraces(t, Recursive, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 94 || got.Steps != 148 || got.Runs != 61) {
			t.Fatal(got)
		}
	}
	// Give each allocation the identity of its writer. This calculation
	// never moves values and does not depend on the collector's ordering.
	type state struct {
		pc, choice, saved [2]int
		values            [3]int
		links             [2]int
		sum               int
	}
	paths := 0
	var walk func(fixed_Recursive_worldSSA, state)
	walk = func(s fixed_Recursive_worldSSA, w state) {
		if s.W1 != w.sum || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		// Check the identity of every live allocation, even if a
		// suspended writer is the sole remaining owner.
		var seen [3]bool
		var offsets [3]fixed_Recursive_wordSSA
		live := 0
		check := func(owner int, p fixed_Recursive_addrSSA) {
			if owner == 0 {
				if p != (fixed_Recursive_addrSSA{}) {
					t.Fatal(s, w)
				}
				return
			}
			if p.base != 3 || int(p.off) >= s.W3 {
				t.Fatal(s, w)
			}
			v := s.W2[p.off]
			if v.F0 != w.values[owner] || v.F1 != p || v.F2 != (fixed_Recursive_addrSSA{}) {
				t.Fatal(s, w)
			}
			if seen[owner] && offsets[owner] != p.off {
				t.Fatal(s, w)
			}
			if !seen[owner] {
				live++
				seen[owner] = true
				offsets[owner] = p.off
			}
		}
		for i, owner := range w.links {
			check(owner, s.W0[i])
			if w.pc[i] == 3 {
				check(w.saved[i], fixed_Recursive_packSSA(s.Roots[i].r8))
			}
		}
		if live != s.W3 || live == 2 && offsets[1] == offsets[2] {
			t.Fatal(s, w)
		}
		for i := live; i < 2; i++ {
			if s.W2[i] != (fixed_Recursive_node0SSA{}) {
				t.Fatal(s, w)
			}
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
			if n != 1 && pc != 1 || pc == 1 && n != 2 {
				t.Fatal(s, i, n)
			}
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.values[i+1] = v + 1
					x.choice[i] = v
					x.links[v] = i + 1
				case 2:
					x.saved[i] = w.links[w.choice[i]]
				case 3:
					x.values[w.saved[i]] += 3
					x.sum += x.values[w.links[w.choice[i]]]
				}
				c := st.Choice{Actor: i, Label: label, Variant: v}
				next := m.Resume(s, c)
				walk(next, x)
				if next != m.Resume(s, c) {
					t.Fatal("unstable replay", c, s)
				}
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 280 {
		t.Fatal(paths)
	}
}

func TestLayoutDiamond(t *testing.T) {
	m := fixed_Diamond_machineSSA()
	checkNativeTraces(t, Diamond, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 4 || got.Steps != 4 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for step := range 4 {
		label, _ := m.Offer(s, 0)
		s = m.Resume(s, st.Choice{Label: label})
		if step < 2 {
			left, right, child := s.W3[0], s.W5[0], s.W7[0]
			if s.W4 != 1 || s.W6 != 1 || s.W8 != 1 || left.F1.base != 6 || right.F1.base != 4 || left.F2.base != 8 || left.F2 != right.F2 || child.F0 != 7 {
				t.Fatal(step, s)
			}
			if step == 0 && (s.W2.addr.base != 9 || s.W9[0].base != 4) || step == 1 && s.W9[0] != (fixed_Diamond_addrSSA{}) {
				t.Fatal(step, s)
			}
		} else if s.W1 != 11 || s.W4 != 0 || s.W6 != 0 || s.W8 != 0 || s.W3[0] != (fixed_Diamond_node0SSA{}) || s.W5[0] != (fixed_Diamond_node0SSA{}) || s.W7[0] != (fixed_Diamond_node0SSA{}) {
			t.Fatal(step, s)
		}
	}
}

func TestLayoutMutual(t *testing.T) {
	m := fixed_Mutual_machineSSA()
	checkNativeTraces(t, Mutual, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 20 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 15 || got.Steps != 24 || got.Runs != 10) {
			t.Fatal(got)
		}
	}
	// Either writer can allocate first. Whichever finishes first
	// must leave exactly one other pair of nodes at offset zero.
	var walk func(fixed_Mutual_worldSSA)
	walk = func(s fixed_Mutual_worldSSA) {
		live := 0
		for i, f := range s.Actors {
			if f.PC != 1 {
				continue
			}
			p := s.Roots[i].r0
			if int(p.off) != live || p.base != 0 || s.W0[live].F0 != (fixed_Mutual_addrSSA{base: 3, off: p.off}) || s.W2[live].F0 != 7 || s.W2[live].F1 != (fixed_Mutual_addrSSA{base: 1, off: p.off}) {
				t.Fatal(s)
			}
			live++
		}
		if s.W1 != live || s.W3 != live {
			t.Fatal(s)
		}
		for j := live; j < 2; j++ {
			if s.W0[j] != (fixed_Mutual_node0SSA{}) || s.W2[j] != (fixed_Mutual_node1SSA{}) {
				t.Fatal(s)
			}
		}
		for i := range s.Actors {
			if label, n := m.Offer(s, i); n != 0 {
				walk(m.Resume(s, st.Choice{Actor: i, Label: label}))
			}
		}
	}
	walk(m.Initial)
}
