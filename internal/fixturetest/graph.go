// Package fixturetest compares specialized machines with managed searches.
package fixturetest

import (
	"testing"

	st "github.com/loov/schedtest"
)

type Graph[S comparable] struct {
	Fixed                           func() st.Machine[S]
	Model                           func(st.ModelConfig) (st.Machine[st.ModelState], error)
	States, Steps, Runs, All, Extra int
	CallbackSlots                   int
	EntryLabel                      func(st.Machine[st.ModelState], st.ModelState, int) string
}

func (c Graph[S]) Check(t *testing.T) {
	m := c.Fixed()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		// With billions of schedules, compare the state graph once
		// per vertex and check copied and journaled searches.
		if c.All == 0 && (opts.Exhaustive || opts.Verify) {
			continue
		}
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(opts, got, err)
		}
		if opts.Exhaustive && got.Runs != c.All {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != c.States || got.Steps != c.Steps || got.Runs != c.Runs) {
			t.Fatal(got)
		}
	}
}

// Walk every prefix in lockstep. Check both directions of the state
// mapping so a lost merge cannot mask an extra merge elsewhere.
func (c Graph[S]) Compare(t *testing.T) {
	f := c.Fixed()
	m, err := c.Model(st.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// Sleep-only machines have no callback actors. Check the
	// managed frame's reserved slots stay idle at every prefix.
	wantActors := f.Actors
	if f.Delay != nil {
		wantActors += c.CallbackSlots
	}
	if m.Actors != wantActors {
		t.Fatal(m.Actors, f.Actors)
	}
	forward := map[st.ModelState]S{}
	reverse := map[S]st.ModelState{}
	leaves := 0
	var walk func(st.ModelState, S, []st.Choice)
	walk = func(a st.ModelState, b S, path []st.Choice) {
		if old, ok := forward[a]; ok && old != b {
			t.Fatal(path, "lost merge", old, b)
		}
		if old, ok := reverse[b]; ok && old != a && c.Extra == 0 {
			t.Fatal(path, "extra merge", old, a, b)
		}
		if _, visited := forward[a]; visited && c.All == 0 {
			return
		}
		forward[a], reverse[b] = b, a
		if m.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
			t.Fatal(path, "invariant", b)
		}
		leaf := true
		for i := range m.Actors {
			l, n := m.Offer(a, i)
			if i >= f.Actors {
				if n != 0 {
					t.Fatal(path, "unexpected callback", i, l, n)
				}
				continue
			}
			label, count := f.Offer(b, i)
			want := l
			if m.Unstarted(a, i) {
				want = c.EntryLabel(m, a, i)
			}
			if n != count || n != 0 && want != label {
				t.Fatal(path, i, want, n, label, count, b)
			}
			for v := range n {
				leaf = false
				c := st.Choice{Actor: i, Label: l, Variant: v}
				after := m.Resume(a, c)
				c.Label = label
				walk(after, f.Resume(b, c), append(path, c))
			}
		}
		if m.Delay != nil || f.Delay != nil {
			if m.Delay == nil || f.Delay == nil {
				t.Fatal(path, "missing clock", b)
			}
			if m.Delay(a) != f.Delay(b) {
				t.Fatal(path, "clock delay", m.Delay(a), f.Delay(b), b)
			}
			if d := m.Delay(a); d > 0 {
				leaf = false
				c := st.Choice{Actor: -1, Delay: d}
				walk(m.Resume(a, c), f.Resume(b, c), append(path, c))
			}
		}
		if leaf {
			leaves++
			if m.Terminal != nil && m.Terminal(a) != nil || f.Terminal != nil && f.Terminal(b) != nil {
				t.Fatal(path, "deadlock", b)
			}
		}
	}
	walk(m.Initial, f.Initial, nil)
	if len(forward)-len(reverse) != c.Extra {
		t.Fatal("model and compiled state counts", len(forward), len(reverse))
	}
	if c.All != 0 && leaves != c.All {
		t.Fatal(leaves)
	}
}
