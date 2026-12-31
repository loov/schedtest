//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

// The driver runs each half in a separate process. Construct machines
// inside the checks so selecting one never initializes the other.
type probeChecks struct {
	check, compare func(*testing.T)
}

func progressOptions(stutter bool) schedtest.Options {
	if !stutter {
		return schedtest.Options{}
	}
	// The second actor must finish before the first can stutter.
	fair := func(c schedtest.Choice) bool { return c.Actor == 1 }
	return schedtest.Options{Stutter: true, FairActions: []schedtest.Action{fair}}
}

func unmet(t *testing.T, m explorable, opts schedtest.Options) []schedtest.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	p, progress := errors.AsType[schedtest.ProgressError](err)
	if !ok || !progress || p.CycleStart != -1 {
		t.Fatal(opts, err)
	}
	return f.Path
}

func probeProgress[S comparable](pair fixturetest.Machine[S], stutter bool) probeChecks {
	check := func(t *testing.T) {
		m := pair.Snapshot()
		opts := progressOptions(stutter)
		path := unmet(t, m, opts)
		if opts.Stutter && (len(path) < 2 || path[len(path)-1].Actor != 1) {
			t.Fatal(path)
		}
		opts.Schedule = schedtest.Schedule(path)
		unmet(t, m, opts)
	}

	compare := func(t *testing.T) {
		m := pair.Snapshot()
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
			ref, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(cfg, err)
			}
			path := unmet(t, ref, progressOptions(stutter))
			if cfg.SharedMemory {
				continue
			}
			for _, schedule := range [][]schedtest.Choice{path, unmet(t, m, progressOptions(stutter))} {
				opts := progressOptions(stutter)
				opts.Schedule = schedtest.Schedule(schedule)
				if !slices.Equal(unmet(t, m, opts), unmet(t, ref, opts)) {
					t.Fatal(cfg, opts)
				}
			}
		}
	}
	return probeChecks{check, compare}
}

func probeReadOnly[S comparable](fixed func() schedtest.Machine[S], misuse string) func(*testing.T) {
	return func(t *testing.T) {
		m := fixed()
		if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), misuse) {
			t.Fatal(err)
		}
	}
}

func probeEventually[S comparable](fixed func(int) (schedtest.Machine[S], error)) func(*testing.T) {
	return func(t *testing.T) {
		for target := 0; target <= 3; target++ {
			m, err := fixed(target)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if target <= 2 {
				if err != nil {
					t.Fatal(target, err)
				}
				continue
			}
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok {
				t.Fatal(target, err)
			}
			_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Path)})
			if p, ok := errors.AsType[schedtest.ProgressError](err); !ok || p.CycleStart != -1 {
				t.Fatal(target, err)
			}
		}
	}
}
