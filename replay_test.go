package schedtest

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestReplayOwnFailure feeds the schedule of each failing mode back
// through the options that found it, as -schedtest.replay does, and through
// the options of the generated regression. Both must fail the same way.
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

// replayMode finds a failure and replays it with the flag and with the
// options of its regression.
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
	var source bytes.Buffer
	if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
		t.Fatal(err)
	}
	if st, err := explore(regressionOptions(t, source.String())); !f.Matches(err) || !st.Replayed {
		t.Errorf("regression: %v\nwant %v\n%s", err, f, source.String())
	}
}

// TestReplayStepLimit checks that a path over MaxSteps fails again when its
// schedule replays, and that a replay with room to spare still passes.
func TestReplayStepLimit(t *testing.T) {
	native := func(o Options) (Stats, error) {
		return Explore(t, func(s *Scenario) {
			s.Go("a", func(a *Actor) {
				for range 5 {
					a.Step("x")
				}
			})
		}, o)
	}
	for name, explore := range map[string]func(Options) (Stats, error){"native": native, "value": twoWriters().Explore} {
		_, err := explore(Options{MaxSteps: 3})
		f, ok := errors.AsType[*Failure](err)
		if !ok || len(f.Path) != 3 {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := explore(Options{MaxSteps: 3, Schedule: Schedule(f.Path)}); !errors.Is(err, pathLimit(3)) {
			t.Errorf("%s: replay ended with %v", name, err)
		}
		if _, err := explore(Options{MaxSteps: 4, Schedule: Schedule(f.Path)}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		// A schedule longer than MaxSteps fails like the search, with a
		// Failure that names the steps within the limit.
		st, err := explore(Options{MaxSteps: 2, Schedule: Schedule(f.Path)})
		if f, ok := errors.AsType[*Failure](err); !ok || !errors.Is(err, pathLimit(2)) || len(f.Path) != 2 || !st.Replayed {
			t.Errorf("%s: long replay ended with %v, %+v", name, err, st)
		}
		var source bytes.Buffer
		if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
			t.Fatal(err)
		}
		if _, err := explore(regressionOptions(t, source.String())); !errors.Is(err, pathLimit(3)) {
			t.Errorf("%s: regression ended with %v\n%s", name, err, &source)
		}
	}
}

// TestReplayStepLimitProgress checks that a progress replay longer than
// MaxSteps fails unless it shows a progress failure.
func TestReplayStepLimitProgress(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:      func(int, int) (string, int) { return "inc", 1 },
		Resume:     func(s int, _ Choice) int { return (s + 1) % 3 },
		Eventually: func(s int) bool { return s == 2 },
	}
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0"}); !errors.Is(err, pathLimit(3)) {
		t.Errorf("replay at the limit ended with %v", err)
	}
	st, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0,0,0,0,0,0,0"})
	f, ok := errors.AsType[*Failure](err)
	if !ok || !errors.Is(err, pathLimit(3)) || len(f.Path) != 3 || !st.Replayed {
		t.Errorf("long replay ended with %v, %+v", err, st)
	}
	if f != nil {
		rerun(t, f, m.Explore)
	}
	steps := 0
	m.Check = func(s int) error {
		steps++
		if steps > 3 {
			return Violation("past the limit")
		}
		return nil
	}
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0"}); !errors.Is(err, pathLimit(3)) {
		t.Error(err)
	}
	steps = 0
	m.Eventually = nil
	m.Responses = []Response[int]{{"complete", func(s int) bool { return s == 0 }, func(s int) bool { return s == 0 }}}
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0"}); !errors.Is(err, pathLimit(3)) {
		t.Error(err)
	}
	m.Check = nil
	m.Responses = nil
	// A fair cycle witness may be longer than MaxSteps.
	m.Eventually = func(s int) bool { return s == 3 }
	if _, err := m.Explore(Options{MaxSteps: 2, Schedule: "0,0,0,0"}); !errors.As(err, new(ProgressError)) {
		t.Errorf("long witness ended with %v", err)
	}
}

func TestReplayPendingAtLimit(t *testing.T) {
	m := Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "inc", 1 }, Resume: func(s int, _ Choice) int { return s + 1 }, Eventually: func(s int) bool { return s == 2 }, Check: func(s int) error {
		if s == 3 {
			return Violation("late")
		}
		return nil
	}}
	for range 2 {
		for _, schedule := range []string{"0,0", "0,0,0"} {
			st, err := m.Explore(Options{MaxSteps: 1, Schedule: schedule})
			f, ok := errors.AsType[*Failure](err)
			if !ok || !errors.Is(err, pathLimit(1)) || len(f.Path) != 1 || st.Steps != 1 {
				t.Error(st, err)
			}
		}
		m.Responses = []Response[int]{{"done", func(s int) bool { return s == 0 }, m.Eventually}}
		m.Eventually = nil
	}
}

// rerun writes a regression for f and checks that it fails for the same
// reason after the same steps.
func rerun(t *testing.T, f *Failure, explore func(Options) (Stats, error)) {
	t.Helper()
	var source bytes.Buffer
	if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
		t.Fatal(err)
	}
	_, err := explore(regressionOptions(t, source.String()))
	again, ok := errors.AsType[*Failure](err)
	if !ok || again.Cause.Error() != f.Cause.Error() || Schedule(again.Path) != Schedule(f.Path) {
		t.Errorf("regression ended with %v\nwant %v\n%s", err, f, &source)
	}
}

// TestReplayNegativeCount checks that a replay through a state whose Offer
// returns a negative count reports the misuse that the search reports.
func TestReplayNegativeCount(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s int, _ int) (string, int) {
			if s == 1 {
				return "x", -1
			}
			return "x", 1
		},
		Resume: func(s int, _ Choice) int { return s + 1 },
	}
	for _, schedule := range []string{"", "0", "0,0"} {
		_, err := m.Explore(Options{Schedule: schedule})
		if f, ok := errors.AsType[*Failure](err); !ok || !strings.Contains(f.Cause.Error(), "negative variant count for actor 0") {
			t.Errorf("schedule %q ended with %v", schedule, err)
		}
	}
}

// regressionOptions reads the options that a generated test passes. It
// fails on an option it does not know.
func regressionOptions(t *testing.T, source string) (o Options) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "found_test.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	set := func(name string, value ast.Expr) {
		switch name {
		case "Schedule":
			o.Schedule, err = strconv.Unquote(value.(*ast.BasicLit).Value)
		case "MaxSteps":
			o.MaxSteps, err = strconv.Atoi(value.(*ast.BasicLit).Value)
		case "PreemptionBound":
			o.PreemptionBound = new(int)
			init := value.(*ast.UnaryExpr).X.(*ast.Ident).Obj.Decl.(*ast.AssignStmt)
			*o.PreemptionBound, err = strconv.Atoi(init.Rhs[0].(*ast.BasicLit).Value)
		case "Audit":
			o.Audit = value.(*ast.BinaryExpr).Op == token.EQL
		case "Stutter":
			o.Stutter = value.(*ast.BinaryExpr).Op == token.EQL
		case "WeakFair":
			o.WeakFair = value.(*ast.BinaryExpr).Op == token.EQL
		default:
			t.Fatalf("unknown option %s in\n%s", name, source)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if n, ok := n.(*ast.KeyValueExpr); ok {
			set(n.Key.(*ast.Ident).Name, n.Value)
		}
		return true
	})
	return o
}

// TestRegressionFairActions checks that a failure that depends on a
// FairActions callback is not written as a test without it.
func TestRegressionFairActions(t *testing.T) {
	m := twoWriters()
	m.Eventually = func([2]int) bool { return false }
	fair := Options{FairActions: []Action{func(c Choice) bool { return c.Actor == 0 }}}
	_, err := m.Explore(fair)
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal(err)
	}
	if err := f.WriteRegression(new(bytes.Buffer), "demo", "TestFound", "newPlan"); err == nil {
		t.Error("dropped FairActions")
	}
	// A violation does not depend on fairness.
	m.Check = func([2]int) error { return Violation("bad") }
	_, err = m.Explore(fair)
	if f, ok = errors.AsType[*Failure](err); !ok {
		t.Fatal(err)
	}
	if err := f.WriteRegression(new(bytes.Buffer), "demo", "TestFound", "newPlan"); err != nil {
		t.Error(err)
	}
}

// TestReplayLongSchedule replays schedules with more steps than the path
// takes. The value and native runners must agree on the cause, and the
// regression must repeat it.
func TestReplayLongSchedule(t *testing.T) {
	// The actor takes three steps after its entry and then stays blocked.
	explore := func(t *testing.T, bad int) map[string]func(Options) (Stats, error) {
		check := func(n int) error {
			if n == bad {
				return Violation("bad")
			}
			return nil
		}
		value := Machine[int]{Actors: 1,
			Offer: func(s, _ int) (string, int) {
				if s < 4 {
					return "x", 1
				}
				return "wait", 0
			},
			Resume:   func(s int, _ Choice) int { return s + 1 },
			Check:    check,
			Terminal: func(int) error { return Deadlock(0) },
			Site:     func(int, int) string { return "x.go:1" },
		}
		plain := value
		plain.Site = nil
		native := func(o Options) (Stats, error) {
			return Explore(t, func(s *Scenario) {
				n := 0
				s.Check = func() error { return check(n) }
				s.Go("a", func(a *Actor) {
					n++
					for range 3 {
						a.Step("x")
						n++
					}
					a.Await("wait", func() int { return 0 })
				})
			}, o)
		}
		return map[string]func(Options) (Stats, error){"value": value.Explore, "plain": plain.Explore, "native": native}
	}
	for _, tt := range []struct {
		name     string
		limit    int
		schedule string
		bad      int
		cause    string
		steps    int
	}{
		{"limit", 2, "0,0,0,0", 0, "path longer than 2 steps", 2},
		{"limit beyond the path", 2, "0,0,0,0,0,0", 0, "path longer than 2 steps", 2},
		{"limit before a missing step", 2, "0,0,1", 0, "path longer than 2 steps", 2},
		{"blocked at the limit", 4, "0,0,0,0,0", 0, "schedule step 5 unavailable: 0", 4},
		{"blocked below the limit", 9, "0,0,0,0,0", 0, "schedule step 5 unavailable: 0", 4},
		{"violation", 9, "0,0,0,0", 2, "invariant failed: bad", 2},
		{"violation at the limit", 2, "0,0,0,0", 2, "invariant failed: bad", 2},
	} {
		for runner, explore := range explore(t, tt.bad) {
			t.Run(tt.name+"/"+runner, func(t *testing.T) {
				_, err := explore(Options{MaxSteps: tt.limit, Schedule: tt.schedule})
				f, ok := errors.AsType[*Failure](err)
				if !ok || f.Cause.Error() != tt.cause || len(f.Path) != tt.steps {
					t.Fatalf("got %v, want %q after %d steps", err, tt.cause, tt.steps)
				}
				// The report shows the steps that ran, not the rest of the
				// schedule.
				for i, e := range f.events() {
					if i >= len(f.Path) || e.Choice != f.Path[i] {
						t.Errorf("event %d is %v, path %v", i+1, e.Choice, f.Path)
					}
				}
				if lines := strings.Count(f.Timeline(), "\n"); lines != tt.steps+1 {
					t.Errorf("%d timeline lines for %d steps\n%s", lines, tt.steps, f.Timeline())
				}
				rerun(t, f, explore)
			})
		}
	}
}

func TestReplayNewResponsePastLimit(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s == 3 {
				return "", 0
			}
			return "inc", 1
		},
		Resume:    func(s int, _ Choice) int { return s + 1 },
		Responses: []Response[int]{{"done", func(s int) bool { return s == 0 || s == 3 }, func(s int) bool { return s == 2 }}},
	}
	if _, err := m.Explore(Options{MaxSteps: 1, Schedule: "0,0,0"}); !errors.Is(err, pathLimit(1)) {
		t.Error(err)
	}
}

func TestValueReplayStats(t *testing.T) {
	st, err := twoWriters().Explore(Options{Schedule: "0,0,1,1"})
	if err != nil || !st.Replayed || st.Steps != 4 || st.States != 0 {
		t.Fatal(st, err)
	}
}

func TestRegressionFairStepLimit(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s < 2 {
				return "work", 1
			}
			return "", 0
		},
		Resume:     func(s int, _ Choice) int { return s + 1 },
		Eventually: func(s int) bool { return s == 2 },
	}
	o := Options{Stutter: true, MaxSteps: 1, FairActions: []Action{func(Choice) bool { return true }}}
	_, err := m.Explore(o)
	f, ok := errors.AsType[*Failure](err)
	if !ok || !has[pathLimit](err) {
		t.Fatal(err)
	}
	o.Schedule, o.FairActions = Schedule(f.Reproducer()), nil
	if _, err := m.Explore(o); !has[ProgressError](err) {
		t.Fatal(err)
	}
	if _, err := f.ReplayOptions(); err == nil {
		t.Error("exported a step limit as a progress failure")
	}
}

func TestRegressionResponseFairActions(t *testing.T) {
	for _, trigger := range []bool{false, true} {
		m := Machine[int]{
			Actors:     1,
			Offer:      func(s, _ int) (string, int) { return "go", 1 - s },
			Resume:     func(int, Choice) int { return 1 },
			Eventually: func(s int) bool { return s == 1 },
			Responses: []Response[int]{{
				Name: "respond",
				When: func(int) bool {
					if trigger {
						panic("when")
					}
					return true
				},
				Then: func(int) bool { panic("then") },
			}},
		}
		for _, route := range []string{"", "[]"} {
			opts := Options{Stutter: true, FairActions: []Action{func(Choice) bool { return true }}, Schedule: route}
			_, err := m.Explore(opts)
			f, ok := errors.AsType[*Failure](err)
			if !ok || !has[*panicFailure](err) {
				t.Fatal(err)
			}
			if _, err := f.ReplayOptions(); err == nil {
				t.Error("exported a response panic without fairness")
			}
			opts.FairActions = nil
			_, err = m.Explore(opts)
			if !has[ProgressError](err) {
				t.Fatalf("without fairness: %v", err)
			}
		}
	}
}

// A replay that asks for another step at the limit polls the other
// actors and pending responses before following the requested actor.
func TestRegressionLimitPanic(t *testing.T) {
	for _, callback := range []string{"offer", "delay", "response"} {
		t.Run(callback, func(t *testing.T) {
			m := Machine[int]{Actors: 2,
				Offer: func(s, id int) (string, int) {
					if callback == "offer" && s == 1 && id == 1 {
						panic(callback)
					}
					return "inc", 1
				},
				Resume: func(s int, _ Choice) int { return s + 1 },
			}
			switch callback {
			case "delay":
				m.Delay = func(s int) time.Duration {
					if s == 1 {
						panic(callback)
					}
					return 0
				}
			case "response":
				m.Responses = []Response[int]{{"ready", func(s int) bool {
					if s == 1 {
						panic(callback)
					}
					return false
				}, func(int) bool { return false }}}
				m.Check = func(s int) error { return when(s == 2, Violation("later")) }
			}
			_, err := m.Explore(Options{MaxSteps: 1, Schedule: "0,0"})
			f, ok := errors.AsType[*Failure](err)
			if !ok || !has[*panicFailure](err) || len(f.Path) != 1 {
				t.Fatal(err)
			}
			var source bytes.Buffer
			if err := f.WriteRegression(&source, "demo", "TestFound", "newPlan"); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Explore(regressionOptions(t, source.String())); !f.Matches(err) {
				t.Errorf("generated regression returned %v\n%s", err, source.String())
			}
		})
	}
}

// A MaxSteps witness may finish obligations already open at the bound.
// A later trigger cannot justify replaying any more of the suffix.
func TestReplayResolvedWitness(t *testing.T) {
	for _, eventually := range []bool{false, true} {
		calls := 0
		m := Machine[int]{
			Actors: 1,
			Offer:  func(int, int) (string, int) { return "advance", 1 },
			Resume: func(s int, _ Choice) int { calls++; return s + 1 },
			Responses: []Response[int]{
				{Name: "first", When: func(s int) bool { return s == 0 }, Then: func(s int) bool { return s == 2 }},
				{Name: "second", When: func(s int) bool { return s == 1 }, Then: func(s int) bool { return s == 3 }},
				{Name: "late", When: func(s int) bool { return s > 1 }, Then: func(int) bool { return false }},
			},
		}
		want := 3
		if eventually {
			m.Eventually = func(s int) bool { return s == 4 }
			want = 4
		}
		r := m.newReplay(Options{MaxSteps: 1})
		if err := r.run(make([]Choice, 1000)); !has[pathLimit](err) || calls != want || len(r.path) != 1 {
			t.Errorf("eventually %v: calls %d, path %d, err %v", eventually, calls, len(r.path), err)
		}
	}
}

// A terminal callback can return or panic with the same error type the
// progress checker uses. Only a genuine progress witness extends replay.
func TestReplayProgressPayloadAtLimit(t *testing.T) {
	for _, payload := range []error{ProgressError{-1}, fmt.Errorf("terminal: %w", ProgressError{-1})} {
		for _, panics := range []bool{false, true} {
			m := Machine[int]{Actors: 1,
				Offer: func(s, a int) (string, int) {
					if s < 2 {
						return "next", 1
					}
					return "", 0
				},
				Resume:     func(s int, c Choice) int { return s + 1 },
				Eventually: func(int) bool { return false },
				Terminal: func(int) error {
					if panics {
						panic(payload)
					}
					return payload
				},
			}
			for range 2 {
				stats, err := m.Explore(Options{MaxSteps: 1, Schedule: "0,0"})
				if !errors.Is(err, pathLimit(1)) || stats.Steps != 1 {
					t.Errorf("panic=%v %v: %d steps, %v", panics, payload, stats.Steps, err)
				}
				m.Responses = []Response[int]{{"done", func(int) bool { return true }, m.Eventually}}
				m.Eventually = nil
			}
		}
	}
}
