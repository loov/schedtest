//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

type GraphCheck[S comparable] struct {
	Machine[S]
	Expected
}

func (c GraphCheck[S]) Check(t *testing.T) {
	m := c.Snapshot()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionEntry, Verify: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		// With billions of schedules, compare the state graph once
		// per vertex and check copied and journaled searches.
		if c.Paths == 0 && (opts.Exhaustive || opts.Verify) {
			continue
		}
		if c.Panics != 0 {
			// Explore stops at the first fault. Compare counts all
			// failing and successful paths against the reference.
			escaped(false, t, m, opts)
			continue
		}
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(opts, got, err)
		}
		if opts.Exhaustive && got.Runs != c.Paths {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != c.States || got.Steps != c.Steps || got.Runs != c.Runs) {
			t.Fatal(got)
		}
	}
}

// Walk every prefix in lockstep. Check both directions of the state
// mapping so a lost merge cannot mask an extra merge elsewhere.
func (c GraphCheck[S]) Compare(t *testing.T) {
	f := c.Snapshot()
	m, err := c.Managed(schedtest.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// Sleep-only machines have no callback actors. Check the
	// managed frame's reserved slots stay idle at every prefix.
	wantActors := f.Actors
	if f.Delay != nil {
		wantActors += schedtest.CallbackSlots
	}
	if m.Actors != wantActors {
		t.Fatalf("managed actors = %d, want %d", m.Actors, wantActors)
	}
	forward := map[schedtest.ModelState]S{}
	reverse := map[S]schedtest.ModelState{}
	leaves, panics := 0, 0
	var walk func(schedtest.ModelState, S, []schedtest.Choice)
	walk = func(a schedtest.ModelState, b S, path []schedtest.Choice) {
		if old, ok := forward[a]; ok && old != b {
			t.Fatal(path, "lost merge", old, b)
		}
		if old, ok := reverse[b]; ok && old != a && c.Extra == 0 {
			t.Fatal(path, "extra merge", old, a, b)
		}
		if _, visited := forward[a]; visited && c.Paths == 0 {
			return
		}
		forward[a], reverse[b] = b, a
		if want := m.Check(a); want != nil {
			if _, ok := errors.AsType[schedtest.ModelPanic](want); !ok || c.Panics == 0 || f.Check == nil || f.Check(b) != want {
				t.Fatal(path, "unexpected failure", want, b)
			}
			_, err := f.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
			failure, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || failure.Cause != want || !slices.Equal(failure.Path, path) {
				t.Fatal(path, "replay", want, err)
			}
			panics++
			leaves++
			return
		}
		if f.Check != nil && f.Check(b) != nil {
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
				want = schedtest.EntryLabel(m, a, i)
			}
			if n != count || n != 0 && want != label {
				t.Fatal(path, i, want, n, label, count, b)
			}
			for v := range n {
				leaf = false
				c := schedtest.Choice{Actor: i, Label: l, Variant: v}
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
				c := schedtest.Choice{Actor: -1, Delay: d}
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
	if c.Paths != 0 && leaves != c.Paths || panics != c.Panics {
		t.Fatal("paths", leaves, "panics", panics)
	}
}
