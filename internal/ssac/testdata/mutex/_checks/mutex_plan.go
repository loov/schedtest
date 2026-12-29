package mutex

import (
	"testing"

	st "github.com/loov/schedtest"
)

// Counter holds the lock across the update step. Reset has two atomic
// increments and a third actor that chooses its target before locking.
type referenceState struct {
	n, want int
	locked  bool
	pc      [3]int
}

func referenceMachine() st.Machine[referenceState] {
	const (
		start = iota
		choose
		lock
		update
		done
	)
	return st.Machine[referenceState]{
		Actors: 3,
		Offer: func(s referenceState, i int) (string, int) {
			switch s.pc[i] {
			case start:
				return "start", 1
			case choose:
				return "count", 3
			case lock:
				if !s.locked {
					return "lock", 1
				}
			case update:
				return "update", 1
			}
			return "", 0
		},
		Resume: func(s referenceState, c st.Choice) referenceState {
			i := c.Actor
			switch s.pc[i] {
			case start:
				s.pc[i] = lock
				if resetSSA && i == 2 {
					s.pc[i] = choose
				}
			case choose:
				s.want = c.Variant
				s.pc[i] = lock
			case lock:
				if !resetSSA {
					s.locked = true
					s.pc[i] = update
					break
				}
				if i == 2 {
					if s.n == s.want {
						s.n = 0
					}
					s.want = 0
				} else {
					s.n++
				}
				s.pc[i] = done
			case update:
				s.n++
				s.locked = false
				s.pc[i] = done
			}
			return s
		},
		Check: func(s referenceState) error {
			if s.n > 3 {
				return st.Violation("count exceeded three")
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
	if p.Actors != f.Actors {
		t.Fatal(p.Actors, f.Actors)
	}
	q := []referenceState{p.Initial}
	fixed := map[referenceState]worldSSA{p.Initial: f.Initial}
	plan := map[worldSSA]referenceState{f.Initial: p.Initial}
	steps := 0
	for i := 0; i < len(q); i++ {
		a := q[i]
		b := fixed[a]
		if a.locked != b.W0 || a.n != b.W1 {
			t.Fatal(a, b)
		}
		if p.Check != nil && p.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
			t.Fatal("check", a, b)
		}
		before := steps
		for id := range p.Actors {
			l, n := p.Offer(a, id)
			label, count := f.Offer(b, id)
			if n != count {
				t.Fatal(a, b, id, n, count)
			}
			for v := range n {
				steps++
				x := p.Resume(a, st.Choice{Actor: id, Label: l, Variant: v})
				y := f.Resume(b, st.Choice{Actor: id, Label: label, Variant: v})
				if old, ok := fixed[x]; ok {
					if old != y {
						t.Fatal("lost merge", x, old, y)
					}
					continue
				}
				if old, ok := plan[y]; ok {
					t.Fatal("extra merge", y, old, x)
				}
				fixed[x], plan[y] = y, x
				q = append(q, x)
			}
		}
		if before == steps && (p.Terminal(a) != nil || f.Terminal(b) != nil) {
			t.Fatal("deadlock", a, b)
		}
	}
	if len(q) != statesSSA+1 || steps != stepsSSA {
		t.Fatal(len(q), steps)
	}
}
