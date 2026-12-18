package schedtest

import (
	"strings"
	"testing"
	"time"
)

// TestNegativeOptions checks that every engine rejects negative limits with
// an error naming the field instead of treating them inconsistently.
func TestNegativeOptions(t *testing.T) {
	for _, tt := range []struct {
		opts Options
		want string
	}{
		{Options{MaxRuns: -1}, "MaxRuns"},
		{Options{ExpectedStates: -1, Reduction: ReductionDynamicOrder}, "ExpectedStates"},
		{Options{TimeLimit: -time.Second}, "TimeLimit"},
		{Options{PreemptionBound: new(-1)}, "PreemptionBound"},
		{Options{MaxBytes: -1}, "MaxBytes"},
	} {
		if _, err := twoWriters().Explore(tt.opts); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("value %+v: %v", tt.opts, err)
		}
		if mode := twoWriters().Explain(tt.opts); !strings.Contains(mode, tt.want) {
			t.Errorf("explain %+v: %s", tt.opts, mode)
		}
		_, err := Explore(t, func(s *Scenario) { s.Go("a", func(a *Actor) { a.Step("x") }) }, tt.opts)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("native %+v: %v", tt.opts, err)
		}
	}
}

// TestExplainWorkers checks that Explain reports parallel workers and the
// serial fallback for a path limit.
func TestExplainWorkers(t *testing.T) {
	m := twoWriters()
	if mode := m.Explain(Options{Workers: 2}); !strings.Contains(mode, "workers") {
		t.Error(mode)
	}
	if mode := m.Explain(Options{Workers: 2, MaxRuns: 1}); !strings.Contains(mode, "serial") {
		t.Error(mode)
	}
}

// TestVerifyTransitionChecks checks that verification skips reductions that
// cannot run with transition checks instead of reporting a mismatch.
func TestVerifyTransitionChecks(t *testing.T) {
	m := twoWriters()
	m.CheckTransition = func(a [2]int, c Choice, b [2]int) error { return nil }
	if st, err := m.Explore(Options{Verify: true}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
}

// TestVerifyCycle checks that verification names a cyclic state space as the
// reason the exhaustive reference failed.
func TestVerifyCycle(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:  func(s, i int) (string, int) { return "x", 1 },
		Resume: func(s int, c Choice) int { return (s + 1) % 2 }}
	_, err := m.Explore(Options{Verify: true, MaxSteps: 10})
	if err == nil || !strings.Contains(err.Error(), "acyclic") {
		t.Fatal(err)
	}
}

// TestVerifyStorageOnce checks that the storage callback reports only the
// selected search, not the reference or the extra reductions.
func TestVerifyStorageOnce(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	m.StorageBytes = func() int64 { return 0 }
	calls := 0
	if _, err := m.Explore(Options{Verify: true, Storage: func(StorageStats) { calls++ }}); err != nil || calls != 1 {
		t.Fatal(calls, err)
	}
}
