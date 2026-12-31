package search

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
)

// block limits the benchmark to fixed-size byte arrays with comparable values.
type block interface {
	[1]byte | [8]byte | [16]byte | [32]byte | [64]byte | [128]byte | [256]byte | [512]byte
}

// workload tracks eight blocks and which actors have applied their updates.
type workload[B block] struct {
	Data [8]B
	Done [8]bool
}

// workloadMachine gives each actor a private block or a common set of blocks.
// The completed actors determine the state in either case.
func workloadMachine[B block](actors, writes int) Machine[workload[B]] {
	offer := func(s *workload[B], id int) (string, int) {
		if s.Done[id] {
			return "", 0
		}
		return "write", 1
	}
	access := func(s *workload[B], id int) Access {
		if writes > 1 {
			mask := uint64(1<<writes) - 1
			return Access{Read: mask, Write: mask}
		}
		return Access{Read: 1 << id, Write: 1 << id}
	}
	apply := func(s *workload[B], c Choice) {
		if writes > 1 {
			for i := range writes {
				s.Data[i][0]++
			}
		} else {
			s.Data[c.Actor][0]++
		}
		s.Done[c.Actor] = true
	}
	return Machine[workload[B]]{
		Actors: actors,
		Offer:  func(s workload[B], id int) (string, int) { return offer(&s, id) },
		Access: func(s workload[B], id int) Access { return access(&s, id) },
		Resume: func(s workload[B], c Choice) workload[B] { apply(&s, c); return s },
		Mutation: &Mutation[workload[B]]{
			WritePercent: (100*writes + 7) / 8,
			Bind: func(j *Journal, s *workload[B]) {
				for i := range s.Data {
					TrackPart(j, &s.Data[i])
				}
				for i := range actors {
					TrackPart(j, &s.Done[i])
				}
			},
			Offer: offer, Access: access, Apply: apply,
		},
	}
}

// benchmarkWorkload measures search strategies at a fixed block size across
// different write patterns.
func benchmarkWorkload[B block](b *testing.B) {
	for _, actors := range []int{2, 5, 8} {
		for _, writes := range []int{1, 4, 8} {
			m := workloadMachine[B](actors, writes)
			name := fmt.Sprintf("%dB/%dactors/%dwrites", reflect.TypeOf(m.Initial).Size(), actors, writes)
			for _, mode := range []string{"copy", "partial", "compact", "auto"} {
				b.Run(name+"/"+mode, func(b *testing.B) {
					o := Options{Auto: mode == "auto", Compact: mode == "compact"}
					if mode == "partial" {
						o.Reduction = ReductionPartialOrder
					}
					b.ReportAllocs()
					for b.Loop() {
						if _, err := m.Explore(o); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}

// BenchmarkSearchModes varies the amount of data a step can touch or copy.
func BenchmarkSearchModes(b *testing.B) {
	benchmarkWorkload[[1]byte](b)
	benchmarkWorkload[[8]byte](b)
	benchmarkWorkload[[16]byte](b)
	benchmarkWorkload[[32]byte](b)
	benchmarkWorkload[[64]byte](b)
	benchmarkWorkload[[128]byte](b)
	benchmarkWorkload[[256]byte](b)
	benchmarkWorkload[[512]byte](b)
}

// TestAutoWorkload checks which search strategy the planner selects for each
// write pattern.
func TestAutoWorkload(t *testing.T) {
	checkMode(t, workloadMachine[[32]byte](8, 1), "partial order")
	checkMode(t, workloadMachine[[128]byte](2, 1), "partial order")
	checkMode(t, workloadMachine[[128]byte](8, 1), "compact")
	checkMode(t, workloadMachine[[128]byte](8, 8), "copied")
	checkMode(t, workloadMachine[[512]byte](8, 8), "compact")
	// Partial order runs a timed machine without ClockAccess.
	timed := workloadMachine[[32]byte](8, 1)
	timed.Delay = func(workload[[32]byte]) time.Duration { return 0 }
	checkMode(t, timed, "partial order")
}

// TestAutoTimed checks that the partial order search that Auto selects for a
// timed machine without ClockAccess reaches every state of a full search.
func TestAutoTimed(t *testing.T) {
	m := workloadMachine[[32]byte](4, 1)
	const clock = 7
	m.Delay = func(s workload[[32]byte]) time.Duration {
		if s.Data[clock][0] != 0 {
			return 0
		}
		return time.Second
	}
	// The clock reads what every actor writes, and actors read the clock,
	// so no order of the clock and an actor may be skipped.
	step := m.Resume
	m.Resume = func(s workload[[32]byte], c Choice) workload[[32]byte] {
		if c.Actor < 0 {
			s.Data[clock] = [32]byte{1}
			for i := range m.Actors {
				s.Data[clock][i+1] = s.Data[i][0]
			}
			return s
		}
		s = step(s, c)
		s.Data[c.Actor][1] = s.Data[clock][0]
		return s
	}
	access := m.Access
	m.Access = func(s workload[[32]byte], id int) Access {
		a := access(s, id)
		a.Read |= 1 << clock
		return a
	}
	m.Mutation = nil
	explore := func(o Options) (map[workload[[32]byte]]bool, Stats) {
		reached := map[workload[[32]byte]]bool{}
		m.Check = func(s workload[[32]byte]) error { reached[s] = true; return nil }
		st, err := m.Explore(o)
		if err != nil || !st.Complete {
			t.Fatal(st, err)
		}
		return reached, st
	}
	if mode := m.Explain(Options{Auto: true}); !strings.HasPrefix(mode, "partial order") {
		t.Fatal(mode)
	}
	want, full := explore(Options{})
	got, reduced := explore(Options{Auto: true})
	// An actor steps before the clock, after it or not yet, and the 16
	// states before the clock include the initial one.
	if n := 3*3*3*3 + 16 - 1; len(want) != n {
		t.Fatalf("full search reached %d states, want %d", len(want), n)
	}
	if !maps.Equal(got, want) || reduced.Steps >= full.Steps {
		t.Errorf("Auto reached %d states in %d steps, full search %d in %d", len(got), reduced.Steps, len(want), full.Steps)
	}
}

// checkMode compares the predicted mode with the result of exploring the
// workload.
func checkMode[S comparable](t *testing.T, m Machine[S], want string) {
	t.Helper()
	o := Options{Auto: true}
	if mode := m.Explain(o); !strings.HasPrefix(mode, want) {
		t.Fatalf("expected %s, got %s", want, mode)
	}
	st, err := m.Explore(o)
	if err != nil || !st.Complete || st.States != 1<<m.Actors-1 {
		t.Fatal(st, err)
	}
}

// TestAutoConstraints checks that explicit options constrain automatic search
// selection and that Explore accepts every selected mode.
func TestAutoConstraints(t *testing.T) {
	valid := workloadMachine[[128]byte](8, 1)
	valid.StorageBytes = func() int64 { return 0 }
	m := valid
	mutation := *m.Mutation
	m.Mutation = &mutation
	m.Mutation.Access = func(*workload[[128]byte], int) Access { panic("probed mutation") }
	m.Access = func(workload[[128]byte], int) Access { panic("probed access") }
	for _, tt := range []struct {
		opts Options
		want string
	}{
		{Options{}, "compact"},
		{Options{MaxBytes: 1 << 30}, "partial order"},
		{Options{Workers: 2}, "partial order"},
		{Options{Reduction: ReductionPartialOrder}, "partial order"},
		{Options{Reduction: ReductionDynamicOrder}, "dynamic order"},
		{Options{Reduction: ReductionDPOR}, "dynamic partial order"},
		{Options{Audit: true}, "compact search for rollback audit"},
		{Options{Exhaustive: true}, "exhaustive"},
		{Options{Schedule: "0"}, "single schedule"},
		{Options{Seed: 1}, "serial search"},
	} {
		tt.opts.Auto = true
		if mode := m.Explain(tt.opts); !strings.HasPrefix(mode, tt.want) {
			t.Errorf("%+v: %s", tt.opts, mode)
		}
		if _, err := valid.Explore(tt.opts); err != nil {
			t.Errorf("%+v: %v", tt.opts, err)
		}
	}
}

// TestAutoRejectsUnknownReduction rejects an invalid reduction even when
// automatic selection is enabled.
func TestAutoRejectsUnknownReduction(t *testing.T) {
	m := workloadMachine[[32]byte](2, 1)
	if _, err := m.Explore(Options{Auto: true, Reduction: 255}); err == nil {
		t.Fatal("auto replaced an unknown reduction")
	}
}

// TestExplainMatchesExplore checks that Explain reports invalid options
// exactly when Explore rejects them before it starts a search.
func TestExplainMatchesExplore(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	for _, o := range []Options{
		{},
		{Auto: true},
		{Checkpoint: new(Checkpoint)},
		{Verify: true},
		{Workers: 2},
		{Workers: 2, MaxRuns: 1},
		{Schedule: "0,1"},
		{Exhaustive: true},
		{Reduction: ReductionPartialOrder},
		{PreemptionBound: new(1), Iterative: true},
		{Verify: true, MaxRuns: 1},
		{Verify: true, Exhaustive: true},
		{Verify: true, Schedule: "0"},
		{Verify: true, Workers: 2},
		{Verify: true, Auto: true, MaxRuns: 1},
		{Schedule: "x"},
		{Compact: true},
		{Symmetry: true},
		{Iterative: true},
		{MaxRuns: -1},
		{Reduction: 255},
		{Reduction: ReductionPartialOrder, Exhaustive: true},
	} {
		st, err := m.Explore(o)
		_, failed := errors.AsType[*Failure](err)
		rejected := err != nil && !failed && st == Stats{}
		mode := m.Explain(o)
		if invalid := strings.HasPrefix(mode, "invalid options"); invalid != rejected {
			t.Errorf("%+v: explain %q, explore %v", o, mode, err)
		}
	}
}
