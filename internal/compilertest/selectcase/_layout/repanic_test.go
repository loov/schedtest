package selectcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

type replacementStep struct {
	label string
	store int32
}

func TestPanicReplacement(t *testing.T) {
	t.Run("NonterminalPanic", func(t *testing.T) {
		checkReplacement(t, NonterminalPanic, snapshot_NonterminalPanic_machineSSA, 1, nil,
			replacementStep{label: "run"}, replacementStep{label: "must run first"})
	})
	t.Run("ReplaceRecovery", func(t *testing.T) {
		checkReplacement(t, ReplaceRecovery, snapshot_ReplaceRecovery_machineSSA, 1, nil, replacementStep{label: "run"})
	})
	t.Run("NestedRecover", func(t *testing.T) {
		checkReplacement(t, NestedRecover, snapshot_NestedRecover_machineSSA, 1, nil, replacementStep{label: "run"})
	})
	t.Run("NilPanic", func(t *testing.T) {
		checkReplacement(t, NilPanic, snapshot_NilPanic_machineSSA, 1, nil, replacementStep{label: "run"})
	})
	t.Run("NilAfterCleanup", func(t *testing.T) {
		checkReplacement(t, NilAfterCleanup, snapshot_NilAfterCleanup_machineSSA, 1,
			func(s snapshot_NilAfterCleanup_worldSSA) int32 { return s.Shared.X0 },
			replacementStep{"run", 0}, replacementStep{"before", 0}, replacementStep{"atomic.StoreInt32", 1})
	})
	t.Run("Replacement", func(t *testing.T) {
		checkReplacement(t, Replacement, snapshot_Replacement_machineSSA, 4,
			func(s snapshot_Replacement_worldSSA) int32 { return s.Shared.X0 },
			replacementStep{"run", 0}, replacementStep{"exit", 0},
			replacementStep{"atomic.StoreInt32", 2}, replacementStep{"atomic.StoreInt32", 1})
	})
}

func replacementExit[S comparable](t *testing.T, m schedtest.Machine[S], exit int, steps []replacementStep, load func(S) int32) *schedtest.Failure {
	t.Helper()
	s := m.Initial
	var path []schedtest.Choice
	for i, step := range steps {
		got, n := m.Offer(s, 0)
		c := schedtest.Choice{Label: step.label}
		if i == 1 {
			c.Variant = exit
		}
		if got != step.label || n <= c.Variant || m.Check(s) != nil {
			t.Fatal(exit, got, n, s)
		}
		path = append(path, c)
		s = m.Resume(s, c)
		if load != nil && load(s) != step.store {
			t.Fatal(exit, i, s)
		}
	}
	if _, n := m.Offer(s, 0); n != 0 {
		t.Fatal(exit, n, s)
	}
	_, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !slices.Equal(f.Path, path) || f.Cause != m.Check(s) {
		t.Fatal(exit, err, s)
	}
	if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok {
		t.Fatal(f)
	}
	return f
}

func checkReplacement[S comparable](t *testing.T, setup fixturetest.Setup, fixed func() schedtest.Machine[S], variants int, load func(S) int32, steps ...replacementStep) {
	t.Helper()
	m := fixed()
	want := replacementExit(t, m, 0, steps, load)
	for v := 1; v < variants; v++ {
		if got := replacementExit(t, m, v, steps, load); got.Cause != want.Cause {
			t.Fatal(got, want)
		}
	}
	for _, opts := range []schedtest.Options{{Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionEntry, Verify: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		_, err := m.Explore(opts)
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || f.Cause != want.Cause {
			t.Fatal(opts, err)
		}
	}

	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		ref, err := schedtest.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		for v := range variants {
			want := replacementExit(t, ref, v, steps, nil)
			got := replacementExit(t, fixed(), v, steps, load)
			if want.Cause != got.Cause || !slices.Equal(want.Path, got.Path) {
				t.Fatal(want, got)
			}
		}
	}
	// The shared-memory model may insert access steps on the way
	// to the same replacement. Its final panic must survive reduction.
	ref, err := schedtest.ManagedFixture(schedtest.ModelConfig{SharedMemory: true}, setup)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		_, err = ref.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
		got, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || got.Cause != want.Cause {
			t.Fatal(r, got, err)
		}
	}
}
