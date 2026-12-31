package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

type callSite struct {
	pc, caller, depth int
	first, second     int
	clear             bool
}

func TestStackCallersLayout(t *testing.T) {
	checkCallers(t, snapshot_StackCallers_machineSSA(), 2, 3, func(s snapshot_StackCallers_worldSSA) callSite {
		f := s.Actors[0]
		return callSite{int(f.pc), int(f.callers[0]), max(0, int(f.depth)-1), s.Shared.X0, s.Shared.X1, f.depth == 0 && f.callers == ([len(f.callers)]uint8{})}
	})
}

func TestStackZeroFirstLayout(t *testing.T) {
	checkCallers(t, snapshot_StackZeroFirst_machineSSA(), 0, 2, func(s snapshot_StackZeroFirst_worldSSA) callSite {
		f := s.Actors[0]
		return callSite{int(f.pc), int(f.callers[0]), max(0, int(f.depth)-1), s.Shared.X0, s.Shared.X1, f.depth == 0 && f.callers == ([len(f.callers)]uint8{})}
	})
}

func TestStackZeroSecondLayout(t *testing.T) {
	checkCallers(t, snapshot_StackZeroSecond_machineSSA(), 2, 0, func(s snapshot_StackZeroSecond_worldSSA) callSite {
		f := s.Actors[0]
		return callSite{int(f.pc), int(f.callers[0]), max(0, int(f.depth)-1), s.Shared.X0, s.Shared.X1, f.depth == 0 && f.callers == ([len(f.callers)]uint8{})}
	})
}

func checkCallers[S comparable](t *testing.T, m schedtest.Machine[S], first, second int, inspect func(S) callSite) {
	s := m.Initial
	step := func(label string) {
		t.Helper()
		if got, n := m.Offer(s, 0); got != label || n != 1 {
			t.Fatal("wrong pause", label, got, n, s)
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
	}
	step("caller")
	leaf, add, firstPC := -1, -1, inspect(s).caller
	for site, depth := range []int{first, second} {
		pc := inspect(s).caller
		if site == 1 && pc == firstPC {
			t.Fatal("same return destination", s)
		}
		for d := depth; d >= 0; d-- {
			f := inspect(s)
			if f.caller != pc || f.depth != d {
				t.Fatal("lost caller", site, d, f)
			}
			label, shared := "add", &add
			if d == depth {
				label, shared = "leaf", &leaf
			}
			if *shared < 0 {
				*shared = f.pc
			}
			if f.pc != *shared {
				t.Fatal("expected one recursive body", site, label, f)
			}
			if d == 0 {
				// The zero-depth call writes from leaf. All other
				// calls reach their stores from the last add.
				a := m.Access(s, 0)
				if a.Unknown || a.Write == 0 {
					t.Fatal("missing return store", site, label, a)
				}
			}
			step(label)
		}
		if inspect(s).first != 100+first*(first+1)/2 || site == 0 && inspect(s).second != 0 {
			t.Fatal("wrong first destination", site, s)
		}
	}
	if inspect(s).second != 10*(inspect(s).first-100)+second*(second+1)/2 || !inspect(s).clear {
		t.Fatal("wrong second destination or retained caller", s)
	}
	step("done")
}

type tupleSite struct {
	pc, caller, depth int
	done              bool
}

func TestStackTupleCallersLayout(t *testing.T) {
	checkTuple(t, snapshot_StackTupleCallers_machineSSA(), func(s snapshot_StackTupleCallers_worldSSA, id int) tupleSite {
		f := s.Actors[id]
		return tupleSite{int(f.pc), int(f.callers[0]), max(0, int(f.depth)-1), f.Done() && f.depth == 0}
	})
}

func TestStackDiscardTupleLayout(t *testing.T) {
	checkTuple(t, snapshot_StackDiscardTuple_machineSSA(), func(s snapshot_StackDiscardTuple_worldSSA, id int) tupleSite {
		f := s.Actors[id]
		return tupleSite{int(f.pc), int(f.callers[0]), max(0, int(f.depth)-1), f.Done() && f.depth == 0}
	})
}

func checkTuple[S comparable](t *testing.T, m schedtest.Machine[S], inspect func(S, int) tupleSite) {
	step := func(s S, id int) S {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing pause", id, s)
		}
		next := m.Resume(s, schedtest.Choice{Actor: id, Label: label})
		if err := m.Check(next); err != nil {
			t.Fatal(err, id, next)
		}
		return next
	}
	depths := [2]int{2, 1}
	if m.Actors == 2 {
		depths = [2]int{1, 2}
	}
	for id := range m.Actors {
		s := step(m.Initial, id)
		first := inspect(s, id)
		backPC := -1
		for call, n := range depths {
			leaf := inspect(s, id)
			if first.pc != leaf.pc || call == 1 && first.caller == leaf.caller {
				t.Fatal("wrong leaf or destination", first, leaf)
			}
			for depth := n; depth >= 0; depth-- {
				f := inspect(s, id)
				if f.depth != depth || f.caller != leaf.caller {
					t.Fatal("lost caller", call, depth, f)
				}
				if depth < n {
					if backPC < 0 {
						backPC = f.pc
					}
					if backPC != f.pc {
						t.Fatal("expected one recursive return PC", backPC, f)
					}
				}
				next := step(s, id)
				// Move the array on each side of the return. The
				// tuple must still select the same actor's elements.
				if m.Actors == 2 && step(next, 1-id) != step(step(s, 1-id), id) {
					t.Fatal("publication changed a return", id, call, depth, s)
				}
				s = next
			}
		}
		// The first scalar result can still use its reserved field
		// while the actor is parked after the second return.
		if c := inspect(s, id); c.caller != 0 || c.depth != 0 {
			t.Fatal("retained return destination", s)
		}
		if m.Actors == 2 {
			s = step(s, 1-id)
		}
		if done := step(s, id); !inspect(done, id).done {
			t.Fatal("expected completed actor", id, done)
		}
	}
}
