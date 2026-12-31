//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
)

func checkMutation[S comparable](t *testing.T, m machine.Machine[S], broken, model, deadlock bool) {
	t.Helper()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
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
		var f *st.Failure
		var p st.ModelPanic
		if !errors.As(err, &f) || deadlock && f.Cause != st.Deadlock(0) || !deadlock && !errors.As(f.Cause, &p) {
			t.Fatal(opts, err)
		}
		_, err = m.Explore(st.Options{Schedule: st.Schedule(f.Path)})
		var replay *st.Failure
		if !errors.As(err, &replay) || replay.Cause != f.Cause || !slices.Equal(f.Path, replay.Path) {
			t.Fatal(f, err)
		}
	}
}

func probePublication[S comparable](fixed func(bool) (machine.Machine[S], error), setup func(*st.Scenario, bool), deadlock bool) probeChecks {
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
			for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
				m, err := st.CompileCaseWithConfig(cfg, broken, setup)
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
				var walk func(st.ModelState, S, []st.Choice)
				walk = func(a st.ModelState, b S, path []st.Choice) {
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
							want = st.EntryLabel(m, a, i)
						}
						if n != k || n > 0 && want != name {
							t.Fatal(cfg, path, i, want, n, name, k)
						}
						for v := range n {
							c := st.Choice{Actor: i, Label: label, Variant: v}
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

func crossReplay(t *testing.T, search, replay func(st.Options) (st.Stats, error)) {
	t.Helper()
	_, err := search(st.Options{})
	var f *st.Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	for _, path := range [][]st.Choice{f.Path, f.Reproducer()} {
		schedule := st.Schedule(path)
		_, err = replay(st.Options{Schedule: schedule})
		var r *st.Failure
		if schedule == "" || !errors.As(err, &r) || r.Cause != f.Cause || st.Schedule(r.Path) != schedule {
			t.Fatal(schedule, f, err)
		}
	}
}
