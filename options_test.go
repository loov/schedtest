package schedtest

import (
	"errors"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// TestNegativeOptions checks that every engine rejects negative limits with
// an error naming the field instead of treating them inconsistently.
func TestNegativeOptions(t *testing.T) {
	for _, tt := range []struct {
		opts Options
		want string
	}{
		{Options{MaxRuns: -1}, "MaxRuns"},
		{Options{MaxSteps: -1}, "MaxSteps"},
		{Options{Workers: -1}, "Workers"},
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
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	m := twoWriters()
	if mode := m.Explain(Options{Workers: 2}); !strings.Contains(mode, "workers") {
		t.Error(mode)
	}
	if mode := m.Explain(Options{Workers: 2, MaxRuns: 1}); !strings.Contains(mode, "serial") {
		t.Error(mode)
	}
	// A replay ignores the workers.
	if mode := m.Explain(Options{Workers: 4, Schedule: "0,1"}); mode != "single schedule" {
		t.Error(mode)
	}
	runtime.GOMAXPROCS(1)
	if mode := m.Explain(Options{Workers: 2}); !strings.Contains(mode, "serial") {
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
	want, err := m.Explore(Options{})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	got, err := m.Explore(Options{Verify: true, Storage: func(StorageStats) { calls++ }})
	if err != nil || calls != 1 || got != want {
		t.Fatal(calls, got, want, err)
	}
}

// TestIterativeCompleteBeforeBound checks that an iterative search that
// finishes below its bound reports the bound as checked and counts each
// state once.
func TestIterativeCompleteBeforeBound(t *testing.T) {
	want, err := twoWriters().Explore(Options{PreemptionBound: new(10)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := twoWriters().Explore(Options{PreemptionBound: new(10), Iterative: true})
	if err != nil || !got.Complete || !got.BoundComplete || got.States != want.States {
		t.Fatal(got, want, err)
	}
}

// TestWideSeedChoice checks that a seeded search does not expand a wide
// choice into one entry per variant.
func TestWideSeedChoice(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 1 << 20
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return 1 }}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := m.Explore(Options{Seed: 1, MaxRuns: 1}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("allocated %d bytes", n)
	}
}

// TestSeedOrdersSiblings checks that a seed shuffles sibling nodes at the
// same depth independently.
func TestSeedOrdersSiblings(t *testing.T) {
	m := Machine[[3]int]{Actors: 3,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] < 2 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int { s[c.Actor]++; return s }}
	for seed := int64(1); seed <= 32; seed++ {
		// Record the order of the second step below each first step.
		second := map[int][]int{}
		trace := func(p []Choice) {
			first := p[0].Actor
			if len(second[first]) == 0 || second[first][len(second[first])-1] != p[1].Actor {
				second[first] = append(second[first], p[1].Actor)
			}
		}
		if _, err := m.Explore(Options{Seed: seed, Exhaustive: true, Trace: trace}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(second[0], second[1]) {
			return
		}
	}
	t.Fatal("every seed ordered sibling subtrees identically")
}

// TestCommandKeepsSchedule checks that the command's replay flag does not
// replace a schedule the test chose.
func TestCommandKeepsSchedule(t *testing.T) {
	previous, request := *replayFlag, command.Current
	t.Cleanup(func() { *replayFlag, command.Current = previous, request })
	*replayFlag, command.Current = "1,1", command.Request{Reports: t.TempDir()}
	o := Options{Schedule: "0,0"}
	if err := o.defaults(command.Machine); err != nil {
		t.Fatal(err)
	}
	if o.Schedule != "0,0" {
		t.Fatal(o.Schedule)
	}
}

// TestCheckAcceptsTB checks that the interpreted entry points run under a
// benchmark or any other testing.TB.
func TestCheckAcceptsTB(t *testing.T) {
	var tb testing.TB = t
	if st := Check(tb, func(s *Scenario) { s.Go("a", func(*Actor) {}) }, Options{}); !st.Complete {
		t.Fatal(st)
	}
	if st := CheckCase(tb, 1, func(s *Scenario, n int) { s.Go("a", func(*Actor) {}) }, Options{}); !st.Complete {
		t.Fatal(st)
	}
}

// TestVerifyCycleFailure checks that a cyclic machine whose check fails
// reports the failure instead of blaming the cycle.
func TestVerifyCycleFailure(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:  func(s, i int) (string, int) { return "x", 1 },
		Resume: func(s int, c Choice) int { return (s + 1) % 2 },
		Check: func(s int) error {
			if s == 1 {
				return Violation("bad")
			}
			return nil
		}}
	_, err := m.Explore(Options{Verify: true, MaxSteps: 10})
	if f, ok := errors.AsType[*Failure](err); !ok || f.Cause != Violation("bad") {
		t.Fatal(err)
	}
}

// TestValueRejectsNativeOptions checks that options a value machine cannot
// honor fail instead of being ignored.
func TestValueRejectsNativeOptions(t *testing.T) {
	for name, opts := range map[string]Options{
		"exact":         {Exact: true},
		"profile":       {Profile: new(Profile)},
		"cover":         {OnCover: func(Witness) {}},
		"storage":       {Storage: func(StorageStats) {}},
		"replay":        {Exact: true, Schedule: "0"},
		"replay output": {OnCover: func(Witness) {}, Schedule: "0"},
	} {
		if _, err := twoWriters().Explore(opts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestScheduleReports checks that a replay still records the graph and
// reports the storage that the search was asked for.
func TestScheduleReports(t *testing.T) {
	m := twoWriters()
	m.StorageBytes = func() int64 { return 1 }
	m.Terminal = func([2]int) error { return Deadlock(0) }
	graph, stored := new(StateGraph), 0
	_, err := m.Explore(Options{Schedule: "0,1,0,1", Graph: graph, Storage: func(StorageStats) { stored++ }})
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Graph == nil || len(graph.edges) != 4 || stored != 1 {
		t.Fatalf("graph %+v, storage reported %d times: %v", graph, stored, err)
	}
}

// TestOptionTable checks that every option has a row that says where it
// applies. A new option has to be classified before it compiles into a
// search that ignores it.
func TestOptionTable(t *testing.T) {
	typ := reflect.TypeFor[Options]()
	if typ.NumField() != len(optionTable) {
		t.Errorf("%d rows for %d options", len(optionTable), typ.NumField())
	}
	for i := range min(typ.NumField(), len(optionTable)) {
		row := optionTable[i]
		if name := typ.Field(i).Name; row.name != name {
			t.Fatalf("row %d is %q, want %q", i, row.name, name)
		}
		if row.use&(onNative|onValue) == 0 {
			t.Errorf("no runner supports %s", row.name)
		}
	}
	// Changing this makes saved checkpoints useless.
	if got := (Options{MaxSteps: 7, Seed: 3, Coverage: true}).saved(); got != "7/3/true/false/-1/" {
		t.Error(got)
	}
	if got := (Options{PreemptionBound: new(2), Exhaustive: true, TimeLimit: 1, MaxRuns: 9}).saved(); got != "0/0/false/true/2/" {
		t.Error(got)
	}
}
