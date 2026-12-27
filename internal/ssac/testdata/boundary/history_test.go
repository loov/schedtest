package boundary

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseStorageHistory(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(pendingSend)
		if err != nil {
			t.Fatal(err)
		}
		const path = "0,0,1,2,2"
		replay := func(t *testing.T, machine st.Machine[st.ModelState], schedule string) *st.Failure {
			t.Helper()
			_, err := machine.Explore(st.Options{Schedule: schedule, Storage: func(st.StorageStats) {}})
			f, ok := errors.AsType[*st.Failure](err)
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
			opts st.Options
		}{
			{"checkpoint", st.Options{Seed: 7, Checkpoint: &st.Checkpoint{ID: "history"}}},
			{"verify", st.Options{Verify: true, Storage: func(st.StorageStats) {}}},
			{"verify-entry", st.Options{Verify: true, Reduction: st.ReductionEntry, Storage: func(st.StorageStats) {}}},
			{"verify-order", st.Options{Verify: true, Reduction: st.ReductionPartialOrder, Storage: func(st.StorageStats) {}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := m.Explore(tc.opts)
				f, ok := errors.AsType[*st.Failure](err)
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
					edited.Initial = m.Resume(m.Initial, st.Choice{Actor: 0})
					schedule = "0,1,2,2"
				case "resume":
					edited.Resume = func(s st.ModelState, c st.Choice) st.ModelState { return m.Resume(s, c) }
				case "offer":
					edited.Offer = func(s st.ModelState, id int) (string, int) { return m.Offer(s, id) }
				case "history":
					edited.History = func([]st.Event) []st.WaitEdge { called = true; return nil }
				}
				if change == "resume" {
					_, err := edited.Explore(st.Options{Verify: true, Storage: func(st.StorageStats) {}})
					f, ok := errors.AsType[*st.Failure](err)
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
func pendingSend(s *st.Scenario) {
	ch := make(chan int, 1)
	s.Go("fill", func(*st.Actor) {
//line generated.go:70
		ch <- 1
	})
	s.Go("offer", func(*st.Actor) { ch <- 2 })
	s.Go("fail", func(a *st.Actor) { a.Step("before"); panic("stop") })
}
