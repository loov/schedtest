package atomics

import (
	"testing"

	st "github.com/loov/schedtest"
)

// Both actors read the old count before attempting a compare-and-swap.
// Only a successful writer gets a final store to the flag.
type referenceState struct {
	total int32
	flag  bool
	pc    [2]int
	old   [2]int32
}

func referenceMachine() st.Machine[referenceState] {
	const (
		start = iota
		load
		swap
		store
		done
	)
	return st.Machine[referenceState]{
		Actors: 2, Initial: referenceState{total: 10},
		Offer: func(s referenceState, i int) (string, int) {
			if s.pc[i] == done {
				return "", 0
			}
			return [...]string{"try", "load", "swap", "store"}[s.pc[i]], 1
		},
		Resume: func(s referenceState, c st.Choice) referenceState {
			i := c.Actor
			switch s.pc[i] {
			case start:
				s.pc[i] = load
			case load:
				s.old[i] = s.total
				s.pc[i] = swap
			case swap:
				s.pc[i] = done
				if s.old[i] == s.total {
					s.total++
					s.pc[i] = store
				}
				s.old[i] = 0
			case store:
				s.flag = true
				s.pc[i] = done
			}
			return s
		},
		Check: func(s referenceState) error {
			if s.flag && s.total < 11 {
				return st.Violation("flag before count")
			}
			return nil
		},
		Terminal: func(s referenceState) error {
			for i, pc := range s.pc {
				if pc != done {
					return st.Deadlock(i)
				}
			}
			return nil
		},
	}
}

func checkCompiled(t *testing.T) {
	p, f := referenceMachine(), machineSSA()
	if p.Actors != f.Actors {
		t.Fatal(p.Actors, f.Actors)
	}
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		a, err := p.Explore(st.Options{Symmetry: opts.Symmetry})
		if err != nil || !a.Complete {
			t.Fatal(opts, a, err)
		}
		b, err := f.Explore(opts)
		if err != nil || !b.Complete || a.States != b.States || a.Steps != b.Steps || a.Runs != b.Runs {
			t.Fatal(opts, a, b, err)
		}
	}
	forward := map[referenceState]worldSSA{}
	reverse := map[worldSSA]referenceState{}
	steps := 0
	var walk func(referenceState, worldSSA)
	walk = func(a referenceState, b worldSSA) {
		if prev, ok := forward[a]; ok {
			if prev != b {
				t.Fatal("lost merge", a, prev, b)
			}
			return
		}
		if prev, ok := reverse[b]; ok {
			t.Fatal("extra merge", b, prev, a)
		}
		forward[a], reverse[b] = b, a
		if a.total != b.W0 || a.flag != b.W1 || p.Check(a) != nil || f.Check(b) != nil {
			t.Fatal(a, b)
		}
		before := steps
		for i := range f.Actors {
			l, n := p.Offer(a, i)
			r, k := f.Offer(b, i)
			if n != k {
				t.Fatal(i, a, b, n, k)
			}
			for v := range n {
				steps++
				walk(p.Resume(a, st.Choice{Actor: i, Label: l, Variant: v}), f.Resume(b, st.Choice{Actor: i, Label: r, Variant: v}))
			}
		}
		if before == steps && p.Terminal(a) != nil {
			t.Fatal(a, b)
		}
	}
	walk(p.Initial, f.Initial)
	if len(forward) != 32 || steps != 48 {
		t.Fatal(len(forward), steps)
	}
}
