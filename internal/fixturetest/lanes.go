package fixturetest

import (
	"testing"

	st "github.com/loov/schedtest"
)

type Lanes[S comparable] struct {
	Fixed                         func() st.Machine[S]
	Model                         func(st.ModelConfig) (st.Machine[st.ModelState], error)
	States, Steps, Reduced, Edges int
	DropLiteral                   bool
	RejectedSwap                  int
	SwapIndex                     func(error) int
	EntryLabel                    func(st.Machine[st.ModelState], st.ModelState, int) string
}

// A position-sensitive observer can invalidate the declared swap
// even when the generated key keeps every position distinct.
func (c Lanes[S]) Check(t *testing.T) {
	f := c.Fixed()
	if f.Canonical == nil || f.Representative == nil {
		t.Fatal("missing symmetry callbacks")
	}
	options := []st.Options{
		{}, {Compact: true, Audit: true},
		{Symmetry: true}, {Symmetry: true, Compact: true, Audit: true},
		{Symmetry: true, Workers: 2}, {Symmetry: true, Reduction: st.ReductionDPOR},
	}
	if f.Actors < 4 || c.RejectedSwap >= 0 {
		options = append(options, st.Options{Symmetry: true, Verify: true})
	}
	for _, opts := range options {
		got, err := f.Explore(opts)
		if opts.Verify && c.RejectedSwap >= 0 {
			if got.Complete || c.SwapIndex(err) != c.RejectedSwap {
				t.Fatal("compiled swap", c.RejectedSwap, got, err)
			}
			continue
		}
		if err != nil || !got.Complete || got.SymmetryDropped != "" {
			t.Fatal(opts, got, err)
		}
		states, steps := c.States, c.Steps
		if opts.Symmetry {
			states, steps = c.Reduced, c.Edges
		}
		if opts.Reduction == st.ReductionNone && opts.Workers == 0 && !opts.Verify && (got.States != states || got.Steps != steps) {
			t.Fatal(opts, got, states, steps)
		}
	}
}

func (c Lanes[S]) Compare(t *testing.T) {
	f := c.Fixed()
	m, err := c.Model(st.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Actors != f.Actors {
		t.Fatal(m.Actors, f.Actors)
	}
	if c.RejectedSwap >= 0 {
		got, err := m.Explore(st.Options{Symmetry: true, Verify: true})
		if got.Complete || c.SwapIndex(err) != c.RejectedSwap {
			t.Fatal("model swap", c.RejectedSwap, got, err)
		}
	}
	type pair struct {
		a st.ModelState
		b S
	}
	forward := map[st.ModelState]S{}
	reverse := map[S]st.ModelState{}
	reduced := map[st.ModelState]S{}
	classes := map[S]st.ModelState{}
	// Check both equivalence relations on the full graph. Totals alone
	// would miss a lost merge that cancels an extra one.
	queue := []pair{{m.Initial, f.Initial}}
	for len(queue) > 0 {
		a, b := queue[0].a, queue[0].b
		queue = queue[1:]
		if old, ok := forward[a]; ok {
			if old != b {
				t.Fatal("lost merge", old, b)
			}
			continue
		}
		if old, ok := reverse[b]; ok && !c.DropLiteral {
			t.Fatal("extra merge", old, a, b)
		}
		forward[a], reverse[b] = b, a
		ca, cb := m.Canonical(a), f.Canonical(b)
		if old, ok := reduced[ca]; ok && old != cb {
			t.Fatal("lost symmetry", old, cb)
		}
		if old, ok := classes[cb]; ok && old != ca && !c.DropLiteral {
			t.Fatal("extra symmetry", old, ca, cb)
		}
		reduced[ca], classes[cb] = cb, ca
		if f.Canonical(cb) != cb || m.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
			t.Fatal(b, cb)
		}
		leaf := true
		for i := range m.Actors {
			ma, fb := m.Representative(a, i), f.Representative(b, i)
			if ma != fb && (!c.DropLiteral || fb) {
				t.Fatal("representative", i, b)
			}
			l, n := m.Offer(a, i)
			label, count := f.Offer(b, i)
			want := l
			if m.Unstarted(a, i) {
				want = c.EntryLabel(m, a, i)
			}
			if n != count || n != 0 && want != label {
				t.Fatal(i, want, n, label, count, b)
			}
			for v := range n {
				leaf = false
				c := st.Choice{Actor: i, Label: l, Variant: v}
				next := m.Resume(a, c)
				c.Label = label
				queue = append(queue, pair{next, f.Resume(b, c)})
			}
		}
		if leaf && (m.Terminal != nil && m.Terminal(a) != nil || f.Terminal != nil && f.Terminal(b) != nil) {
			t.Fatal("deadlock", b)
		}
	}
	// Traverse every model state above, including both sides of
	// each extra merge. The same compiled state must match all
	// offers and successors of every state that maps to it.
	if c.DropLiteral && (len(forward) != 81 || len(reverse) != 49 || len(reduced) != 45 || len(classes) != 28) {
		t.Fatal("literal projection", len(forward), len(reverse), len(reduced), len(classes))
	}
	for _, sym := range []bool{false, true} {
		want, err := m.Explore(st.Options{Symmetry: sym, Graph: new(st.StateGraph)})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Explore(st.Options{Symmetry: sym, Graph: new(st.StateGraph)})
		if c.DropLiteral {
			states, steps := 80, 198
			if sym {
				states, steps = 44, 99
			}
			if err != nil || !got.Complete || want.States != states || want.Steps != steps {
				t.Fatal(sym, got, want, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatal(sym, got, want, err)
		}
	}
}
