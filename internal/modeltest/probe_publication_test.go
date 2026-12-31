//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func checkMutation(t *testing.T, m explorable, broken, model, deadlock bool) {
	t.Helper()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionEntry, Verify: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		if opts.Compact && model {
			continue // Compact requires a journal.
		}
		stats, err := m.Explore(opts)
		if !broken {
			if err != nil || !stats.Complete {
				t.Fatal(opts, stats, err)
			}
			continue
		}
		var f *schedtest.Failure
		var p schedtest.ModelPanic
		if !errors.As(err, &f) || deadlock && f.Cause != schedtest.Deadlock(0) || !deadlock && !errors.As(f.Cause, &p) {
			t.Fatal(opts, err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Path)})
		var replay *schedtest.Failure
		if !errors.As(err, &replay) || replay.Cause != f.Cause || !slices.Equal(f.Path, replay.Path) {
			t.Fatal(f, err)
		}
	}
}

func probePublication[S comparable](fixed func(bool) (schedtest.Machine[S], error), setup func(*schedtest.Scenario, bool), deadlock bool) probeChecks {
	check := func(t *testing.T) {
		for _, broken := range []bool{false, true} {
			m, err := fixed(broken)
			if err != nil {
				t.Fatal(err)
			}
			checkMutation(t, m, broken, false, deadlock)
		}
	}

	compare := func(t *testing.T) {
		for _, broken := range []bool{false, true} {
			f, err := fixed(broken)
			if err != nil {
				t.Fatal(err)
			}
			for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
				m, err := cfg.CompileCase(broken, setup)
				if err != nil {
					t.Fatal(err)
				}
				if m.Actors != f.Actors {
					t.Fatal(m.Actors, f.Actors)
				}
				// SharedMemory also parks on ordinary reads of the case
				// parameter. Check outcomes and replay on its own schedules.
				if cfg.SharedMemory {
					checkMutation(t, m, broken, true, deadlock)
					continue
				}
				if broken {
					crossReplay(t, m.Explore, f.Explore)
					crossReplay(t, f.Explore, m.Explore)
				}
				var walk func(schedtest.ModelState, S, []schedtest.Choice)
				walk = func(a schedtest.ModelState, b S, path []schedtest.Choice) {
					want := m.Check(a)
					var got error
					if f.Check != nil {
						got = f.Check(b)
					}
					if want != got {
						t.Fatal(cfg, path, want, got)
					}
					if want != nil {
						return
					}
					leaf := true
					for i := range m.Actors {
						label, n := m.Offer(a, i)
						name, k := f.Offer(b, i)
						want := label
						if m.Unstarted(a, i) {
							want = schedtest.EntryLabel(schedtest.Machine[schedtest.ModelState](m), a, i)
						}
						if n != k || n > 0 && want != name {
							t.Fatal(cfg, path, i, want, n, name, k)
						}
						for v := range n {
							c := schedtest.Choice{Actor: i, Label: label, Variant: v}
							leaf = false
							after := m.Resume(a, c)
							c.Label = name
							walk(after, f.Resume(b, c), append(path, c))
						}
					}
					if leaf {
						var want, got error
						if m.Terminal != nil {
							want = m.Terminal(a)
						}
						if f.Terminal != nil {
							got = f.Terminal(b)
						}
						if want != got || want != nil && !(deadlock && broken) {
							t.Fatal(cfg, path, want, got)
						}
					}
				}
				walk(m.Initial, f.Initial, nil)
			}
		}
	}

	// Schedules encode actor and variant. The replay labels for individual
	// group members can differ between machines.
	return probeChecks{check, compare}
}

func crossReplay(t *testing.T, search, replay func(schedtest.Options) (schedtest.Stats, error)) {
	t.Helper()
	_, err := search(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	for _, path := range [][]schedtest.Choice{f.Path, f.Reproducer()} {
		schedule := schedtest.Schedule(path)
		_, err = replay(schedtest.Options{Schedule: schedule})
		var r *schedtest.Failure
		if schedule == "" || !errors.As(err, &r) || r.Cause != f.Cause || schedtest.Schedule(r.Path) != schedule {
			t.Fatal(schedule, f, err)
		}
	}
}
