package schedtest

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// TestReplayOwnFailure feeds the schedule of each failing mode back
// through the options that found it, as -schedtest.replay does. It must
// fail the same way.
func TestReplayOwnFailure(t *testing.T) {
	lanes, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		var mu sync.Mutex
		var ready bool
		for id := range 2 {
			s.Go("worker", func(*Actor) {
				mu.Lock()
				slots[id]++
				if ready {
					panic("second")
				}
				ready = true
				mu.Unlock()
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	violating := func(m Machine[[2]int]) Machine[[2]int] {
		m.Check = func(s [2]int) error {
			if s == [2]int{1, 1} {
				return Violation("both wrote once")
			}
			return nil
		}
		return m
	}
	stops := violating(twoWriters())
	stops.Check = nil
	stops.Terminal = func([2]int) error { return Deadlock(0) }
	table := tableMachine()
	table.Check = func(s tableState) error {
		if s != table.Initial {
			return Violation("changed")
		}
		return nil
	}
	// Actor 0 toggles forever. Actor 1 can finish at any time.
	progress := Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if i == 0 && s[0] < 2 || i == 1 && s[1] == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int {
			if c.Actor == 0 {
				s[0] ^= 1
			} else {
				s[1] = 1
			}
			return s
		}}
	done := func(s [2]int) bool { return s[1] == 1 }
	eventually := progress
	eventually.Eventually = done
	responds := progress
	responds.Responses = []Response[[2]int]{{Name: "done", When: func([2]int) bool { return true }, Then: done}}
	// Weak fairness cannot help when no state meets the goal.
	never := progress
	never.Eventually = func([2]int) bool { return false }
	// Every path meets the goal unless the actors may stutter.
	pauses := twoWriters()
	pauses.Eventually = func(s [2]int) bool { return s == [2]int{2, 2} }

	bounds := func() Options { return Options{PreemptionBound: new(2)} }
	iterative := bounds()
	iterative.Iterative = true
	safety := map[string]Options{
		"default": {}, "auto": {Auto: true}, "verify": {Verify: true},
		"workers": {Workers: 2}, "exhaustive": {Exhaustive: true},
		"seed": {Seed: 3}, "coverage": {Coverage: true},
		"bound": bounds(), "iterative": iterative,
		"time limit": {TimeLimit: time.Hour}, "path limit": {MaxRuns: 1000},
		"dynamic order": {Reduction: ReductionDynamicOrder},
	}
	interpreted := map[string]Options{
		"partial order":               {Reduction: ReductionPartialOrder},
		"DPOR":                        {Reduction: ReductionDPOR},
		"entry":                       {Reduction: ReductionEntry},
		"symmetry":                    {Symmetry: true},
		"partial order with symmetry": {Reduction: ReductionPartialOrder, Symmetry: true},
		"DPOR with symmetry":          {Reduction: ReductionDPOR, Symmetry: true},
		"verify symmetry":             {Symmetry: true, Verify: true},
		"storage limit":               {MaxBytes: 1 << 30},
	}
	replayModes(t, "lanes", lanes, safety)
	replayModes(t, "lanes", lanes, interpreted)
	replayModes(t, "lanes", lanes, map[string]Options{"graph": {Graph: new(StateGraph)}})
	replayModes(t, "violation", violating(twoWriters()), safety)
	replayModes(t, "deadlock", stops, safety)
	replayModes(t, "table", table, map[string]Options{"compact": {Compact: true}, "audit": {Compact: true, Audit: true}})
	replayModes(t, "cycle", eventually, map[string]Options{"default": {}, "stutter": {Stutter: true}, "workers": {Workers: 2}})
	replayModes(t, "response", responds, map[string]Options{"default": {}, "stutter": {Stutter: true}, "workers": {Workers: 2}})
	replayModes(t, "never", never, map[string]Options{"weak": {WeakFair: true}, "weak stutter": {WeakFair: true, Stutter: true}})
	replayModes(t, "pause", pauses, map[string]Options{"stutter": {Stutter: true}})

	native := func(o Options) (Stats, error) {
		return Explore(t, func(s *Scenario) {
			n := 0
			s.Group("add", 2, func(a *Actor) {
				v := n
				a.Step("add")
				n = v + 1
			})
			s.State = func(st *State) { st.Int(n) }
			s.Invariant(func() bool { return n < 1 })
		}, o)
	}
	for name, o := range map[string]Options{
		"default": {}, "exact": {Exact: true}, "seed": {Seed: 3}, "coverage": {Coverage: true},
		"bound": bounds(), "iterative": iterative, "exhaustive": {Exhaustive: true},
		"time limit": {TimeLimit: time.Hour}, "path limit": {MaxRuns: 1000},
	} {
		t.Run("native/"+name, func(t *testing.T) { replayMode(t, native, o) })
	}
}

func replayModes[S comparable](t *testing.T, machine string, m Machine[S], modes map[string]Options) {
	for name, o := range modes {
		t.Run(machine+"/"+name, func(t *testing.T) { replayMode(t, m.Explore, o) })
	}
}

// replayMode finds a failure and replays it with the flag.
func replayMode(t *testing.T, explore func(Options) (Stats, error), o Options) {
	_, err := explore(o)
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal("expected a failure, got", err)
	}
	previous := *replayFlag
	defer func() { *replayFlag = previous }()
	*replayFlag = Schedule(f.Reproducer())
	st, err := explore(o)
	*replayFlag = previous
	if !f.Matches(err) || !st.Replayed {
		t.Errorf("replay with %q: %v\nwant %v", Schedule(f.Reproducer()), err, f)
	}
}
