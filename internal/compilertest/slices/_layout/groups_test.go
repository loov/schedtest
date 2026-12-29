package slices

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestLayoutPush(t *testing.T) {
	m := fixed_Push_machineSSA()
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
	var walk func(fixed_Push_worldSSA, state)
	walk = func(s fixed_Push_worldSSA, w state) {
		if s.W1 != w.sum {
			t.Fatal(s, w)
		}
		seen := [3]fixed_Push_addrSSA{}
		var check func(int, fixed_Push_addrSSA)
		check = func(id int, p fixed_Push_addrSSA) {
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
				check(i+1, fixed_Push_packSSA(s.Roots[i].r1))
			}
		}
		if seen[1].base != 0 && seen[1] == seen[2] {
			t.Fatal(s, w)
		}
		for j := range s.W2 {
			p := fixed_Push_addrSSA{base: 3, off: fixed_Push_wordSSA(j)}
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

func TestLayoutDrop(t *testing.T) {
	m := fixed_Drop_machineSSA()
	checkNativeTraces(t, Drop, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 3 || got.Steps != 3 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	if s.W0 != (fixed_Drop_addrSSA{}) {
		t.Fatal(s)
	}
	for step := range 3 {
		label, _ := m.Offer(s, 0)
		s = m.Resume(s, st.Choice{Label: label})
		if step == 0 {
			if s.W0.base != 3 || s.W3 != 1 || s.W2[0].F1 != s.W0 {
				t.Fatal(s)
			}
		} else if s.W0 != (fixed_Drop_addrSSA{}) || s.W3 != 0 || s.W2[0] != (fixed_Drop_node0SSA{}) || s.W1[0] != (step == 2) {
			t.Fatal(step, s)
		}
	}
}

func TestLayoutExchange(t *testing.T) {
	m := fixed_Exchange_machineSSA()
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
	var walk func(fixed_Exchange_worldSSA, state)
	paths := 0
	walk = func(s fixed_Exchange_worldSSA, w state) {
		if s.W1 != w.sum || s.W0[0] != w.values[0] {
			t.Fatal(s, w)
		}
		var owners [3]int
		live := 0
		check := func(p fixed_Exchange_addrSSA, id int) {
			if id == 0 {
				if p != (fixed_Exchange_addrSSA{}) {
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

func TestLayoutRoles(t *testing.T) {
	m := fixed_Roles_machineSSA()
	checkNativeTraces(t, Roles, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 5040 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 235 || got.Steps != 573 || got.Runs != 344) {
			t.Fatal(got)
		}
	}
	for i, want := range []string{"add[0]", "add[1]", "actor2", "actor2"} {
		label, n := m.Offer(m.Initial, i)
		if label != want || n != 1 {
			t.Fatal(i, label, n)
		}
		s := m.Resume(m.Initial, st.Choice{Actor: i, Label: label})
		label, n = m.Offer(s, i)
		write := uint64(1)
		if i == 2 {
			write = 2
			if label != "pick" || n != 2 {
				t.Fatal(i, label, n)
			}
		} else if label != "commit" || n != 1 {
			t.Fatal(i, label, n)
		}
		if a := m.Mutation.Access(&s, i); a.Unknown || a.Write != write {
			t.Fatal(i, a)
		}
		if a := m.Access(s, i); a.Read != 3 {
			t.Fatal(i, a)
		}
	}
	bad := m.Initial
	bad.W1 = 4
	second := m.Check(bad)
	bad.W0 = 4
	first := m.Check(bad)
	bad.W1 = 0
	if second == nil || first == nil || first == second || first != m.Check(bad) {
		t.Fatal(first, second)
	}
}

func TestLayoutWide(t *testing.T) {
	m := fixed_Wide_machineSSA()
	checkNativeTraces(t, Wide, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 6 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 8 || got.Steps != 12 || got.Runs != 5) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for _, id := range []int{1, 0, 1, 0} {
		label, _ := m.Offer(s, id)
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
	}
	if s.W1 != 9 || s.W0[0] != (fixed_Wide_addrSSA{}) {
		t.Fatal(s)
	}
}

func TestLayoutPop(t *testing.T) {
	m := fixed_Pop_machineSSA()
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
	var walk func(fixed_Pop_worldSSA, state)
	walk = func(s fixed_Pop_worldSSA, w state) {
		if s.W1 != w.out || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		var seen [3]fixed_Pop_addrSSA
		live := 0
		var check func(int, fixed_Pop_addrSSA)
		check = func(id int, p fixed_Pop_addrSSA) {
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
			check(w.saved, fixed_Pop_packSSA(s.Roots.G2[0].r0))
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

func TestLayoutBranches(t *testing.T) {
	m := fixed_Branches_machineSSA()
	checkNativeTraces(t, Branches, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 46 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 24 || got.Steps != 40 || got.Runs != 20) {
			t.Fatal(got)
		}
	}
	s := m.Resume(m.Initial, st.Choice{Label: "choose[0]"})
	if a := m.Mutation.Access(&s, 0); a.Unknown || a.Read != 0 || a.Write != 7 {
		t.Fatal(a)
	}
	no := m.Resume(s, st.Choice{Label: "path"})
	if no.W0 != 0 || no.W1 != 2 || no.W2 != 10 {
		t.Fatal(no)
	}
	yes := m.Resume(s, st.Choice{Label: "path", Variant: 1})
	if a := m.Mutation.Access(&yes, 0); a.Unknown || a.Read != 1 || a.Write != 4 {
		t.Fatal(a)
	}
	done := m.Resume(yes, st.Choice{Label: "read"})
	if done.W0 != 1 || done.W1 != 0 || done.W2 != 11 {
		t.Fatal(done)
	}
}

func TestLayoutFork(t *testing.T) {
	m := fixed_Fork_machineSSA()
	checkNativeTraces(t, Fork, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 3 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 8 || got.Steps != 8 || got.Runs != 3) {
			t.Fatal(got)
		}
	}
	for v, want := range []int{10, 7, 4} {
		s := m.Resume(m.Initial, st.Choice{Label: "owner"})
		s = m.Resume(s, st.Choice{Label: "path", Variant: v})
		if v == 0 {
			if label, n := m.Offer(s, 0); label != "keep" || n != 1 {
				t.Fatal(s)
			}
			s = m.Resume(s, st.Choice{Label: "keep"})
		}
		if label, n := m.Offer(s, 0); label != "write" || n != 1 {
			t.Fatal(s)
		}
		s = m.Resume(s, st.Choice{Label: "write"})
		if s.W1 != want {
			t.Fatal(v, s)
		}
		if v == 0 && (s.W4 != 3 || s.W6 != 0) || v != 0 && (s.W4 != 0 || s.W6 != 2) {
			t.Fatal(v, s)
		}
	}
}
