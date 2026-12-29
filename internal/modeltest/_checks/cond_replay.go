package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func condFailure[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok {
		t.Fatal(opts, err)
	}
	if opts.Schedule != "" && st.Schedule(f.Path) != opts.Schedule {
		t.Fatal(opts, f.Path)
	}
	if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok && f.Cause != st.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		condFailure(t, m, opts)
	}
	if f := condFailure(t, m, st.Options{Schedule: blockedSSA}); f.Cause != st.Deadlock(0) {
		t.Fatal(f)
	}
	for _, schedule := range awakeSSA {
		f := condFailure(t, m, st.Options{Schedule: schedule})
		if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
			t.Fatal(f)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SharedMemory {
			// Ordinary reads and writes can add steps here.
			for _, r := range []st.Reduction{st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				condFailure(t, m, st.Options{Reduction: r, Verify: true})
			}
			continue
		}
		for _, schedule := range append([]string{blockedSSA}, awakeSSA...) {
			a := condFailure(t, m, st.Options{Schedule: schedule})
			b := condFailure(t, f, st.Options{Schedule: st.Schedule(a.Path)})
			if a.Cause != b.Cause || !slices.Equal(a.Path, b.Path) {
				t.Fatal(cfg, schedule, a, b)
			}
			for _, path := range [][]st.Choice{a.Reproducer(), b.Reproducer()} {
				opts := st.Options{Schedule: st.Schedule(path)}
				x := condFailure(t, m, opts)
				y := condFailure(t, f, opts)
				if x.Cause != y.Cause || !slices.Equal(x.Path, y.Path) {
					t.Fatal(cfg, path, x, y)
				}
			}
		}
	}
}
