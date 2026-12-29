package schedtest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search/visited"
)

// TestProgress distinguishes a cycle that starves a runnable actor from one
// that persists under weak fairness.
func TestProgress(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "tick", 1
			}
			return "", 0
		},
		Resume:     func(s int, c Choice) int { return c.Actor },
		Eventually: func(s int) bool { return s == 1 },
	}
	_, err := m.Explore(Options{})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "cycle") || Schedule(f.Path) != "0" {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{Schedule: "0"}); err == nil {
		t.Fatal("cycle replay passed")
	}
	if _, err := m.Explore(Options{WeakFair: true}); err != nil {
		t.Fatal(err)
	}
	m.Resume = func(int, Choice) int { return 0 }
	_, err = m.Explore(Options{WeakFair: true})
	if !errors.As(err, &f) || len(f.Path) != 2 {
		t.Fatal(err)
	}
	m.Actors = 0
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatal(err)
	}
}

// TestEventualScenario checks eventual conditions on both satisfying and
// failing scenarios.
func TestEventualScenario(t *testing.T) {
	for _, satisfy := range []bool{false, true} {
		_, err := runScenario(t, func(r *Scheduler) {
			s := Scenario{r}
			var ran bool
			s.Go("actor", func(a *Actor) { a.Step("run"); ran = satisfy })
			s.Eventually(func() bool { return ran })
		}, Options{})
		if (err == nil) != satisfy {
			t.Fatal(satisfy, err)
		}
	}
}

// TestFairWitnessBeyondDepth replays a fair cycle whose witness takes more
// steps than the search depth limit.
func TestFairWitnessBeyondDepth(t *testing.T) {
	m := Machine[int]{Actors: 3, Offer: func(int, int) (string, int) { return "tick", 1 }, Resume: func(int, Choice) int { return 0 }, Eventually: func(int) bool { return false }}
	o := Options{MaxSteps: 2, WeakFair: true}
	_, err := m.Explore(o)
	var cycle ProgressError
	if !errors.As(err, &cycle) {
		t.Fatal(err)
	}
	o.Schedule = Schedule(err.(*Failure).Path)
	_, err = m.Explore(o)
	if !errors.As(err, &cycle) {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{MaxRuns: 1}); err == nil {
		t.Fatal("accepted incomplete progress check")
	}
}

// An actor can run forever without choosing its second variant.
func TestActionFairness(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 2
			}
			return "", 0
		},
		Resume:     func(s int, c Choice) int { return c.Variant },
		Eventually: func(s int) bool { return s == 1 },
	}
	exit := func(c Choice) bool { return c.Label == "pick" && c.Variant == 1 }
	if !m.Enabled(0, exit) || m.Enabled(1, exit) {
		t.Fatal("incorrect enabledness")
	}
	for _, schedule := range []string{"", "0"} {
		o := Options{Schedule: schedule, WeakFair: true}
		var progress ProgressError
		if _, err := m.Explore(o); !errors.As(err, &progress) {
			t.Fatal(err)
		}
		o.FairActions = []Action{exit}
		if _, err := m.Explore(o); err != nil {
			t.Fatal(err)
		}
	}

	m.Resume = func(int, Choice) int { return 0 }
	o := Options{FairActions: []Action{exit, exit, func(c Choice) bool { return c.Variant == 0 }}}
	_, err := m.Explore(o)
	var f *Failure
	if !errors.As(err, &f) || len(f.Path) != 2 {
		t.Fatal(err)
	}
	o.Schedule = Schedule(f.Path)
	var progress ProgressError
	if _, err = m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.Schedule = "0"
	if _, err = m.Explore(o); err != nil {
		t.Fatal(err)
	}
}

func TestOptionalActor(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s == 2 {
				return "", 0
			}
			if i == 1 {
				return "cancel", 1
			}
			if s == 0 {
				return "work", 2
			}
			return "wait", 1
		},
		Resume: func(s int, c Choice) int {
			if c.Actor == 1 || c.Variant == 1 {
				return 2
			}
			return 1 - s
		},
		Eventually: func(s int) bool { return s == 2 },
	}
	// The only exit other than cancellation is enabled intermittently.
	o := Options{FairActions: []Action{func(c Choice) bool { return c.Label == "work" && c.Variant == 1 }}}
	var progress ProgressError
	if _, err := m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.Schedule = "0,0"
	if _, err := m.Explore(o); !errors.As(err, &progress) {
		t.Fatal(err)
	}
	o.WeakFair = true
	if _, err := m.Explore(o); err != nil {
		t.Fatal(err)
	}
	o.Schedule = ""
	if _, err := m.Explore(o); err != nil {
		t.Fatal(err)
	}
}

// Compare the DFS with transitive closure on every graph of three pending
// states and one successful exit. A fair cycle must visit some state where
// the exit is disabled.
func TestProgressGraphs(t *testing.T) {
	for graph := range 1 << 12 {
		var reach [3][3]bool
		enabled := func(s, i int) bool { return graph&(1<<(4*s+i)) != 0 }
		for i := range 3 {
			for j := range 3 {
				reach[i][j] = enabled(i, j)
			}
		}
		for k := range 3 {
			for i := range 3 {
				for j := range 3 {
					reach[i][j] = reach[i][j] || reach[i][k] && reach[k][j]
				}
			}
		}
		m := Machine[int]{Actors: 4,
			Offer: func(s, i int) (string, int) {
				if enabled(s, i) {
					return "go", 1
				}
				return "", 0
			},
			Resume:     func(s int, c Choice) int { return c.Actor },
			Eventually: func(s int) bool { return s == 3 },
		}
		for _, fair := range []bool{false, true} {
			var opts Options
			if fair {
				opts.FairActions = []Action{func(c Choice) bool { return c.Actor == 3 }}
			}
			want := false
			for i := range 3 {
				if i != 0 && !reach[0][i] {
					continue
				}
				terminal := (graph>>(4*i))&15 == 0
				if terminal || reach[i][i] && (!fair || !enabled(i, 3)) {
					want = true
				}
			}
			_, err := m.Explore(opts)
			var progress ProgressError
			if (err != nil) != want || err != nil && !errors.As(err, &progress) {
				t.Fatalf("graph %03x fair %v: want failure %v, got %v", graph, fair, want, err)
			}
			if err != nil {
				opts.Schedule = Schedule(err.(*Failure).Path)
				if _, err := m.Explore(opts); !errors.As(err, &progress) {
					t.Fatalf("graph %03x: replay %s: %v", graph, opts.Schedule, err)
				}
			}
		}
	}
}

func TestProgressVisitsOnce(t *testing.T) {
	steps := 0
	m := twoWriters()
	m.Eventually = func(s [2]int) bool { return s == [2]int{2, 2} }
	resume := m.Resume
	m.Resume = func(s [2]int, c Choice) [2]int { steps++; return resume(s, c) }
	stats := m.Search(t, Options{})
	if steps != 12 || stats.Steps != steps || !stats.Complete {
		t.Fatal(steps, stats)
	}
}

func TestProgressAfterMerge(t *testing.T) {
	// The first path reaches state 2 through state 1, satisfying progress.
	// The second reaches the same loop without satisfying it.
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "choose", 2
			}
			return "loop", 1
		},
		Resume: func(s int, c Choice) int {
			if s == 0 {
				return c.Variant + 1
			}
			return 2
		},
		Eventually: func(s int) bool { return s == 1 },
	}
	for _, workers := range []int{1, 2} {
		var progress ProgressError
		_, err := m.Explore(Options{Workers: workers})
		if !errors.As(err, &progress) || progress.CycleStart != 1 {
			t.Fatal(err)
		}
		m2 := m
		m2.Check = func(s int) error {
			if s == 2 {
				return Violation("after success")
			}
			return nil
		}
		var violation Violation
		if _, err := m2.Explore(Options{Workers: workers}); !errors.As(err, &violation) {
			t.Fatal(err)
		}
	}
}

func BenchmarkProgress(b *testing.B) {
	m := Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 64 {
				return "step", 1
			}
			return "", 0
		},
		Resume:     func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s },
		Eventually: func(s [2]int) bool { return s == [2]int{64, 64} },
	}
	for b.Loop() {
		if _, err := m.Explore(Options{WeakFair: true}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFairReplayCost(t *testing.T) {
	const steps = 1000
	calls := 0
	m := Machine[int]{Actors: 2, Offer: func(s, id int) (string, int) {
		calls++
		if id == 1 {
			return "exit", 1 << 30
		}
		return "work", 1
	}}
	if err := m.progressEnd(make([]Choice, steps), make([]int, steps+1), Options{WeakFair: true}); err != nil {
		t.Fatal(err)
	}
	if calls > 2*(steps+1) {
		t.Fatalf("%d offers for %d steps", calls, steps)
	}
}

// TestProgressBudget fails loudly if a budget ever stops the progress
// search, instead of truncating the parent's path.
func TestProgressBudget(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:      func(s, i int) (string, int) { return "step", 1 },
		Resume:     func(s int, c Choice) int { return min(s+1, 3) },
		Eventually: func(s int) bool { return false },
	}
	x := traversal[int]{machine: m, opts: Options{MaxRuns: 1, MaxSteps: 10}, stats: Stats{Runs: 1}, copies: visited.NewCopies[int](0)}
	err := x.progress(false)
	if _, isPanic := errors.AsType[*panicFailure](err); err == nil || isPanic || x.stats.Complete {
		t.Fatal(err)
	}
}

func TestFairActionPanicReplay(t *testing.T) {
	for _, response := range []bool{false, true} {
		m := Machine[int]{Actors: 1,
			Offer: func(s, i int) (string, int) {
				if s == 1 {
					return "inner", 2
				}
				return "outer", 1
			},
			Resume:     func(s int, c Choice) int { return 1 - s },
			Eventually: func(int) bool { return false },
		}
		if response {
			m.Responses = []Response[int]{{"waiting", func(int) bool { return true }, m.Eventually}}
			m.Eventually = nil
		}
		for _, workers := range []int{1, 2} {
			o := Options{Workers: workers, FairActions: []Action{func(c Choice) bool {
				if c.Label == "inner" && c.Variant == 1 {
					panic("fairness")
				}
				return false
			}}}
			_, err := m.Explore(o)
			f, ok := errors.AsType[*Failure](err)
			if !ok || !has[*panicFailure](err) {
				t.Fatal(err)
			}
			o.Schedule = Schedule(f.Path)
			_, again := m.Explore(o)
			if !f.Matches(again) {
				t.Errorf("path %q for %v replays as %v", o.Schedule, err, again)
			}
		}
	}
}

// A step back to the initial vertex counts it for safety even though
// the pending search already has it on its stack.
func TestProgressInitialCount(t *testing.T) {
	for _, back := range []bool{false, true} {
		m := Machine[int]{Actors: 1,
			Offer: func(s, id int) (string, int) {
				if s == 0 || back {
					return "move", 1
				}
				return "", 0
			},
			Resume:     func(s int, c Choice) int { return 1 - s },
			Eventually: func(s int) bool { return s == 1 },
		}
		st, err := m.Explore(Options{})
		want := 1
		if back {
			want = 2
		}
		if err != nil || st.States != want {
			t.Fatal(back, st, err)
		}
	}
}

func TestLongFairActionPanic(t *testing.T) {
	// Both two-edge cycles fit separately. Reaching every vertex takes four steps.
	m := Machine[int]{Actors: 1, Offer: func(s, i int) (string, int) {
		switch s {
		case 0:
			return "from", 2
		case 2:
			return "inner", 1
		}
		return "other", 1
	}, Resume: func(s int, c Choice) int {
		if s == 0 {
			return c.Variant + 1
		}
		return 0
	}, Eventually: func(int) bool { return false }}
	for _, limit := range []struct{ workers, steps int }{{1, 2}, {2, 2}, {2, 10}} {
		o := Options{Workers: limit.workers, MaxSteps: limit.steps, FairActions: []Action{func(c Choice) bool {
			if c.Label == "inner" {
				panic("fairness")
			}
			return false
		}}}
		_, err := m.Explore(o)
		f, ok := errors.AsType[*Failure](err)
		// Two workers race to the step limit. The one that went through the
		// other cycle never reaches the action, and its cycle fails too.
		// With room for every path, only the action can fail.
		other := limit.workers > 1 && limit.steps == 2 && ok && progressFailure(f.Cause) && f.Path[0].Variant == 0
		if !other && (!ok || !has[*panicFailure](err)) {
			t.Fatalf("%+v: %v", limit, err)
		}
		o.Schedule = Schedule(f.Path)
		_, again := m.Explore(o)
		if !f.Matches(again) {
			t.Errorf("path %q replays as %v", o.Schedule, again)
		}
		if _, err := f.ReplayOptions(); err == nil {
			t.Errorf("%+v: exported a failure without its fair action", limit)
		}
	}
}

// Alternating forever needs unbounded preemptions. Any other choice
// satisfies Eventually, even if the state has already repeated.
func TestNativeBoundedProgress(t *testing.T) {
	setup := func(s *Scenario) {
		turn, done := 0, false
		s.Eventually(func() bool { return done })
		s.State = func(st *State) { st.Int(turn); st.Bool(done) }
		for range 2 {
			s.Scheduler.Go(func(a *Actor) {
				for a.Step("tick") {
					if done || a.Index() != turn {
						done = true
						return
					}
					turn = 1 - turn
				}
			})
		}
	}
	for _, opts := range []Options{{PreemptionBound: new(0)}, {PreemptionBound: new(1), Exact: true}, {PreemptionBound: new(3), Iterative: true}} {
		stats, err := Explore(t, setup, opts)
		if err != nil || !stats.BoundComplete {
			t.Errorf("bound %d: complete %t, %v", *opts.PreemptionBound, stats.BoundComplete, err)
		}
	}
	var cycle ProgressError
	if _, err := Explore(t, setup, Options{}); !errors.As(err, &cycle) || cycle.CycleStart < 0 {
		t.Fatal(err)
	}
	_, err := Explore(t, func(s *Scenario) {
		s.State = func(*State) {}
		s.Eventually(func() bool { return false })
		s.Scheduler.Go(func(a *Actor) {
			for a.Step("tick") {
			}
		})
	}, Options{PreemptionBound: new(0)})
	if !errors.As(err, &cycle) || cycle.CycleStart < 0 {
		t.Fatal(err)
	}
}

// A progress witness describes a cycle whose closing edges already
// finished their paths. It is not a new run.
func TestProgressTraceOnce(t *testing.T) {
	for _, fair := range []bool{false, true} {
		for _, failTrace := range []bool{false, true} {
			for _, prefix := range []int{0, 2} {
				m := Machine[int]{Actors: 1,
					Offer:      func(int, int) (string, int) { return "loop", 1 },
					Resume:     func(s int, _ Choice) int { return min(s+1, prefix) },
					Eventually: func(int) bool { return false },
				}
				var runs int
				st, err := m.Explore(Options{WeakFair: fair, Trace: func([]Choice) {
					runs++
					if failTrace {
						panic("trace")
					}
				}})
				f, ok := errors.AsType[*Failure](err)
				progress, cycle := errors.AsType[ProgressError](err)
				if !ok || !cycle || progress.CycleStart != prefix || f.Run != 1 || runs != 1 || st.Runs != 1 {
					t.Errorf("fair %t, panic %t, prefix %d: traces %d, %v", fair, failTrace, prefix, runs, err)
				}
			}
		}
	}
}
