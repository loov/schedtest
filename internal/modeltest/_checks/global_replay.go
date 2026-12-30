package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func firstAttempt[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || len(f.Path) != 1 {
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
		f := firstAttempt(t, m, opts)
		if m.Initial.Shared.X0 != 0 || m.Resume(m.Initial, f.Path[0]).Shared.X0 != 1 || nativeAttempts != 0 {
			t.Fatal("wrong counter or host write")
		}
	}
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		a := firstAttempt(t, ref, st.Options{})
		b := firstAttempt(t, m, st.Options{Schedule: st.Schedule(a.Path)})
		c := firstAttempt(t, ref, st.Options{Schedule: st.Schedule(b.Path)})
		if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
			t.Fatal(a, b, c)
		}
	}
}
