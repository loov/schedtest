package schedtest

import (
	"errors"
	"strings"
	"testing"
)

// TestProgress distinguishes a cycle that starves a runnable actor from one
// that persists under weak fairness.
func TestProgress(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "tick", 1
			}
			return "", 0
		},
		Resume:     func(s int, c Choice) int { return c.Actor },
		Eventually: func(s int) bool { return s == 1 },
	}
	_, err := m.Explore(Options{})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "cycle") || Schedule(f.Path) != "0" {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{Schedule: "0"}); err == nil {
		t.Fatal("cycle replay passed")
	}
	if _, err := m.Explore(Options{WeakFair: true}); err != nil {
		t.Fatal(err)
	}
	m.Resume = func(int, Choice) int { return 0 }
	_, err = m.Explore(Options{WeakFair: true})
	if !errors.As(err, &f) || len(f.Path) != 2 {
		t.Fatal(err)
	}
	m.Actors = 0
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatal(err)
	}
}

// TestEventualScenario checks eventual conditions on both satisfying and
// failing scenarios.
func TestEventualScenario(t *testing.T) {
	for _, satisfy := range []bool{false, true} {
		_, err := runScenario(t, func(r *Run) {
			s := Scenario{r}
			var ran bool
			s.Go("actor", func(a *Actor) { a.Step("run"); ran = satisfy })
			s.Eventually(func() bool { return ran })
		}, Options{})
		if (err == nil) != satisfy {
			t.Fatal(satisfy, err)
		}
	}
}

// TestFairWitnessBeyondDepth replays a fair cycle whose witness takes more
// steps than the search depth limit.
func TestFairWitnessBeyondDepth(t *testing.T) {
	m := Machine[int]{Actors: 3, Offer: func(int, int) (string, int) { return "tick", 1 }, Resume: func(int, Choice) int { return 0 }, Eventually: func(int) bool { return false }}
	o := Options{MaxSteps: 2, WeakFair: true}
	_, err := m.Explore(o)
	var cycle ProgressError
	if !errors.As(err, &cycle) {
		t.Fatal(err)
	}
	o.Schedule = Schedule(err.(*Failure).Path)
	_, err = m.Explore(o)
	if !errors.As(err, &cycle) {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{MaxRuns: 1}); err == nil {
		t.Fatal("accepted incomplete progress check")
	}
}

// An actor can run forever without choosing its second variant.
func TestActionFairness(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 2
			}
			return "", 0
		},
		Resume:     func(s int, c Choice) int { return c.Variant },
		Eventually: func(s int) bool { return s == 1 },
	}
	exit := func(c Choice) bool { return c.Label == "pick" && c.Variant == 1 }
	if !m.Enabled(0, exit) || m.Enabled(1, exit) {
		t.Fatal("incorrect enabledness")
	}
	for _, schedule := range []string{"", "0"} {
		o := Options{Schedule: schedule, WeakFair: true}
		var progress ProgressError
		if _, err := m.Explore(o); !errors.As(err, &progress) {
			t.Fatal(err)
		}
		o.FairActions = []Action{exit}
		if _, err := m.Explore(o); err != nil {
			t.Fatal(err)
		}
	}

	m.Resume = func(int, Choice) int { return 0 }
	o := Options{FairActions: []Action{exit, exit, func(c Choice) bool { return c.Variant == 0 }}}
	_, err := m.Explore(o)
	var f *Failure
	if !errors.As(err, &f) || len(f.Path) != 2 {
		t.Fatal(err)
	}
	o.Schedule = Schedule(f.Path)
	var progress ProgressError
	if _, err = m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.Schedule = "0"
	if _, err = m.Explore(o); err != nil {
		t.Fatal(err)
	}
}

func TestOptionalActor(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s == 2 {
				return "", 0
			}
			if i == 1 {
				return "cancel", 1
			}
			if s == 0 {
				return "work", 2
			}
			return "wait", 1
		},
		Resume: func(s int, c Choice) int {
			if c.Actor == 1 || c.Variant == 1 {
				return 2
			}
			return 1 - s
		},
		Eventually: func(s int) bool { return s == 2 },
	}
	// The only exit other than cancellation is enabled intermittently.
	o := Options{FairActions: []Action{func(c Choice) bool { return c.Label == "work" && c.Variant == 1 }}}
	var progress ProgressError
	if _, err := m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.Schedule = "0,0"
	if _, err := m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.WeakFair = true
	if _, err := m.Explore(o); err != nil {
		t.Fatal(err)
	}
	o.Schedule = ""
	if _, err := m.Explore(o); err != nil {
		t.Fatal(err)
	}
}
