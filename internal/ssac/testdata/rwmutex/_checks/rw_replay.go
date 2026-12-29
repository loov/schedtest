package rwmutex

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func blocked[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || f.Cause != st.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		f := blocked(t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		for i := range m.Actors {
			if _, n := m.Offer(s, i); n != 0 {
				t.Fatal(f.Path, i, n)
			}
		}
		if m.Terminal(s) != f.Cause {
			t.Fatal(f.Path, s)
		}
	}
	// The writer arrives while the first read lock is held. The reader
	// can take its second lock until the writer announces itself.
	if _, err := m.Explore(st.Options{Schedule: "0,0,1,0,0,1"}); err != nil {
		t.Fatal(err)
	}
	blocked(t, m, st.Options{Schedule: "0,0,1,1,0"})
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []*st.Failure{blocked(t, m, st.Options{}), blocked(t, ref, st.Options{})} {
			for _, path := range [][]st.Choice{f.Path, f.Reproducer()} {
				opts := st.Options{Schedule: st.Schedule(path)}
				a := blocked(t, m, opts)
				b := blocked(t, ref, opts)
				if !slices.Equal(path, a.Path) || !slices.Equal(path, b.Path) {
					t.Fatal(cfg, path, a.Path, b.Path)
				}
			}
		}
	}
}
