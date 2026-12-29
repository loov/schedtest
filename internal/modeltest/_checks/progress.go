package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func progressOptions() st.Options {
	if !stutterSSA {
		return st.Options{}
	}
	// The second actor must finish before the first can stutter.
	fair := func(c st.Choice) bool { return c.Actor == 1 }
	return st.Options{Stutter: true, FairActions: []st.Action{fair}}
}

func unmet[S comparable](t *testing.T, m st.Machine[S], opts st.Options) []st.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	p, progress := errors.AsType[st.ProgressError](err)
	if !ok || !progress || p.CycleStart != -1 {
		t.Fatal(opts, err)
	}
	return f.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	opts := progressOptions()
	path := unmet(t, m, opts)
	if opts.Stutter && (len(path) < 2 || path[len(path)-1].Actor != 1) {
		t.Fatal(path)
	}
	opts.Schedule = st.Schedule(path)
	unmet(t, m, opts)
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(cfg, err)
		}
		path := unmet(t, ref, progressOptions())
		if cfg.SharedMemory {
			continue
		}
		for _, schedule := range [][]st.Choice{path, unmet(t, m, progressOptions())} {
			opts := progressOptions()
			opts.Schedule = st.Schedule(schedule)
			if !slices.Equal(unmet(t, m, opts), unmet(t, ref, opts)) {
				t.Fatal(cfg, opts)
			}
		}
	}
}
