package atomics

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestLayoutPanic(t *testing.T) {
	f := snapshot_Panic_machineSSA()
	for v := range 3 {
		b := f.Initial
		for i, label := range []string{"actor", "n", "atomic.StoreInt64", "atomic.StoreInt64"} {
			got, k := f.Offer(b, 0)
			c := schedtest.Choice{Label: label}
			if i == 1 {
				c.Variant = v
			}
			if got != label || k <= c.Variant || f.Check(b) != nil {
				t.Fatal(v, i, got, k, b)
			}
			if i == 3 && b.Shared.X0 != 4 {
				t.Fatal("inner defer", b)
			}
			b = f.Resume(b, c)
		}
		if f.Check(b) == nil || b.Shared.X0 != int64(v) {
			t.Fatal("outer defer", v, b)
		}
	}
}

func TestComparePanic(t *testing.T) {
	f := snapshot_Panic_machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
		m, err := schedtest.ManagedFixture(cfg, Panic)
		if err != nil {
			t.Fatal(err)
		}
		for v := range 3 {
			a, b := m.Initial, f.Initial
			for i := range 4 {
				label, n := m.Offer(a, 0)
				got, k := f.Offer(b, 0)
				if label != got || n != k || n == 0 {
					t.Fatal(v, i, label, n, got, k)
				}
				c := schedtest.Choice{Label: label}
				if i == 1 {
					c.Variant = v
				}
				a, b = m.Resume(a, c), f.Resume(b, c)
				if m.Check(a) != f.Check(b) {
					t.Fatal(v, i, m.Check(a), f.Check(b))
				}
			}
		}
	}
}

// Both actors read the old count before attempting a compare-and-swap.
// Only a successful writer gets a final store to the flag.
type referenceState struct {
	total int32
	flag  bool
	pc    [2]int
	old   [2]int32
}

func referenceMachine() schedtest.Machine[referenceState] {
	const (
		start = iota
		load
		swap
		store
		done
	)
	return schedtest.Machine[referenceState]{
		Actors: 2, Initial: referenceState{total: 10},
		Offer: func(s referenceState, i int) (string, int) {
			if s.pc[i] == done {
				return "", 0
			}
			return [...]string{"try", "load", "swap", "store"}[s.pc[i]], 1
		},
		Resume: func(s referenceState, c schedtest.Choice) referenceState {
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
				return schedtest.Violation("flag before count")
			}
			return nil
		},
		Terminal: func(s referenceState) error {
			for i, pc := range s.pc {
				if pc != done {
					return schedtest.Deadlock(i)
				}
			}
			return nil
		},
	}
}

func TestLayoutCompete(t *testing.T) {
	p, f := referenceMachine(), snapshot_Compete_machineSSA()
	if p.Actors != f.Actors {
		t.Fatal(p.Actors, f.Actors)
	}
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
		a, err := p.Explore(schedtest.Options{Symmetry: opts.Symmetry})
		if err != nil || !a.Complete {
			t.Fatal(opts, a, err)
		}
		b, err := f.Explore(opts)
		if err != nil || !b.Complete || a.States != b.States || a.Steps != b.Steps || a.Runs != b.Runs {
			t.Fatal(opts, a, b, err)
		}
	}
	forward := map[referenceState]snapshot_Compete_worldSSA{}
	reverse := map[snapshot_Compete_worldSSA]referenceState{}
	steps := 0
	var walk func(referenceState, snapshot_Compete_worldSSA)
	walk = func(a referenceState, b snapshot_Compete_worldSSA) {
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
		if a.total != b.Shared.X0 || a.flag != b.Shared.X1 || p.Check(a) != nil || f.Check(b) != nil {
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
				walk(p.Resume(a, schedtest.Choice{Actor: i, Label: l, Variant: v}), f.Resume(b, schedtest.Choice{Actor: i, Label: r, Variant: v}))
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
