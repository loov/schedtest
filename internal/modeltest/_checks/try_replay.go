package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func held[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[st.Violation](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		held(t, m, opts)
	}
	// Moving just the unlock before the try lets the second actor
	// acquire the mutex, so it leaves busy false.
	held(t, m, st.Options{Schedule: "0,0,0,1,1,1,0,1,0"})
	if _, err := m.Explore(st.Options{Schedule: "0,0,0,1,1,0,1,0"}); err != nil {
		t.Fatal(err)
	}
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SharedMemory {
			// Writing the assertion arguments adds an extra step.
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				held(t, ref, st.Options{Reduction: r, Verify: r != st.ReductionNone})
			}
			continue
		}
		for _, f := range []*st.Failure{held(t, m, st.Options{}), held(t, ref, st.Options{})} {
			for _, path := range [][]st.Choice{f.Path, f.Reproducer()} {
				opts := st.Options{Schedule: st.Schedule(path)}
				a := held(t, m, opts)
				b := held(t, ref, opts)
				if a.Cause != b.Cause || !slices.Equal(path, a.Path) || !slices.Equal(path, b.Path) {
					t.Fatal(cfg, path, a, b)
				}
			}
		}
	}
}
