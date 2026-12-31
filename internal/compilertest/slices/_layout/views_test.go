package slices

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

func TestLayoutGrow(t *testing.T) {
	m := snapshot_Grow_machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 75 || got.Steps != 120 || got.Runs != 53 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		if got, err := m.Explore(schedtest.Options{Reduction: reduce, Verify: true}); err != nil || !got.Complete {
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
	var walk func(snapshot_Grow_worldSSA, state)
	paths := 0
	walk = func(s snapshot_Grow_worldSSA, want state) {
		if s.Shared.X0 != want.cells {
			t.Fatal(s.Shared.X0, want)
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
				c := schedtest.Choice{Actor: i, Label: label, Variant: variant}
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
	m := snapshot_Overlap_machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	for _, v := range []int{1, 0, 1} {
		s := m.Initial
		for _, label := range []string{"owner", "length", "fill", "read"} {
			c := schedtest.Choice{Label: label}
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
		if s.Shared.X0 != want {
			t.Fatal(v, s.Shared.X0, want)
		}
	}
}

func TestLayoutDirect(t *testing.T) {
	m := snapshot_Direct_machineSSA()
	if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true}); err != nil || !got.Complete || got.Runs != 2 {
		t.Fatal(got, err)
	}
	for i := range 2 {
		s := m.Resume(m.Initial, schedtest.Choice{Label: "user"})
		s = m.Resume(s, schedtest.Choice{Label: "element", Variant: i})
		s = m.Resume(s, schedtest.Choice{Label: "update"})
		want := [3]int{5}
		want[1+i] = 5
		if s.Shared.X0 != want {
			t.Fatal(s.Shared.X0, want)
		}
	}
}

func TestLayoutOffset(t *testing.T) {
	m := snapshot_Offset_machineSSA()
	s := m.Initial
	for _, label := range []string{"user", "extend", "write"} {
		s = m.Resume(s, schedtest.Choice{Label: label})
	}
	if s.Shared.X0[1] != 17 || s.Shared.X0[0] != 7 {
		t.Fatal(s.Shared.X0)
	}
	if _, err := m.Explore(schedtest.Options{Compact: true, Audit: true}); err != nil {
		t.Fatal(err)
	}
}

func TestLayoutCapture(t *testing.T) {
	m := snapshot_Capture_machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 74 || got.Steps != 120 || got.Runs != 53 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		if got, err := m.Explore(schedtest.Options{Reduction: reduce, Verify: true}); err != nil || !got.Complete {
			t.Fatal(reduce, got, err)
		}
	}
	for _, spare := range []int{0, 1, 0} {
		s := m.Initial
		for i := range 2 {
			for step := range 4 {
				label, n := m.Offer(s, i)
				c := schedtest.Choice{Actor: i, Label: label}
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
		if s.Shared.X0 != [4]int{3, 3, 2 * spare, 0} || s.Shared.X1[spare] != 2 {
			t.Fatal(spare, s)
		}
	}
}

func TestLayoutObserve(t *testing.T) {
	m := snapshot_Observe_machineSSA()
	if got, err := m.Explore(schedtest.Options{Verify: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Initial
	for i := range 2 {
		label, _ := m.Offer(s, i)
		s = m.Resume(s, schedtest.Choice{Actor: i, Label: label})
		if s.Shared.X0[1] != i+1 || m.Check(s) != nil {
			t.Fatal(s)
		}
	}
	s.Shared.X0[1]++
	if m.Check(s) == nil {
		t.Fatal("invariant missed the third write")
	}
}

func TestLayoutIdentity(t *testing.T) {
	m := snapshot_Identity_machineSSA()
	for _, opts := range []schedtest.Options{{Verify: true}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 5 || got.Steps != 5 || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	start := m.Resume(m.Initial, schedtest.Choice{Label: "owner"})
	var saved [2]snapshot_Identity_worldSSA
	for n := range saved {
		saved[n] = m.Resume(start, schedtest.Choice{Label: "capacity", Variant: n})
	}
	if saved[0] == saved[1] {
		t.Fatal("merged distinct alias relationships")
	}
	for _, n := range []int{1, 0, 1} {
		s := m.Resume(saved[n], schedtest.Choice{Label: "compare"})
		if s.Shared.X0 != (n == 1) || s.Shared.X1 != 7*n {
			t.Fatal(n, s)
		}
	}
}
