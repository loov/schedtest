package batch

import (
	"os"
	"strconv"
	"testing"

	"github.com/loov/schedtest"
)

func hits(s *schedtest.Scenario) {
	var hits, served int
	s.Group("handler", 4, func(a *schedtest.Actor) {
		seen := hits
		a.Step("render")
		a.Step("store")
		hits = seen + 1
		served++
	})
	s.Invariant(func() bool { return hits <= served })
}

func TestModel(t *testing.T)    { search(t) }
func TestBoundary(t *testing.T) { schedtest.Run(t, search) }

// Include source loading, compilation and setup in the command timing.
// Both runners have to do the same work in every search.
func search(t *testing.T) {
	n := 1
	if raw := os.Getenv("SCHEDTEST_STUDY_BATCH"); raw != "" {
		var err error
		n, err = strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatal("invalid batch", raw)
		}
	}
	m, err := schedtest.Compile(hits)
	if err != nil {
		t.Fatal(err)
	}
	for range n {
		got, err := m.Explore(schedtest.Options{})
		if err != nil || !got.Complete || got.States != 1120 || got.Steps != 2804 || got.Runs != 1688 {
			t.Fatal(got, err)
		}
	}
}
