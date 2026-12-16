package schedtest

import (
	"errors"
	"strings"
	"testing"
)

// TestStateGraph checks that collecting a state graph preserves search results
// and respects graph limits.
func TestStateGraph(t *testing.T) {
	m := twoWriters()
	var g StateGraph
	want := m.Search(t, Options{})
	if got := m.Search(t, Options{Graph: &g}); got != want || g.States() != 9 || g.Transitions() != 12 || g.Truncated {
		t.Fatal(got, g)
	}
	g.Limit = 2
	if got := m.Search(t, Options{Graph: &g}); got != want || !g.Truncated || g.Transitions() != 2 {
		t.Fatal(got, g)
	}
	g.Limit = 0
	m.Check = func(s [2]int) error {
		if s == [2]int{1, 2} {
			return Violation("bad")
		}
		return nil
	}
	_, err := m.Explore(Options{Graph: &g})
	var f *Failure
	if !errors.As(err, &f) || f.Graph == nil {
		t.Fatal(err)
	}
	var count int
	for _, e := range g.edges {
		if e.failing {
			count++
		}
	}
	if count != len(f.Path) {
		t.Fatal(count, f.Path)
	}
	var page strings.Builder
	if err := f.WriteHTML(&page); err != nil || !strings.Contains(page.String(), `"From":0`) || !strings.Contains(page.String(), `id="position"`) {
		t.Fatal(err)
	}
	var buf strings.Builder
	if err := g.WriteSVG(&buf); err != nil || !strings.Contains(buf.String(), "start") || !strings.Contains(buf.String(), "write") {
		t.Fatal(err, buf.String())
	}
}

// TestGraphParallelEdges keeps both choice labels when two variants lead to
// the same state.
func TestGraphParallelEdges(t *testing.T) {
	var g StateGraph
	m := Machine[bool]{Actors: 1,
		Offer: func(done bool, _ int) (string, int) {
			if done {
				return "", 0
			}
			return "pick", 2
		},
		Resume: func(bool, Choice) bool { return true },
	}
	m.Search(t, Options{Graph: &g})
	var b strings.Builder
	if err := g.WriteSVG(&b); err != nil || !strings.Contains(b.String(), "pick/0") || !strings.Contains(b.String(), "pick/1") {
		t.Fatal("missing parallel edges", err)
	}
}
