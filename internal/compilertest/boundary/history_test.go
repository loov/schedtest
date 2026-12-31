package boundary

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseStorageHistory(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(pendingSend)
		if err != nil {
			t.Fatal(err)
		}
		const path = "0,0,1,2,2"
		replay := func(t *testing.T, machine schedtest.Compiled, schedule string) *schedtest.Failure {
			t.Helper()
			_, err := machine.Explore(schedtest.Options{Schedule: schedule, Storage: func(schedtest.StorageStats) {}})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || len(f.Events) == 0 {
				t.Fatal(err)
			}
			return f
		}
		for range 3 {
			t.Run("intact", func(t *testing.T) {
				t.Parallel()
				f := replay(t, m, path)
				if len(f.Events) != 5 || len(f.WaitFor) != 1 || f.WaitFor[0].Actor != 1 || !slices.Equal(f.Events[4].Causes, []int{4}) {
					t.Fatal(f.Events, f.WaitFor)
				}
				if !strings.Contains(f.Events[1].Site, "generated.go:70  ch <- 1") || !strings.Contains(f.Events[0].Site, `s.Go("fill"`) {
					t.Fatal(f.Events)
				}
			})
		}
		for _, tc := range []struct {
			name string
			opts schedtest.Options
		}{
			{"checkpoint", schedtest.Options{Seed: 7, Checkpoint: &schedtest.Checkpoint{ID: "history"}}},
			{"verify", schedtest.Options{Verify: true, Storage: func(schedtest.StorageStats) {}}},
			{"verify-entry", schedtest.Options{Verify: true, Reduction: schedtest.ReductionEntry, Storage: func(schedtest.StorageStats) {}}},
			{"verify-order", schedtest.Options{Verify: true, Reduction: schedtest.ReductionPartialOrder, Storage: func(schedtest.StorageStats) {}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := m.Explore(tc.opts)
				f, ok := errors.AsType[*schedtest.Failure](err)
				if !ok || len(f.Events) < 2 {
					t.Fatal(err)
				}
				last := f.Events[len(f.Events)-1]
				for _, event := range f.Events[:len(f.Events)-1] {
					if event.Choice.Actor == last.Choice.Actor && slices.Equal(last.Causes, []int{event.Step}) {
						return
					}
				}
				t.Fatal(f.Events)
			})
		}

		// A replay from the generated initial state could explain
		// different steps after the user edits the machine.
		for _, change := range []string{"initial", "resume", "offer", "history"} {
			t.Run(change, func(t *testing.T) {
				edited, schedule := m, path
				var called bool
				switch change {
				case "initial":
					edited.Initial = m.Resume(m.Initial, schedtest.Choice{Actor: 0})
					schedule = "0,1,2,2"
				case "resume":
					edited.Resume = func(s schedtest.ModelState, c schedtest.Choice) schedtest.ModelState { return m.Resume(s, c) }
				case "offer":
					edited.Offer = func(s schedtest.ModelState, id int) (string, int) { return m.Offer(s, id) }
				case "history":
					edited.History = func([]schedtest.Event) []schedtest.WaitEdge { called = true; return nil }
				}
				if change == "resume" {
					_, err := edited.Explore(schedtest.Options{Verify: true, Storage: func(schedtest.StorageStats) {}})
					f, ok := errors.AsType[*schedtest.Failure](err)
					if !ok || len(f.Events) == 0 || f.Events[len(f.Events)-1].Causes != nil {
						t.Fatal("used stale history under verification", err)
					}
				}
				f := replay(t, edited, schedule)
				if len(f.WaitFor) != 0 || len(f.Events[len(f.Events)-1].Causes) != 0 || called != (change == "history") {
					t.Fatal(f.Events, f.WaitFor, called)
				}
			})
		}
	})
}

// Keep the logical filename in the trace and the actual source text
// from this file. No generated.go file needs to be present at replay.
func pendingSend(s *schedtest.Scenario) {
	ch := make(chan int, 1)
	s.Go("fill", func(*schedtest.Actor) {
//line generated.go:70
		ch <- 1
	})
	s.Go("offer", func(*schedtest.Actor) { ch <- 2 })
	s.Go("fail", func(a *schedtest.Actor) { a.Step("before"); panic("stop") })
}
