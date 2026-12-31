package search

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// twoWriters gives each of two actors two writes so schedules can differ in
// preemption count.
func twoWriters() Machine[[2]int] {
	return Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
}

// TestBound checks that a zero preemption budget lets either writer finish
// first without interruption.
func TestBound(t *testing.T) {
	for _, native := range []bool{false, true} {
		var paths []string
		o := Options{Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		o.PreemptionBound = new(0)
		var stats Stats
		if native {
			stats = Search(t, ForScenario(func(s *Scenario) { s.Group("worker", 2, func(a *Actor) { a.Step("write") }) }), o)
		} else {
			stats = twoWriters().Search(t, o)
		}
		if !stats.BoundComplete || stats.Complete || !slices.Equal(paths, []string{"0,0,1,1", "1,1,0,0"}) {
			t.Fatal(stats, paths)
		}
	}
}

// TestTimeBound checks that reaching the time budget marks the search
// incomplete.
func TestTimeBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := twoWriters()
		m.Check = func(s [2]int) error {
			if s != [2]int{} {
				time.Sleep(time.Second)
			}
			return nil
		}
		if st, err := m.Explore(Options{TimeLimit: time.Second}); err != nil || st.Complete || st.Steps != 1 {
			t.Fatal(st, err)
		}
	})
}

// TestResumeCheckpoint resumes one run at a time and compares the accumulated
// coverage with a single search.
func TestResumeCheckpoint(t *testing.T) {
	m := twoWriters()
	for _, full := range []bool{false, true} {
		var paths []string
		opts := Options{Exhaustive: full, Seed: 43, Coverage: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		want := m.Search(t, opts)
		original := paths
		paths = nil
		opts.MaxRuns = 1
		opts.Checkpoint = &Checkpoint{ID: "two:v1"}
		steps := 0
		for n := 0; !opts.Checkpoint.Done(); n++ {
			if n > 8 {
				t.Fatal("stuck")
			}
			stats := m.Search(t, opts)
			if stats.Runs != 1 {
				t.Fatal(stats)
			}
			steps += stats.Steps
			data, err := opts.Checkpoint.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			opts.Checkpoint = &Checkpoint{ID: "two:v1"}
			if err := opts.Checkpoint.UnmarshalBinary(data); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(paths, original) || steps != want.Steps {
			t.Fatal(paths, original, steps, want)
		}
		opts.Seed++
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("accepted changed options")
		}
	}
}

// TestCheckpointRejectsReplay rejects both explicit and flag-based replay
// without changing the checkpoint.
func TestCheckpointRejectsReplay(t *testing.T) {
	previous := *ReplayFlag
	t.Cleanup(func() { *ReplayFlag = previous })
	m := twoWriters()
	cp := &Checkpoint{ID: "two:v1"}
	for _, tt := range []struct{ schedule, flag string }{{"0", ""}, {"", "0"}} {
		*ReplayFlag = tt.flag
		st, err := m.Explore(Options{Checkpoint: cp, Schedule: tt.schedule})
		if err == nil || !strings.Contains(err.Error(), "checkpoint") || st != (Stats{}) || cp.data.Version != 0 {
			t.Errorf("schedule %q, replay flag %q: %v, %v", tt.schedule, tt.flag, st, err)
		}
	}
}

// TestIterativePreemption checks that successive budgets explore the
// uninterrupted schedules first.
func TestIterativePreemption(t *testing.T) {
	m := twoWriters()
	var paths []string
	o := Options{Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
	o.PreemptionBound = new(3)
	o.Iterative = true
	if stats := m.Search(t, o); !stats.Complete || stats.Runs != 12 || paths[0] != "0,0,1,1" {
		t.Fatal(stats, paths)
	}
}

// TestFailedCheckpoint checks that a failed search cannot be serialized.
func TestFailedCheckpoint(t *testing.T) {
	m := twoWriters()
	m.Terminal = func([2]int) error { return Deadlock(0) }
	o := Options{Checkpoint: &Checkpoint{ID: "v1"}}
	for range 2 {
		if st, err := m.Explore(o); err == nil || st.Complete {
			t.Fatal(st, err)
		}
	}
	if _, err := o.Checkpoint.MarshalBinary(); err == nil {
		t.Fatal("serialized a failed search")
	}
}

// TestPreemptionSubsumption checks that a cheaper visit can cover the same
// state with more preemptions remaining.
func TestPreemptionSubsumption(t *testing.T) {
	m := twoWriters()
	o := Options{PreemptionBound: new(3)}
	st := m.Search(t, o)
	// For a fixed last writer each nonzero count can occur with any
	// of the other writer's three counts. Extra switches add no state.
	if st.States != 12 || !st.Complete {
		t.Fatal(st)
	}
}

// TestAuto checks that a time limit can interrupt an automatically chosen plan.
func TestAuto(t *testing.T) {
	m := tableMachine()
	o := Options{Auto: true}
	if !strings.Contains(m.Explain(o), "compact") {
		t.Fatal(m.Explain(o))
	}
	o.TimeLimit = time.Second
	synctest.Test(t, func(t *testing.T) {
		apply := m.Mutation.Apply
		m.Mutation.Apply = func(s *tableState, c Choice) { apply(s, c); time.Sleep(time.Second) }
		if st, err := m.Explore(o); err != nil || st.Complete || st.Steps != 1 {
			t.Fatal(st, err)
		}
	})
	o.Checkpoint = &Checkpoint{ID: "test"}
	if strings.Contains(m.Explain(o), "compact") {
		t.Fatal("checkpoint with compact")
	}
}

// TestCoverageSites checks the labels and schedule selected by coverage-guided
// search.
func TestCoverageSites(t *testing.T) {
	m := twoWriters()
	var path string
	opts := Options{Coverage: true, MaxRuns: 1, Trace: func(p []Choice) {
		path = Schedule(p)
		for _, c := range p {
			if c.Label != "write" {
				t.Fatal(c)
			}
		}
	}}
	if st := m.Search(t, opts); st.Complete || path != "0,1,0,1" {
		t.Fatal(st, path)
	}
	m.Site = func(s [2]int, i int) string {
		if s[i] == 0 {
			return "first"
		}
		return "second"
	}
	if st := m.Search(t, opts); st.Complete || path != "0,0,1,1" {
		t.Fatal(st, path)
	}
}
func TestSeedOrdersVariants(t *testing.T) {
	m := Machine[int]{
		Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 3
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return c.Variant + 1 },
	}
	for _, native := range []bool{false, true} {
		var seen [3]bool
		for seed := int64(1); seed <= 32; seed++ {
			opts := Options{Seed: seed, Coverage: true, MaxRuns: 1, Trace: func(p []Choice) {
				seen[p[len(p)-1].Variant] = true
			}}
			if native {
				Search(t, ForScenario(func(s *Scenario) { s.Go("actor", func(a *Actor) { a.Choose("pick", 3) }) }), opts)
			} else {
				m.Search(t, opts)
			}
		}
		if seen != [3]bool{true, true, true} {
			t.Fatal(native, seen)
		}
	}
}
func TestVariantCheckpoint(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s < 2 {
				return "pick", 2
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s + 1 },
	}
	var paths []string
	o := Options{Seed: 42, Coverage: true, Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
	m.Search(t, o)
	want := paths
	paths = nil
	o.MaxRuns = 1
	o.Checkpoint = &Checkpoint{ID: "variants"}
	for !o.Checkpoint.Done() {
		m.Search(t, o)
	}
	if len(paths) != 4 || !slices.Equal(paths, want) {
		t.Fatal(paths, want)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"0,0", "0,0.1", "0.1,0", "0.1,0.1"}) {
		t.Fatal(paths)
	}
}
func TestBoundCompletion(t *testing.T) {
	m := twoWriters()
	for _, tc := range []struct {
		opts          Options
		full, bounded bool
	}{
		{Options{}, true, false},
		{Options{PreemptionBound: new(0)}, false, true},
		{Options{PreemptionBound: new(3)}, true, true},
		{Options{PreemptionBound: new(1), Iterative: true}, false, true},
		{Options{PreemptionBound: new(1), Iterative: true, MaxRuns: 2}, false, false},
		{Options{PreemptionBound: new(0), MaxRuns: 1}, false, false},
		{Options{PreemptionBound: new(0), Schedule: "0,0,1,1"}, false, false},
	} {
		st, err := m.Explore(tc.opts)
		if err != nil || st.BoundComplete != tc.bounded || st.Complete != tc.full {
			t.Fatalf("%+v: %+v %v", tc.opts, st, err)
		}
	}
	o := Options{PreemptionBound: new(0), Checkpoint: &Checkpoint{ID: "bound"}, MaxRuns: 1}
	for i := range 2 {
		st := m.Search(t, o)
		if st.Complete || st.BoundComplete != (i == 1) || st.BoundComplete != o.Checkpoint.Done() {
			t.Fatal(st)
		}
	}
}

// TestUnboundedPolicySteps checks that a policy search without a preemption
// bound expands each state once, like the default search.
func TestUnboundedPolicySteps(t *testing.T) {
	m := Machine[[3]int]{Actors: 3,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] < 5 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int { s[c.Actor]++; return s }}
	want, err := m.Explore(Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{{Seed: 1}, {Seed: 2}, {Coverage: true}, {Checkpoint: &Checkpoint{ID: "steps"}}} {
		if st, err := m.Explore(o); err != nil || st.States != want.States || st.Steps != want.Steps {
			t.Errorf("%+v: %+v %v, want %+v", o, st, err, want)
		}
	}
}

// TestSeedOrdersDepth checks that a seed shuffles each step of one path
// independently. Few seeds should run one actor to completion first.
func TestSeedOrdersDepth(t *testing.T) {
	const steps, seeds = 10, 400
	m := Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < steps {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
	native := func(s *Scenario) {
		s.Group("actor", 2, func(a *Actor) {
			for range steps - 1 {
				a.Step("step")
			}
		})
	}
	for _, runner := range []struct {
		name string
		run  func(Options) (Stats, error)
	}{
		{"value", m.Explore},
		{"native", func(o Options) (Stats, error) { return Explore(t, native, o) }},
	} {
		var first, unbroken [2]int
		for seed := int64(1); seed <= seeds; seed++ {
			trace := func(p []Choice) {
				n := 1
				for n < len(p) && p[n].Actor == p[0].Actor {
					n++
				}
				first[p[0].Actor]++
				if n >= steps {
					unbroken[p[0].Actor]++
				}
			}
			if _, err := runner.run(Options{Seed: seed, MaxRuns: 1, Trace: trace}); err != nil {
				t.Fatal(err)
			}
		}
		if min(first[0], first[1]) < seeds/4 {
			t.Errorf("%s: first steps by actor %v", runner.name, first)
		}
		// Independent orders give about one unbroken run in 512 seeds.
		if unbroken[0]+unbroken[1] > seeds/50 {
			t.Errorf("%s: %v of %d seeds ran one actor to completion first", runner.name, unbroken, seeds)
		}
	}
}
func TestSeedSingleChoice(t *testing.T) {
	o := Options{Seed: 17, Coverage: true}
	choices := []alternative{{Choice: Choice{Actor: 3}, Count: 1}}
	if n := testing.AllocsPerRun(25, func() { o.order(choices, 42, nil) }); n != 0 {
		t.Errorf("allocated %.0f times with only one choice", n)
	}
}
func TestCoverageKeySeparator(t *testing.T) {
	m := Machine[string]{Site: func(s string, _ int) string { return s }}
	c := campaign[string]{traversal: &traversal[string]{machine: m}}
	if c.coverageKey("c", Choice{Label: "a\x00b"}) == c.coverageKey("b\x00c", Choice{Label: "a"}) {
		t.Fatal("merged distinct label and site pairs")
	}
}
func TestCoverageReplayOrder(t *testing.T) {
	opts := Options{Coverage: true, Seed: 7}
	raw := make([]alternative, 33)
	for i := range raw {
		raw[i] = alternative{Choice{Actor: i, Label: "step"}, maxSpread}
	}
	raw[32] = alternative{Choice{Actor: -1, Delay: 1}, 1}
	prior := opts.variants(raw)
	opts.order(prior, 0, nil)
	x := explorer{opts: opts, path: []decision{{choices: prior}}}
	if got := x.bounded(slices.Clone(raw), 0, 1); !slices.Equal(got, prior) {
		t.Fatal("lost order")
	}
	raw[30].Choice.Label = "other"
	if got := x.bounded(slices.Clone(raw), 0, 1); slices.Equal(got, prior) {
		t.Fatal("lost changed label")
	}
}
func BenchmarkCoverageReplay(b *testing.B) {
	opts := Options{Coverage: true, Seed: 1}
	raw := make([]alternative, 128)
	for i := range raw {
		raw[i] = alternative{Choice{Actor: i}, maxSpread}
	}
	prior := opts.variants(raw)
	opts.order(prior, 0, nil)
	x := explorer{opts: opts, path: []decision{{choices: prior}}}
	for b.Loop() {
		x.bounded(raw, 0, 1)
	}
}
func TestIterativeFailureNumber(t *testing.T) {
	m := twoWriters()
	m.Check = func(s [2]int) error {
		if s == [2]int{1, 1} {
			return Violation("interleaved")
		}
		return nil
	}
	var traces int
	st, err := m.Explore(Options{Iterative: true, PreemptionBound: new(1), Trace: func([]Choice) { traces++ }})
	f, ok := err.(*Failure)
	if !ok || f.Run != traces || st.Runs != traces || traces != 4 {
		t.Fatalf("%d traces, %+v: %v", traces, st, err)
	}
}

// The fourth path visits new states before bound one has retraced all
// the paths at bound zero.
func TestIterativeStateCount(t *testing.T) {
	m := twoWriters()
	st, err := m.Explore(Options{Iterative: true, PreemptionBound: new(1), MaxRuns: 4})
	if err != nil || st.Complete || st.States != 8 {
		t.Fatal(st, err)
	}
}
