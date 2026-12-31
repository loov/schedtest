package search

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search/visited"
)

// TestMachineLimits checks run limits, failure paths and termination on a
// repeated state.
func TestMachineLimits(t *testing.T) {
	m := Machine[int]{
		Actors: 1,
		Offer: func(n, i int) (string, int) {
			if n == 0 {
				return "pick", 2
			}
			return "", 0
		},
		Resume: func(n int, c Choice) int { return c.Variant + 1 },
	}
	for _, limit := range []int{1, 2} {
		stats := m.Search(t, Options{MaxRuns: limit, MaxSteps: 1})
		if stats.Runs != limit || stats.Complete != (limit == 2) {
			t.Fatal(stats)
		}
	}
	m.Check = func(n int) error {
		if n == 2 {
			return fmt.Errorf("two")
		}
		return nil
	}
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "path 2: two\nsteps: 0:pick/1") {
		t.Fatal(err)
	}
	m.Check = nil
	m.Offer = func(n, i int) (string, int) { return "loop", 1 }
	stats := m.Search(t, Options{})
	if stats.States != 1 || stats.Steps != 2 || !stats.Complete {
		t.Fatal(stats)
	}
	// The initial state counts once a step returns to it, and is expanded
	// again then.
	m.Resume = func(n int, c Choice) int { return 1 - n }
	stats = m.Search(t, Options{})
	if stats.States != 2 || stats.Steps != 3 || !stats.Complete {
		t.Fatal(stats)
	}
	m.Resume = func(n int, c Choice) int { return c.Variant + 1 }
	if _, err := m.Explore(Options{MaxSteps: 1}); err == nil {
		t.Fatal("missing limit")
	}
}

// TestMachineRejectsSharedReferences rejects a pointer that would let one
// copied state change another.
func TestMachineRejectsSharedReferences(t *testing.T) {
	// state contains a pointer that a shallow copy would share.
	type inner struct{ Pointer *int }
	type state struct{ Rows [2]inner }
	m := Machine[state]{
		Actors: 1,
		Offer:  func(state, int) (string, int) { return "", 0 },
		Resume: func(s state, _ Choice) state { return s },
	}
	want := "schedtest: unsupported snapshot type *int in field Rows[].Pointer"
	if _, err := m.Explore(Options{}); err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}
func TestSnapshotArrayPaths(t *testing.T) {
	matrix := reflect.TypeFor[[3][2][2]int]()
	if n := testing.AllocsPerRun(100, func() {
		if err := checkValue(matrix); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("valid array built a diagnostic path: %g allocations", n)
	}
	type row struct{ Pointer *int }
	type state struct{ Matrix [3][2]row }
	path, bad := unsupportedField(reflect.TypeFor[state]())
	if path != "Matrix[][].Pointer" || bad != reflect.TypeFor[*int]() {
		t.Fatalf("got %q, %v", path, bad)
	}
}

// TestMachineFailingTrace checks the recorded path when a transition panics or
// a check fails.
func TestMachineFailingTrace(t *testing.T) {
	for _, panics := range []bool{false, true} {
		m := Machine[int]{
			Actors: 1,
			Offer: func(n, i int) (string, int) {
				if n == 0 {
					return "pick", 2
				}
				return "", 0
			},
			Resume: func(n int, c Choice) int {
				if panics && c.Variant == 1 {
					panic("bad pick")
				}
				return c.Variant + 1
			},
			Check: func(n int) error {
				if n == 2 {
					return fmt.Errorf("bad pick")
				}
				return nil
			},
		}
		var paths [][]Choice
		_, err := m.Explore(Options{Trace: func(p []Choice) { paths = append(paths, p) }})
		if err == nil || fmt.Sprint(paths) != "[[0:pick/0] [0:pick/1]]" {
			t.Fatal(paths, err)
		}
	}
}
func TestTransitionBeforeMerge(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "move", 2
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return 1 },
		CheckTransition: func(before int, c Choice, after int) error {
			if before == 0 && c.Variant == 1 && after == 1 {
				return Violation("second edge")
			}
			return nil
		},
	}
	for _, opts := range []Options{{}, {Seed: 1}, {Schedule: "0.1"}, {Workers: 2}} {
		if _, err := m.Explore(opts); err == nil || !strings.Contains(err.Error(), "second edge") {
			t.Fatal(err)
		}
	}
}

// TestClaimSeenOnResume checks that a machine whose snapshots are path
// depths decides visits through seenOnResume. Two branches reach depth 1
// in different states, so the depth alone must not prune the second.
func TestClaimSeenOnResume(t *testing.T) {
	m := Machine[int]{bind: Bindings[int]{StateID: func(d int) uint32 { return uint32(d) },
		LaneWalk: LaneWalk[int]{SeenOnResume: func(int) bool { return false }}},
	}
	x := traversal[int]{machine: m, copies: visited.NewCopies[int](0)}
	for range 2 {
		if _, _, known := x.claim(1, 0); known {
			t.Fatal("pruned a new state by its depth")
		}
	}
	x = traversal[int]{machine: m, ids: visited.NewIDs()}
	for range 2 {
		if _, _, known := x.claim(1, 0); known {
			t.Fatal("pruned a new state by its depth ID")
		}
	}
}

// TestEntryReductionWithoutCheck checks that the entry stability wrapper
// works on a machine with no Check of its own.
func TestEntryReductionWithoutCheck(t *testing.T) {
	m := Machine[int]{bind: Bindings[int]{Entry: func(Machine[int]) ([]Choice, func(int) bool) {
		return nil, func(int) bool { return true }
	}},
		Actors: 1,
		Offer: func(n, _ int) (string, int) {
			if n == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(n int, _ Choice) int { return n + 1 },
	}
	if _, err := m.Explore(Options{Reduction: ReductionEntry}); err != nil {
		t.Fatal(err)
	}
}

// TestStorageReport checks that Storage hears about each search exactly
// once and not at all when the options are rejected.
func TestStorageReport(t *testing.T) {
	m := twoWriters()
	m.StorageBytes = func() int64 { return 2 }
	for _, tc := range []struct {
		opts  Options
		calls int
	}{
		{Options{}, 1},
		{Options{Verify: true}, 1},
		{Options{MaxBytes: 1}, 1},
		{Options{Iterative: true, PreemptionBound: new(2)}, 1},
		{Options{Schedule: "not a schedule"}, 0},
		{Options{Graph: &StateGraph{Limit: -1}}, 0},
		{Options{Checkpoint: &Checkpoint{}}, 0},
	} {
		calls := 0
		tc.opts.Storage = func(StorageStats) { calls++ }
		m.Explore(tc.opts)
		if calls != tc.calls {
			t.Errorf("%+v: %d reports, want %d", tc.opts, calls, tc.calls)
		}
	}
	cp := &Checkpoint{ID: "storage"}
	if _, err := m.Explore(Options{Checkpoint: cp}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err := m.Explore(Options{Checkpoint: cp, MaxSteps: 7, Storage: func(StorageStats) { calls++ }})
	if err == nil || calls != 0 {
		t.Errorf("changed checkpoint configuration: %d reports, err %v", calls, err)
	}
}

// A speculative walk that invalidates its own reduction still spent the
// steps and completed paths that preceded the conflict.
func TestReductionRetryStats(t *testing.T) {
	for _, reduction := range []Reduction{ReductionEntry, ReductionPartialOrder} {
		for _, fail := range []bool{false, true} {
			m := Machine[int]{bind: Bindings[int]{Entry: func(Machine[int]) ([]Choice, func(int) bool) { return nil, func(n int) bool { return n != 2 } },
				WalkFactory: func(m Machine[int]) Machine[int] { return m },
				LaneWalk: LaneWalk[int]{StartTogether: func() bool { return true },
					StartConflict: func() bool { return true }},
				Untested: true},
				Actors: 1,
				Offer: func(n, _ int) (string, int) {
					if n == 0 {
						return "pick", 2
					}
					return "", 0
				},
				Resume: func(_ int, c Choice) int { return c.Variant + 1 },
				Check: func(n int) error {
					if fail && n == 2 {
						return fmt.Errorf("second variant")
					}
					return nil
				},
				Canonical: func(n int) int { return n },
			}
			st, err := m.Explore(Options{Reduction: reduction, Symmetry: reduction == ReductionPartialOrder})
			if st.Steps != 4 || st.Complete == fail || (err != nil) != fail {
				t.Errorf("reduction %v, fail %t: %+v %v", reduction, fail, st, err)
			}
			wantRuns := 4
			if reduction == ReductionEntry || fail {
				// Only the first variant completed before the conflict.
				wantRuns = 3
			}
			if st.Runs != wantRuns {
				t.Errorf("reduction %v: %+v", reduction, st)
			}
			if fail {
				if f, ok := Find[*Failure](err); !ok || f.Run != 3 {
					t.Errorf("reduction %v: want failure on third run, got %+v %v", reduction, st, err)
				}
			}
		}
	}
}
