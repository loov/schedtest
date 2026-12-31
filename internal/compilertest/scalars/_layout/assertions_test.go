package scalars

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func violation[S comparable](t *testing.T, m st.Machine[S], opts st.Options) (st.Violation, []st.Choice) {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok {
		t.Fatalf("%+v: expected failure, got %v", opts, err)
	}
	v, ok := errors.AsType[st.Violation](f.Cause)
	if !ok {
		t.Fatalf("%+v: expected violation, got %v", opts, f.Cause)
	}
	return v, f.Path
}

func checkMessage[S comparable](t *testing.T, m st.Machine[S], opts st.Options, message string) (st.Violation, []st.Choice) {
	t.Helper()
	v, path := violation(t, m, opts)
	if !strings.HasSuffix(string(v), ": "+message) {
		t.Fatalf("%+v: got %q, want message %q", opts, v, message)
	}
	return v, path
}

// Replay the managed path on the typed layout. The text includes the
// source position, which must agree as well as the formatted message.
func compareReplay[S comparable](t *testing.T, setup fixturetest.Setup, fixed st.Machine[S], schedule string) {
	t.Helper()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := st.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		want, path := violation(t, m, st.Options{Schedule: schedule})
		got, steps := violation(t, fixed, st.Options{Schedule: st.Schedule(path)})
		if got != want || !slices.Equal(steps, path) {
			t.Fatal(schedule, cfg.Mode, got, steps, want, path)
		}
	}
}

func TestAssert(t *testing.T) {
	m := snapshot_Assert_machineSSA()
	for _, opts := range []st.Options{
		{}, {Compact: true, Audit: true}, {Exhaustive: true},
		{Reduction: st.ReductionPartialOrder, Verify: true},
		{Reduction: st.ReductionDynamicOrder, Verify: true},
		{Reduction: st.ReductionDPOR, Verify: true},
	} {
		violation(t, m, opts)
	}
	if _, err := m.Explore(st.Options{Schedule: "0,0"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		schedule, message string
		count             int
	}{
		{"0,0.1", "", 0},
		{"0,0.2", "count 2 9223372036854775808 false", 2},
		{"0,0.3,0", "prior=1 byte=int8 ready=true %", 1},
	} {
		t.Run(tc.schedule, func(t *testing.T) {
			v, path := checkMessage(t, m, st.Options{Schedule: tc.schedule}, tc.message)
			s := m.Initial
			for _, c := range path {
				s = m.Resume(s, c)
			}
			if s.Shared.X0 != tc.count || m.Check(s) != v {
				t.Fatal(path, s)
			}
			compareReplay(t, Assert, m, tc.schedule)
		})
	}
}

func TestFormatPause(t *testing.T) {
	m := snapshot_FormatPause_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Verify: true}} {
		violation(t, m, opts)
	}
	for _, tc := range []struct{ schedule, message string }{
		{"0,0,0,0", "0 true \"á🦦\\x00\""},
		{"0,0.1,0,0", "got 1 true \"á🦦\\x00\" 3"},
	} {
		t.Run(tc.schedule, func(t *testing.T) {
			checkMessage(t, m, st.Options{Schedule: tc.schedule}, tc.message)
			compareReplay(t, FormatPause, m, tc.schedule)
		})
	}
}

func checkHelperAssertion[S comparable](t *testing.T, setup fixturetest.Setup, fixed func() st.Machine[S], message string) {
	t.Helper()
	got, path := checkMessage(t, fixed(), st.Options{}, message)
	for _, opts := range []st.Options{
		{Compact: true, Audit: true}, {Exhaustive: true},
		{Reduction: st.ReductionDPOR, Verify: true},
	} {
		checkMessage(t, fixed(), opts, message)
	}
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}} {
		m, err := st.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		want, steps := checkMessage(t, m, st.Options{}, message)
		if got != want || !slices.Equal(path, steps) {
			t.Fatal(cfg.Mode, got, path, want, steps)
		}
	}
}

func TestHelperArg(t *testing.T) {
	checkHelperAssertion(t, HelperArg, snapshot_HelperArg_machineSSA, "inside helper")
}

func TestNamedAssertion(t *testing.T) {
	checkHelperAssertion(t, NamedAssertion, snapshot_NamedAssertion_machineSSA, "scalars.code -1 -1 true")
}

func TestDurationAssertion(t *testing.T) {
	checkHelperAssertion(t, DurationAssertion, snapshot_DurationAssertion_machineSSA, "time.Duration 3 3")
}

func TestHelperValues(t *testing.T) {
	checkHelperAssertion(t, HelperValues, snapshot_HelperValues_machineSSA, "n=3 prior=7 ready=true")
}
