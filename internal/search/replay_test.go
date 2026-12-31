package search

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestReplayStepLimitProgress checks that a progress replay longer than
// MaxSteps fails unless it shows a progress failure.
func TestReplayStepLimitProgress(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer:      func(int, int) (string, int) { return "inc", 1 },
		Resume:     func(s int, _ Choice) int { return (s + 1) % 3 },
		Eventually: func(s int) bool { return s == 2 },
	}
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0"}); !errors.Is(err, PathLimit(3)) {
		t.Errorf("replay at the limit ended with %v", err)
	}
	st, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0,0,0,0,0,0,0"})
	f, ok := errors.AsType[*Failure](err)
	if !ok || !errors.Is(err, PathLimit(3)) || len(f.Path) != 3 || !st.Replayed {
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
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0"}); !errors.Is(err, PathLimit(3)) {
		t.Error(err)
	}
	steps = 0
	m.Eventually = nil
	m.Responses = []Response[int]{{"complete", func(s int) bool { return s == 0 }, func(s int) bool { return s == 0 }}}
	if _, err := m.Explore(Options{MaxSteps: 3, Schedule: "0,0,0,0"}); !errors.Is(err, PathLimit(3)) {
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
			if !ok || !errors.Is(err, PathLimit(1)) || len(f.Path) != 1 || st.Steps != 1 {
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
	if _, err := m.Explore(Options{MaxSteps: 1, Schedule: "0,0,0"}); !errors.Is(err, PathLimit(1)) {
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
	if !ok || !Has[PathLimit](err) {
		t.Fatal(err)
	}
	o.Schedule, o.FairActions = Schedule(f.Reproducer()), nil
	if _, err := m.Explore(o); !Has[ProgressError](err) {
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
			if !ok || !Has[*PanicFailure](err) {
				t.Fatal(err)
			}
			if _, err := f.ReplayOptions(); err == nil {
				t.Error("exported a response panic without fairness")
			}
			opts.FairActions = nil
			_, err = m.Explore(opts)
			if !Has[ProgressError](err) {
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
			if !ok || !Has[*PanicFailure](err) || len(f.Path) != 1 {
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
		r := NewReplay(m, Options{MaxSteps: 1})
		if err := r.Run(make([]Choice, 1000)); !Has[PathLimit](err) || calls != want || len(r.Path) != 1 {
			t.Errorf("eventually %v: calls %d, path %d, err %v", eventually, calls, len(r.Path), err)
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
				if !errors.Is(err, PathLimit(1)) || stats.Steps != 1 {
					t.Errorf("panic=%v %v: %d steps, %v", panics, payload, stats.Steps, err)
				}
				m.Responses = []Response[int]{{"done", func(int) bool { return true }, m.Eventually}}
				m.Eventually = nil
			}
		}
	}
}

// A panic payload can be a PathLimit, even one smaller than the step
// where the actor panics. The generated replay must reach that step.
func TestRegressionLimitPayload(t *testing.T) {
	for _, payload := range []error{PathLimit(1), fmt.Errorf("wrapped: %w", PathLimit(1))} {
		m := Machine[int]{
			Actors: 1,
			Offer:  func(int, int) (string, int) { return "step", 1 },
			Resume: func(s int, _ Choice) int {
				if s == 1 {
					panic(payload)
				}
				return s + 1
			},
		}
		for _, route := range []string{"", "0,0"} {
			_, err := m.Explore(Options{Schedule: route})
			f, ok := errors.AsType[*Failure](err)
			if !ok || !Has[*PanicFailure](err) {
				t.Fatal(err)
			}
			if m.classify(f.Cause, false, NoCallback).limited {
				t.Error("classified a panic as the step limit")
			}
			var source bytes.Buffer
			if err := f.WriteRegression(&source, "demo", "TestReplay", "newPlan"); err != nil {
				t.Fatal(err)
			}
			_, again := m.Explore(regressionOptions(t, source.String()))
			if !f.Matches(again) {
				t.Errorf("replaying %v produced %v", payload, again)
			}
		}
	}
}

// A fairness check polls offers on the entire cycle. Without fairness,
// the same path can report a progress failure before polling them.
func TestRegressionFairCyclePanic(t *testing.T) {
	m := Machine[ModelState]{
		Actors: 2,
		Offer: func(s ModelState, id int) (string, int) {
			if s == 1 && id == 1 {
				panic("unselected actor")
			}
			return "step", 1
		},
		Resume:     func(s ModelState, _ Choice) ModelState { return 1 - s },
		Eventually: func(ModelState) bool { return false },
	}
	opts := Options{Schedule: "0,0", FairActions: []Action{func(Choice) bool { return true }}}
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*Failure](err)
	if !ok || !Has[*PanicFailure](err) {
		t.Fatal(err)
	}
	if _, err := f.ReplayOptions(); err == nil {
		t.Error("exported an offer panic without fairness")
	}
	BindLabels(&m, []string{"a", "b"})
	var script Commands
	script.Through("a", "step")
	script.Through("a", "step")
	_, err = script.Execute(m, opts, true)
	f, ok = errors.AsType[*Failure](err)
	if !ok || !Has[*PanicFailure](err) {
		t.Fatal(err)
	}
	if err := WriteCompiledScenario(new(bytes.Buffer), "demo", "TestFound", "setup", "schedtest.ModelConfig{}", f); err == nil {
		t.Error("exported a script that needs fairness")
	}
	opts.FairActions = nil
	if _, err := m.Explore(opts); !Has[ProgressError](err) {
		t.Fatalf("without fairness: %v", err)
	}
}
