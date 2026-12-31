package search_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

// TestReplayStepLimit checks that a path over MaxSteps fails again when its
// schedule replays, and that a replay with room to spare still passes.
func TestReplayStepLimit(t *testing.T) {
	runNative := func(o search.Options) (search.Stats, error) {
		return native.Explore(t, func(s *native.Scenario) {
			s.Go("a", func(a *native.Actor) {
				for range 5 {
					a.Step("x")
				}
			})
		}, o)
	}
	for name, explore := range map[string]func(search.Options) (search.Stats, error){"native": runNative, "value": search.TwoWriters().Explore} {
		_, err := explore(search.Options{MaxSteps: 3})
		f, ok := errors.AsType[*search.Failure](err)
		if !ok || len(f.Path) != 3 {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := explore(search.Options{MaxSteps: 3, Schedule: search.Schedule(f.Path)}); !errors.Is(err, search.PathLimit(3)) {
			t.Errorf("%s: replay ended with %v", name, err)
		}
		if _, err := explore(search.Options{MaxSteps: 4, Schedule: search.Schedule(f.Path)}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		// A schedule longer than MaxSteps fails like the search, with a
		// search.Failure that names the steps within the limit.
		st, err := explore(search.Options{MaxSteps: 2, Schedule: search.Schedule(f.Path)})
		if f, ok := errors.AsType[*search.Failure](err); !ok || !errors.Is(err, search.PathLimit(2)) || len(f.Path) != 2 || !st.Replayed {
			t.Errorf("%s: long replay ended with %v, %+v", name, err, st)
		}
		var source bytes.Buffer
		if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
			t.Fatal(err)
		}
		if _, err := explore(search.RegressionOptions(t, source.String())); !errors.Is(err, search.PathLimit(3)) {
			t.Errorf("%s: regression ended with %v\n%s", name, err, &source)
		}
	}
}

// TestReplayLongSchedule replays schedules with more steps than the path
// takes. The value and native runners must agree on the cause, and the
// regression must repeat it.
func TestReplayLongSchedule(t *testing.T) {
	// The actor takes three steps after its entry and then stays blocked.
	explore := func(t *testing.T, bad int) map[string]func(search.Options) (search.Stats, error) {
		check := func(n int) error {
			if n == bad {
				return search.Violation("bad")
			}
			return nil
		}
		value := search.Machine[int]{Actors: 1,
			Offer: func(s, _ int) (string, int) {
				if s < 4 {
					return "x", 1
				}
				return "wait", 0
			},
			Resume:   func(s int, _ search.Choice) int { return s + 1 },
			Check:    check,
			Terminal: func(int) error { return search.Deadlock(0) },
			Site:     func(int, int) string { return "x.go:1" },
		}
		plain := value
		plain.Site = nil
		runNative := func(o search.Options) (search.Stats, error) {
			return native.Explore(t, func(s *native.Scenario) {
				n := 0
				s.Check = func() error { return check(n) }
				s.Go("a", func(a *native.Actor) {
					n++
					for range 3 {
						a.Step("x")
						n++
					}
					a.Await("wait", func() int { return 0 })
				})
			}, o)
		}
		return map[string]func(search.Options) (search.Stats, error){"value": value.Explore, "plain": plain.Explore, "native": runNative}
	}
	for _, tt := range []struct {
		name     string
		limit    int
		schedule string
		bad      int
		cause    string
		steps    int
	}{
		{"limit", 2, "0,0,0,0", 0, "path longer than 2 steps", 2},
		{"limit beyond the path", 2, "0,0,0,0,0,0", 0, "path longer than 2 steps", 2},
		{"limit before a missing step", 2, "0,0,1", 0, "path longer than 2 steps", 2},
		{"blocked at the limit", 4, "0,0,0,0,0", 0, "schedule step 5 unavailable: 0", 4},
		{"blocked below the limit", 9, "0,0,0,0,0", 0, "schedule step 5 unavailable: 0", 4},
		{"violation", 9, "0,0,0,0", 2, "invariant failed: bad", 2},
		{"violation at the limit", 2, "0,0,0,0", 2, "invariant failed: bad", 2},
	} {
		for runner, explore := range explore(t, tt.bad) {
			t.Run(tt.name+"/"+runner, func(t *testing.T) {
				_, err := explore(search.Options{MaxSteps: tt.limit, Schedule: tt.schedule})
				f, ok := errors.AsType[*search.Failure](err)
				if !ok || f.Cause.Error() != tt.cause || len(f.Path) != tt.steps {
					t.Fatalf("got %v, want %q after %d steps", err, tt.cause, tt.steps)
				}
				// The report shows the steps that ran, not the rest of the
				// schedule.
				for i, e := range search.Events(f) {
					if i >= len(f.Path) || e.Choice != f.Path[i] {
						t.Errorf("event %d is %v, path %v", i+1, e.Choice, f.Path)
					}
				}
				if lines := strings.Count(f.Timeline(), "\n"); lines != tt.steps+1 {
					t.Errorf("%d timeline lines for %d steps\n%s", lines, tt.steps, f.Timeline())
				}
				search.Rerun(t, f, explore)
			})
		}
	}
}
