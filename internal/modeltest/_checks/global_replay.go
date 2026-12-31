package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func firstAttempt[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Path) != 1 {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[schedtest.Violation](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		f := firstAttempt(t, m, opts)
		if m.Initial.Shared.X0 != 0 || m.Resume(m.Initial, f.Path[0]).Shared.X0 != 1 || nativeAttempts != 0 {
			t.Fatal("wrong counter or host write")
		}
	}
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		a := firstAttempt(t, ref, schedtest.Options{})
		b := firstAttempt(t, m, schedtest.Options{Schedule: schedtest.Schedule(a.Path)})
		c := firstAttempt(t, ref, schedtest.Options{Schedule: schedtest.Schedule(b.Path)})
		if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
			t.Fatal(a, b, c)
		}
	}
}
