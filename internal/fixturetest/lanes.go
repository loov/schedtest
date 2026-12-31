//go:build schedtest_ssa

package fixturetest

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

type Lanes[S comparable] struct {
	Machine[S]
	fixtureargs.Lanes
}

// A position-sensitive observer can invalidate the declared swap
// even when the generated key keeps every position distinct.
func (c Lanes[S]) Check(t *testing.T) {
	f := c.Snapshot()
	if f.Canonical == nil || f.Representative == nil {
		t.Fatal("missing symmetry callbacks")
	}
	options := []schedtest.Options{
		{}, {Compact: true, Audit: true},
		{Symmetry: true}, {Symmetry: true, Compact: true, Audit: true},
		{Symmetry: true, Workers: 2}, {Symmetry: true, Reduction: schedtest.ReductionDPOR},
	}
	if f.Actors < 4 || c.RejectedSwap >= 0 {
		options = append(options, schedtest.Options{Symmetry: true, Verify: true})
	}
	for _, opts := range options {
		got, err := f.Explore(opts)
		if opts.Verify && c.RejectedSwap >= 0 {
			if got.Complete || schedtest.RejectedSwap(err) != c.RejectedSwap {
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
		if opts.Reduction == schedtest.ReductionNone && opts.Workers == 0 && !opts.Verify && (got.States != states || got.Steps != steps) {
			t.Fatal(opts, got, states, steps)
		}
	}
}

func (c Lanes[S]) Compare(t *testing.T) {
	f := c.Snapshot()
	m, err := c.Managed(schedtest.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Actors != f.Actors {
		t.Fatal(m.Actors, f.Actors)
	}
	if c.RejectedSwap >= 0 {
		got, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true})
		if got.Complete || schedtest.RejectedSwap(err) != c.RejectedSwap {
			t.Fatal("model swap", c.RejectedSwap, got, err)
		}
	}
	managed := c.ManagedCounts
	projection := managed != (fixtureargs.Counts{})
	type pair struct {
		a schedtest.ModelState
		b S
	}
	forward := map[schedtest.ModelState]S{}
	reverse := map[S]schedtest.ModelState{}
	reduced := map[schedtest.ModelState]S{}
	classes := map[S]schedtest.ModelState{}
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
		if old, ok := reverse[b]; ok && !projection {
			t.Fatal("extra merge", old, a, b)
		}
		forward[a], reverse[b] = b, a
		ca, cb := m.Canonical(a), f.Canonical(b)
		if old, ok := reduced[ca]; ok && old != cb {
			t.Fatal("lost symmetry", old, cb)
		}
		if old, ok := classes[cb]; ok && old != ca && !projection {
			t.Fatal("extra symmetry", old, ca, cb)
		}
		reduced[ca], classes[cb] = cb, ca
		if f.Canonical(cb) != cb || m.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
			t.Fatal(b, cb)
		}
		leaf := true
		for i := range m.Actors {
			ma, fb := m.Representative(a, i), f.Representative(b, i)
			if ma != fb && (!projection || fb) {
				t.Fatal("representative", i, b)
			}
			l, n := m.Offer(a, i)
			label, count := f.Offer(b, i)
			want := l
			if m.Unstarted(a, i) {
				want = schedtest.EntryLabel(m, a, i)
			}
			if n != count || n != 0 && want != label {
				t.Fatal(i, want, n, label, count, b)
			}
			for v := range n {
				leaf = false
				c := schedtest.Choice{Actor: i, Label: l, Variant: v}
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
	if projection && (len(forward) != managed.States+1 || len(reverse) != c.States+1 ||
		len(reduced) != managed.Reduced+1 || len(classes) != c.Reduced+1) {
		t.Fatal("state projection", len(forward), len(reverse), len(reduced), len(classes))
	}
	for _, sym := range []bool{false, true} {
		want, err := m.Explore(schedtest.Options{Symmetry: sym, Graph: new(schedtest.StateGraph)})
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.Explore(schedtest.Options{Symmetry: sym, Graph: new(schedtest.StateGraph)})
		if projection {
			states, steps := managed.States, managed.Steps
			if sym {
				states, steps = managed.Reduced, managed.Edges
			}
			if err != nil || !got.Complete || !want.Complete || want.States != states || want.Steps != steps {
				t.Fatal(sym, got, want, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatal(sym, got, want, err)
		}
	}
}
