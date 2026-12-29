package slices

import (
	"fmt"
	"testing"

	st "github.com/loov/schedtest"
)

func TestLayoutGrow(t *testing.T) {
	m := fixed_Grow_machineSSA()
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
	var walk func(fixed_Grow_worldSSA, state)
	paths := 0
	walk = func(s fixed_Grow_worldSSA, want state) {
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

func TestLayoutOverlap(t *testing.T) {
	m := fixed_Overlap_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	for _, v := range []int{1, 0, 1} {
		s := m.Initial
		for _, label := range []string{"owner", "length", "fill", "read"} {
			c := st.Choice{Label: label}
			if label == "length" {
				c.Variant = v
			}
			s = m.Resume(s, c)
		}
		// The model doubles the old capacity on growth.
		want := [8]int{4, 4, 9, 4, 6, 2, 4, 9}
		if v == 1 {
			want[2], want[3] = 0, 6
		}
		if s.W0 != want {
			t.Fatal(v, s.W0, want)
		}
	}
}

func TestLayoutDirect(t *testing.T) {
	m := fixed_Direct_machineSSA()
	if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete || got.Runs != 2 {
		t.Fatal(got, err)
	}
	for i := range 2 {
		s := m.Resume(m.Initial, st.Choice{Label: "user"})
		s = m.Resume(s, st.Choice{Label: "element", Variant: i})
		s = m.Resume(s, st.Choice{Label: "update"})
		want := [3]int{5}
		want[1+i] = 5
		if s.W0 != want {
			t.Fatal(s.W0, want)
		}
	}
}

func TestLayoutOffset(t *testing.T) {
	m := fixed_Offset_machineSSA()
	s := m.Initial
	for _, label := range []string{"user", "extend", "write"} {
		s = m.Resume(s, st.Choice{Label: label})
	}
	if s.W0[256] != 17 || s.W0[0] != 7 {
		t.Fatal(s.W0)
	}
	if _, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil {
		t.Fatal(err)
	}
}

func TestLayoutCapture(t *testing.T) {
	m := fixed_Capture_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 74 || got.Steps != 120 || got.Runs != 53 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		if got, err := m.Explore(st.Options{Reduction: reduce, Verify: true}); err != nil || !got.Complete {
			t.Fatal(reduce, got, err)
		}
	}
	for _, spare := range []int{0, 1, 0} {
		s := m.Initial
		for i := range 2 {
			for step := range 4 {
				label, n := m.Offer(s, i)
				c := st.Choice{Actor: i, Label: label}
				if n == 2 {
					c.Variant = spare
				}
				a := m.Access(s, i)
				if a.Read&2 == 0 || a.Write != []uint64{0, 0, 3, 1}[step] {
					t.Fatal(i, step, a)
				}
				s = m.Resume(s, c)
			}
		}
		if s.W0 != [4]int{3, 3, 2 * spare, 0} || s.W1[spare] != 2 {
			t.Fatal(spare, s)
		}
	}
}

func TestLayoutObserve(t *testing.T) {
	m := fixed_Observe_machineSSA()
	if got, err := m.Explore(st.Options{Verify: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Initial
	for i := range 2 {
		label, _ := m.Offer(s, i)
		s = m.Resume(s, st.Choice{Actor: i, Label: label})
		if s.W0[256] != i+1 || m.Check(s) != nil {
			t.Fatal(s)
		}
	}
	s.W0[256]++
	if m.Check(s) == nil {
		t.Fatal("invariant missed the third write")
	}
}

func TestLayoutIdentity(t *testing.T) {
	m := fixed_Identity_machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 5 || got.Steps != 5 || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	start := m.Resume(m.Initial, st.Choice{Label: "owner"})
	var saved [2]fixed_Identity_worldSSA
	for n := range saved {
		saved[n] = m.Resume(start, st.Choice{Label: "capacity", Variant: n})
	}
	if saved[0] == saved[1] {
		t.Fatal("merged distinct alias relationships")
	}
	for _, n := range []int{1, 0, 1} {
		s := m.Resume(saved[n], st.Choice{Label: "compare"})
		if s.W0 != (n == 1) || s.W1 != 7*n {
			t.Fatal(n, s)
		}
	}
}

func TestLayoutRebind(t *testing.T) {
	m := fixed_Rebind_machineSSA()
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
	var walk func(fixed_Rebind_worldSSA, state)
	walk = func(s fixed_Rebind_worldSSA, want state) {
		if s.W0 != [2]int{want.values[0]} || s.W1 != [4]int{0, want.values[1], want.values[2]} {
			t.Fatal(s, want)
		}
		base := fixed_Rebind_wordSSA(0)
		if want.current != 0 {
			base = 1
		}
		p := fixed_Rebind_addrSSA{base, fixed_Rebind_wordSSA(want.current)}
		if s.W2 != (fixed_Rebind_sliceSSA{p, 1, 2}) || s.W3 != p || m.Check(s) != nil {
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

func TestLayoutReassign(t *testing.T) {
	m := fixed_Reassign_machineSSA()
	if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Resume(m.Initial, st.Choice{Label: "writer"})
	if s.W0 != [2]int{1} || s.W1 != (fixed_Reassign_sliceSSA{fixed_Reassign_addrSSA{0, 0}, 1, 2}) || s.W3 != 0 {
		t.Fatal(s)
	}
}

func TestLayoutPublish(t *testing.T) {
	m := fixed_Publish_machineSSA()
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
	var walk func(fixed_Publish_worldSSA, state)
	paths := 0
	walk = func(s fixed_Publish_worldSSA, w state) {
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

func TestLayoutReplace(t *testing.T) {
	m := fixed_Replace_machineSSA()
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
	var walk func(fixed_Replace_worldSSA, state)
	walk = func(s fixed_Replace_worldSSA, w state) {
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
