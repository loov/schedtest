package baseline

import (
	"maps"
	"testing"

	st "github.com/loov/schedtest"
)

// Paths counts complete numeric schedules for one observable result.
// Common requires the same result on the same actor and variant sequence.
// Unmapped counts plan routes with no result-preserving subsequence.
// Ambiguous counts those with both correct and incorrect projections.
type Paths struct {
	Plan, Compiled, Common int
	Unmapped, Ambiguous    int
}

// Outcomes walks both finite machines without state merging. Two walks
// can have the same terminal states while disagreeing on saved replays.
func Outcomes[P, F, O comparable](t *testing.T, p st.Machine[P], f st.Machine[F], plan func(P) O, compiled func(F) O, want map[O]Paths) {
	t.Helper()
	a, b := terminals(t, p, plan), terminals(t, f, compiled)
	got := make(map[O]Paths)
	for path, result := range a {
		n := got[result]
		match, wrong := false, false
		for candidate, other := range b {
			if candidate.subsequence(path) {
				if result == other {
					match = true
				} else {
					wrong = true
				}
			}
		}
		if !match {
			n.Unmapped++
		} else if wrong {
			n.Ambiguous++
		}
		n.Plan++
		if other, ok := b[path]; ok {
			if result != other {
				t.Errorf("schedule %s gives plan %+v and compiled %+v", st.Schedule(path.steps[:path.n]), result, other)
			} else {
				n.Common++
			}
		}
		got[result] = n
	}
	for _, result := range b {
		n := got[result]
		n.Compiled++
		got[result] = n
	}
	if !maps.Equal(got, want) {
		t.Errorf("terminal outcomes %+v, want %+v", got, want)
	}
}

// These three channel examples have no loops, clocks or dynamic actors.
type route struct {
	steps [16]st.Choice
	n     int
}

// Even an arbitrary deletion of plan steps must keep actor order and
// variant numbers to be a projection of the recorded choices.
func (r route) subsequence(plan route) bool {
	i := 0
	for _, step := range plan.steps[:plan.n] {
		if i == r.n {
			break
		}
		if step == r.steps[i] {
			i++
		}
	}
	return i == r.n
}

func terminals[S, O comparable](t *testing.T, m st.Machine[S], project func(S) O) map[route]O {
	results := make(map[route]O)
	var visit func(S, route)
	visit = func(s S, path route) {
		terminal := true
		for actor := range m.Actors {
			label, choices := m.Offer(s, actor)
			for variant := range choices {
				terminal = false
				c := st.Choice{Actor: actor, Variant: variant, Label: label}
				next := m.Resume(s, c)
				if err := m.Check(next); err != nil {
					t.Fatal(path, c, err)
				}
				if path.n >= len(path.steps) {
					t.Fatal("channel schedule exceeds bound", path)
				}
				child := path
				c.Label = ""
				child.steps[path.n] = c
				child.n++
				visit(next, child)
			}
		}
		if terminal {
			if m.Terminal != nil {
				if err := m.Terminal(s); err != nil {
					t.Fatal(path, err)
				}
			}
			results[path] = project(s)
		}
	}
	visit(m.Initial, route{})
	return results
}

// Replay also checks the public schedule parser and that the supplied
// schedule runs all the way to a terminal state.
func Replay[S, O comparable](t *testing.T, m st.Machine[S], project func(S) O, schedule string, want O) {
	t.Helper()
	last := m.Initial
	check := m.Check
	m.Check = func(s S) error {
		last = s
		return check(s)
	}
	if _, err := m.Explore(st.Options{Schedule: schedule}); err != nil {
		t.Fatal(schedule, err)
	}
	for i := range m.Actors {
		if _, n := m.Offer(last, i); n != 0 {
			t.Fatalf("schedule %s ends before actor %d finishes", schedule, i)
		}
	}
	if got := project(last); got != want {
		t.Fatalf("schedule %s gives %+v, want %+v", schedule, got, want)
	}
}
