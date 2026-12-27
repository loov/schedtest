// Package baseline compares benchmark schedules in example test overlays.
package baseline

import (
	"reflect"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

// Difference records the first disagreement on enabled actor variants.
// Ignore label spelling across runners that use different scheduling points.
type Difference struct {
	Path               []st.Choice
	Actor, Plan, Model int
}

// Diverge checks the shortest prefix that distinguishes the saved plan
// from the model. Break ties in actor order, then variant order.
func Diverge[P comparable](t *testing.T, p st.Machine[P], m st.Machine[st.ModelState], want Difference) {
	t.Helper()
	got, _, _ := walk(t, p, m, nil, len(want.Path))
	if got == nil {
		t.Fatalf("no differing offers, want %+v", want)
	}
	t.Logf("after %s actor %d offers plan=%d model=%d", st.Schedule(got.Path), got.Actor, got.Plan, got.Model)
	if got.Actor != want.Actor || got.Plan != want.Plan || got.Model != want.Model || !slices.Equal(got.Path, want.Path) {
		t.Fatalf("first differing offers %+v, want %+v", got, want)
	}
}

// Match compares the complete saved plan and typed graphs, including
// the shared values at each state and the work done under both searches.
func Match[P, F comparable](t *testing.T, p st.Machine[P], f st.Machine[F], same func(*P, *F) bool, states, steps, runs int) {
	t.Helper()
	if p.Check == nil || f.Check == nil || same == nil {
		t.Fatal("missing invariant or shared state comparison")
	}
	diff, n, edges := walk(t, p, f, same, 0)
	if diff != nil {
		t.Fatalf("different offers %+v", diff)
	}
	if n != states+1 || edges != steps {
		t.Fatalf("walked %d states including entry and %d steps, want %d and %d", n, edges, states+1, steps)
	}
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		a, err := p.Explore(opts)
		if err != nil || !a.Complete || a.States != states || a.Steps != steps || a.Runs != runs {
			t.Fatal("plan", opts, a, err)
		}
		b, err := f.Explore(opts)
		if err != nil || !b.Complete || a.States != b.States || a.Steps != b.Steps || a.Runs != b.Runs {
			t.Fatal("compiled", opts, b, err)
		}
	}
	t.Logf("matched %d states excluding entry, %d steps, %d runs", states, steps, runs)
}

// Walk in breadth-first order. For matched graphs, give paired states
// the same number on discovery. In graphs with different schedules,
// even merges can disagree. Walk every path up to the expected mismatch.
func walk[P, M comparable](t *testing.T, p st.Machine[P], m st.Machine[M], same func(*P, *M) bool, maxDepth int) (*Difference, int, int) {
	t.Helper()
	t.Logf("state key bytes plan=%d candidate=%d", reflect.TypeFor[P]().Size(), reflect.TypeFor[M]().Size())
	if p.Actors != m.Actors || p.Delay != nil || m.Delay != nil {
		t.Fatal("expected equal actor counts and untimed machines")
	}
	type pair struct {
		a    P
		b    M
		path []st.Choice
	}
	queue := []*pair{{p.Initial, m.Initial, nil}}
	left := map[P]int{p.Initial: 0}
	right := map[M]int{m.Initial: 0}
	edges := 0
	for i := 0; i < len(queue); i++ {
		s := queue[i]
		queue[i] = nil
		if same != nil && !same(&s.a, &s.b) {
			t.Fatal(s.path, "different shared state")
		}
		if p.Check != nil && p.Check(s.a) != nil || m.Check != nil && m.Check(s.b) != nil {
			t.Fatal(s.path, "invariant failed")
		}
		before := edges
		for id := range p.Actors {
			label, n := p.Offer(s.a, id)
			other, count := m.Offer(s.b, id)
			if n != count {
				return &Difference{s.path, id, n, count}, 0, 0
			}
			if same == nil && len(s.path) == maxDepth {
				continue
			}
			if same != nil && n > 0 && label != other {
				t.Fatal(s.path, id, label, other)
			}
			for v := range n {
				edges++
				c := st.Choice{Actor: id, Label: label, Variant: v}
				a := p.Resume(s.a, c)
				c.Label = other
				b := m.Resume(s.b, c)
				if same != nil {
					x, ok := left[a]
					y, known := right[b]
					if ok != known || x != y {
						t.Fatal(s.path, c, "different state merges")
					}
					if ok {
						continue
					}
					left[a], right[b] = len(queue), len(queue)
				}
				c.Label = ""
				queue = append(queue, &pair{a, b, append(slices.Clip(s.path), c)})
			}
		}
		if same != nil && edges == before && (p.Terminal != nil && p.Terminal(s.a) != nil || m.Terminal != nil && m.Terminal(s.b) != nil) {
			t.Fatal(s.path, "terminal check failed")
		}
	}
	return nil, len(left), edges
}
