package linear_test

import (
	"errors"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/linear"
)

// swap models an exchange by returning the new state and the previous value.
func swap(old, x int) (int, int) { return x, old }

// TestSwap checks concurrent atomic exchanges against the sequential swap
// model.
func TestSwap(t *testing.T) {
	schedtest.Run(t, testSwap)
}

func testSwap(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{
		Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			var x atomic.Int32
			x.Store(int32(p.Config))
			linear.Run(s, h, p, func(v int) int { return int(x.Swap(int32(v))) })
		},
	}
	c := linear.Case[int, int]{Config: 3, Actors: linear.Repeat(2, 2, 1, 2)}
	stats := spec.Check(t, c, schedtest.Options{})
	if !stats.Complete || stats.Runs < 16 {
		t.Fatal(stats)
	}
	for _, opts := range []schedtest.Options{{}, {PreemptionBound: new(int)}} {
		if _, err := spec.Minimize(c, opts, linear.Shrink[int, int]{}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestInputChoices finds and replays a failure on the last of 64 possible
// inputs.
func TestInputChoices(t *testing.T) {
	schedtest.Run(t, testInputChoices)
}

func testInputChoices(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			x := p.Config
			linear.Run(s, h, p, func(v int) int {
				old := x
				if v != 63 {
					x = v
				}
				return old
			})
		},
	}
	inputs := make([]int, 64)
	for i := range inputs {
		inputs[i] = i
	}
	c := linear.Case[int, int]{Actors: []linear.Script[int]{{inputs, {0}}}}
	if _, err := spec.Minimize(c, schedtest.Options{MaxRuns: 1}, linear.Shrink[int, int]{}); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Errorf("truncated minimization returned %v", err)
	}
	m, err := spec.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{})
	if err == nil || stats.Runs != 64 {
		t.Fatal(stats, err)
	}
	replay, e := m.ReplayNative(t, err)
	if e != nil || !replay.Reproduced {
		t.Fatal(replay, e)
	}
}

// TestInvalidCase rejects incomplete actor scripts before exploration.
func TestInvalidCase(t *testing.T) {
	schedtest.Run(t, testInvalidCase)
}

func testInvalidCase(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			linear.Run(s, h, p, func(v int) int { return v })
		},
	}
	for _, scripts := range [][]linear.Script[int]{nil, {nil}, {{{}}}} {
		if _, err := spec.Compile(linear.Case[int, int]{Actors: scripts}); err == nil {
			t.Fatal(scripts)
		}
	}
	calls := func(n int, input func(int) int) []linear.Script[int] {
		script := make(linear.Script[int], n)
		for i := range script {
			script[i] = []int{input(i)}
		}
		return []linear.Script[int]{script}
	}
	same := func(int) int { return 0 }
	distinct := func(i int) int { return i }
	for _, tc := range []struct {
		actors []linear.Script[int]
		err    string
	}{
		{calls(64, same), ""},
		{calls(65, same), "more than 64 calls"},
		{calls(64, distinct), ""},
		{append(calls(64, distinct), linear.Script[int]{{64}}), "more than 64 calls"},
		{[]linear.Script[int]{{distinct65()}}, "more than 64 distinct inputs"},
	} {
		_, err := spec.Compile(linear.Case[int, int]{Actors: tc.actors})
		if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("want %q, got %v", tc.err, err)
		}
	}
}

func distinct65() []int {
	inputs := make([]int, 65)
	for i := range inputs {
		inputs[i] = i
	}
	return inputs
}

// TestActorNames gives each actor its own name so a failure shows which
// script made each call.
func TestActorNames(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := swapSpec.Compile(linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(2, 1, 1)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "call0/") {
			t.Fatal(err)
		}
	})
}

// state controls when the faulty exchange returns an incorrect previous
// value. WriteRegression needs it and swapSpec at package level.
type state struct{ Capacity, Value int }

// swapSpec checks an exchange that is wrong whenever Capacity is positive
// and the input is not zero.
var swapSpec = linear.Spec[state, int, int, int]{Initial: func(s state) int { return s.Value }, Step: swap,
	Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[state, int]) {
		x := p.Config.Value
		linear.Run(s, h, p, func(v int) int {
			old := x
			if v != 0 && p.Config.Capacity > 0 {
				return old + 1
			}
			x = v
			return old
		})
	}}

// typecheck compiles src together with this test file, so a regression
// that names a missing declaration fails here instead of in a user's
// package.
func typecheck(t *testing.T, src string) {
	t.Helper()
	// mixed exercises literals for arrays and strings.
	const mixed = `package linear_test
import "github.com/loov/schedtest/linear"
var mixed linear.Spec[[2]int, int, string, int]`
	typecheckRegression(t, "linear_test", src, map[string]any{"linear_test.go": nil, "mixed_test.go": mixed})
}

func typecheckRegression(t *testing.T, pkg, src string, sources map[string]any) {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	sources["regression_test.go"] = src
	for name, text := range sources {
		f, err := parser.ParseFile(fset, name, text, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	cfg := types.Config{Importer: gosource.Importer(".", fset, files)}
	if _, err := cfg.Check(pkg, fset, files, nil); err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
}

// TestMinimize shrinks a faulty exchange to the configuration and calls needed
// to reproduce it.
func TestMinimize(t *testing.T) {
	schedtest.Run(t, testMinimize)
}

func testMinimize(t *testing.T) {
	c := linear.Case[state, int]{Config: state{5, 17}, Actors: linear.Repeat(3, 2, 7, 0)}
	got, err := swapSpec.Minimize(c, schedtest.Options{}, linear.Shrink[state, int]{
		Config: func(s state) []state { return []state{{0, 0}, {1, 0}} },
		Input: func(x int) []int {
			if x > 1 {
				return []int{0, 1}
			}
			return nil
		},
	})
	want := linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(1, 1, 1)}
	if err == nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	failure := err.(*schedtest.Failure)
	var buf strings.Builder
	if e := got.WriteRegression(&buf, "linear_test", "TestSwapFailure", "swapSpec", failure); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(buf.String(), "state{Capacity: 1, Value: 0}") {
		t.Fatal(buf.String())
	}
	typecheck(t, buf.String())

	buf.Reset()
	mixed := linear.Case[[2]int, string]{Config: [2]int{1, -2}, Actors: linear.Repeat(1, 1, "mixed")}
	if e := mixed.WriteRegression(&buf, "linear_test", "TestMixed", "mixed", failure); e != nil {
		t.Fatal(e)
	}
	typecheck(t, buf.String())

	if len(c.Actors) != 3 || c.Actors[0][0][0] != 7 {
		t.Fatal("mutated input")
	}
	m, e := swapSpec.Compile(got)
	if e != nil {
		t.Fatal(e)
	}
	replay, e := m.ReplayNative(t, err)
	if e != nil || !replay.Reproduced {
		t.Fatal(e, replay)
	}
}

// TestRegressionTypes rejects values that the generated test could not
// name or write as constants.
func TestRegressionTypes(t *testing.T) {
	schedtest.Run(t, testRegressionTypes)
}

func testRegressionTypes(t *testing.T) {
	failure := minimizedFailure(t)
	for name, write := range map[string]func() error{
		"other package": func() error {
			return linear.Case[time.Month, int]{}.WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure)
		},
		"pointer": func() error {
			return linear.Case[state, *int]{}.WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure)
		},
		"float": func() error {
			return linear.Case[[2]float32, int]{}.WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure)
		},
		"complex": func() error {
			return linear.Case[int, complex64]{Actors: linear.Repeat[complex64](1, 1, 1i)}.WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure)
		},
		"NaN": func() error {
			return linear.Case[float64, int]{Config: math.NaN()}.WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure)
		},
	} {
		if err := write(); err == nil || !strings.HasPrefix(err.Error(), "linear: ") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// opts has the name of a variable in the generated test.
type opts int

// TestRegressionNames rejects a spec or type that the generated test would
// shadow with its own names.
func TestRegressionNames(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		failure := minimizedFailure(t)
		for _, spec := range []string{"c", "t", "opts", "linear", "schedtest", "testing"} {
			if err := (linear.Case[state, int]{}).WriteRegression(io.Discard, "linear_test", "TestX", spec, failure); err == nil {
				t.Error("accepted a spec named", spec)
			}
		}
		if err := (linear.Case[state, opts]{}).WriteRegression(io.Discard, "linear_test", "TestX", "spec", failure); err == nil {
			t.Error("accepted a type named opts")
		}
	})
}

// TestRegressionProgress checks that a regression keeps the options under
// which a case misses its progress condition.
func TestRegressionProgress(t *testing.T) {
	schedtest.Run(t, testRegressionProgress)
}

func testRegressionProgress(t *testing.T) {
	spec := swapSpec
	spec.Setup = func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[state, int]) {
		done := false
		s.Go("wait", func(a *schedtest.Actor) { a.Step("run"); done = true })
		s.Go("spin", func(a *schedtest.Actor) {
			for {
				a.Step("spin")
			}
		})
		s.Eventually(func() bool { return done && p.Config == (state{}) })
	}
	c := linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(1, 1, 1)}
	m, err := spec.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	for want, o := range map[string]schedtest.Options{
		"Stutter: 0 == 0":  {Stutter: true},
		"WeakFair: 0 == 0": {WeakFair: true},
		"":                 {FairActions: []schedtest.Action{func(schedtest.Choice) bool { return false }}},
	} {
		_, err := m.Explore(o)
		f, ok := err.(*schedtest.Failure)
		if !ok || !errors.As(err, new(schedtest.ProgressError)) {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := c.WriteRegression(&out, "linear_test", "TestX", "spec", f); (err != nil) != (want == "") || !strings.Contains(out.String(), want) {
			t.Errorf("want %q: %v\n%s", want, err, &out)
		}
	}
	var script schedtest.Script
	script.WeakFair = true
	script.Run("wait")
	script.Expect("missing")
	_, err = script.Resolve(m)
	f, ok := err.(*schedtest.Failure)
	if !ok {
		t.Fatal(err)
	}
	if err := c.WriteRegression(io.Discard, "linear_test", "TestX", "spec", f); err == nil {
		t.Error("dropped the expectation of a script")
	}
}

func minimizedFailure(t *testing.T) *schedtest.Failure {
	t.Helper()
	_, err := swapSpec.Minimize(linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(1, 1, 1)}, schedtest.Options{}, linear.Shrink[state, int]{})
	failure, ok := err.(*schedtest.Failure)
	if !ok {
		t.Fatal(err)
	}
	return failure
}

// TestRepeat checks that editing one generated call leaves the other scripts
// and source inputs intact.
func TestRepeat(t *testing.T) {
	inputs := []int{1, 2}
	actors := linear.Repeat(2, 2, inputs...)
	actors[0][0][0] = 42
	if inputs[0] != 1 || actors[0][1][0] != 1 || actors[1][0][0] != 1 {
		t.Fatal(actors)
	}
}

// TestMinimizeSkipsDuplicates runs each distinct candidate once. Removing
// either of two identical actors gives the same case.
func TestMinimizeSkipsDuplicates(t *testing.T) {
	schedtest.Run(t, testMinimizeSkipsDuplicates)
}

func testMinimizeSkipsDuplicates(t *testing.T) {
	compiles := 0
	spec := linear.Spec[int, int, int, int]{Initial: func(n int) int { compiles++; return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			calls := 0
			linear.Run(s, h, p, func(v int) int {
				calls++
				if calls > 1 {
					return -1
				}
				return 0
			})
		},
	}
	_, err := spec.Minimize(linear.Case[int, int]{Actors: linear.Repeat(2, 1, 1)}, schedtest.Options{}, linear.Shrink[int, int]{})
	if err == nil || compiles != 2 {
		t.Fatal(compiles, err)
	}
}

// The budget counts different searches, not copies of a choice that
// Compile collapses into the same mask.
func TestMinimizeRepeatedChoices(t *testing.T) {
	schedtest.Run(t, testMinimizeRepeatedChoices)
}

func testMinimizeRepeatedChoices(t *testing.T) {
	compiles := 0
	spec := linear.Spec[int, int, int, int]{
		Initial: func(n int) int { compiles++; return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			linear.Run(s, h, p, func(x int) int {
				if x == 1 {
					return 0
				}
				return -1
			})
		},
	}
	c := linear.Case[int, int]{Actors: linear.Repeat(1, 1, make([]int, 258)...)}
	small, err := spec.Minimize(c, schedtest.Options{}, linear.Shrink[int, int]{})
	if err == nil || compiles != 1 || len(small.Actors[0][0]) != 1 || len(c.Actors[0][0]) != 258 {
		t.Error(compiles, small, err)
	}

	// Replacing 2 with 1 gives the same choices as removing 2.
	compiles = 0
	c.Actors = linear.Repeat(1, 1, 2, 1, 2)
	small, err = spec.Minimize(c, schedtest.Options{}, linear.Shrink[int, int]{
		Input: func(int) []int { return []int{1} },
	})
	if err == nil || compiles != 3 || !reflect.DeepEqual(small.Actors, linear.Repeat(1, 1, 2)) {
		t.Error(compiles, small, err)
	}
	if !reflect.DeepEqual(c.Actors, linear.Repeat(1, 1, 2, 1, 2)) {
		t.Fatal("modified original choices", c)
	}

	// Earlier calls already assigned IDs 0 and 1. Removing 3 leaves
	// {2,1}, while shrinking 3 to 1 leaves {1,2}. Both are mask 3.
	spec.Setup = func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
		calls, value := 0, 0
		linear.Run(s, h, p, func(x int) int {
			calls++
			old := value
			value = x
			if calls == 3 && x == 3 {
				return -1
			}
			return old
		})
	}
	c.Actors = []linear.Script[int]{{{1}, {2}, {3, 2, 1}}}
	compiles = 0
	want, err := spec.Minimize(c, schedtest.Options{}, linear.Shrink[int, int]{})
	if err == nil {
		t.Fatal("missing failure")
	}
	trials := compiles
	compiles = 0
	small, err = spec.Minimize(c, schedtest.Options{}, linear.Shrink[int, int]{Input: func(x int) []int {
		if x == 3 {
			return []int{1}
		}
		return nil
	}})
	if err == nil || !reflect.DeepEqual(small, want) || compiles != trials {
		t.Errorf("repeated mask: got %d searches and %+v, want %d and %+v: %v", compiles, small, trials, want, err)
	}
}

// TestMinimizeReplayFlag runs a test that minimizes a case and then searches
// the reduced case, once to find a failure and once to replay it as
// schedtest replay does. The flag applies only to the second search.
func TestMinimizeReplayFlag(t *testing.T) {
	schedtest.Run(t, testMinimizeReplayFlag)
}

func testMinimizeReplayFlag(t *testing.T) {
	c := linear.Case[state, int]{Config: state{5, 17}, Actors: linear.Repeat(3, 2, 7, 0)}
	test := func() (linear.Case[state, int], schedtest.Stats, *schedtest.Failure) {
		small, _ := swapSpec.Minimize(c, schedtest.Options{}, linear.Shrink[state, int]{
			Config: func(s state) []state { return []state{{1, 0}} },
		})
		m, err := swapSpec.Compile(small)
		if err != nil {
			t.Fatal(err)
		}
		stats, err := m.Explore(schedtest.Options{})
		f, ok := err.(*schedtest.Failure)
		if !ok {
			t.Fatal(err)
		}
		return small, stats, f
	}
	previous := flag.Lookup("schedtest.replay").Value.String()
	if err := flag.Set("schedtest.replay", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = flag.Set("schedtest.replay", previous) })
	want, _, found := test()
	if err := flag.Set("schedtest.replay", schedtest.Schedule(found.Reproducer())); err != nil {
		t.Fatal(err)
	}
	got, stats, again := test()
	if !reflect.DeepEqual(got, want) || reflect.DeepEqual(got, c) || !stats.Replayed || !found.Matches(again) {
		t.Fatal(got, want, stats, again)
	}
}

// TestMinimizeUnmatchable stops after the first search when its failure
// cannot match a smaller case, such as a step limit.
func TestMinimizeUnmatchable(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		compiles := 0
		spec := swapSpec
		spec.Initial = func(s state) int { compiles++; return s.Value }
		_, err := spec.Minimize(linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(2, 2, 1)}, schedtest.Options{MaxSteps: 1}, linear.Shrink[state, int]{})
		if err == nil || compiles != 1 {
			t.Fatal(compiles, err)
		}
	})
}

// masked hides its value from every way of printing it.
type masked int

func (masked) GoString() string { return "masked" }
func (masked) String() string   { return "masked" }

// TestMinimizeComparesValues tries inputs that print alike as separate
// cases. Only the last suggestion still fails.
func TestMinimizeComparesValues(t *testing.T) {
	schedtest.Run(t, testMinimizeComparesValues)
}

func testMinimizeComparesValues(t *testing.T) {
	spec := linear.Spec[masked, int, masked, int]{
		Initial: func(masked) int { return 0 },
		Step:    func(s int, _ masked) (int, int) { return s, 0 },
		Setup: func(s *schedtest.Scenario, h *schedtest.History[masked, int], p *linear.Plan[masked, masked]) {
			linear.Run(s, h, p, func(x masked) int {
				if p.Config != 1 && x != 1 {
					return 1
				}
				return 0
			})
		},
	}
	got, err := spec.Minimize(linear.Case[masked, masked]{Config: 9, Actors: linear.Repeat[masked](1, 1, 9)}, schedtest.Options{}, linear.Shrink[masked, masked]{
		Config: func(x masked) []masked {
			if x == 9 {
				return []masked{1, 2}
			}
			return nil
		},
		Input: func(x masked) []masked {
			if x == 9 {
				return []masked{1, 2}
			}
			return nil
		},
	})
	if err == nil || got.Config != 2 || got.Actors[0][0][0] != 2 {
		t.Fatal(int(got.Config), int(got.Actors[0][0][0]), err)
	}
}

func TestDynamicInput(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		spec := linear.Spec[int, int, any, int]{Initial: func(int) int { return 0 }, Step: func(int, any) (int, int) { return 0, 0 }, Setup: func(*schedtest.Scenario, *schedtest.History[any, int], *linear.Plan[int, any]) {}}
		for _, bad := range []any{[]int{1}, struct{ X any }{map[int]int{}}} {
			_, err := spec.Compile(linear.Case[int, any]{Actors: linear.Repeat[any](1, 1, bad)})
			if err == nil || !strings.Contains(err.Error(), "comparable") {
				t.Error(err)
			}
		}
	})
}

// A comparable static type can still hold an incomparable map inside
// an interface field. A nil interface at the same position is valid.
func TestNestedDynamicInput(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		type input struct{ Values [2]any }
		spec := linear.Spec[int, int, input, int]{
			Initial: func(int) int { return 0 },
			Step:    func(int, input) (int, int) { return 0, 0 },
			Setup:   func(*schedtest.Scenario, *schedtest.History[input, int], *linear.Plan[int, input]) {},
		}
		c := linear.Case[int, input]{Actors: linear.Repeat(1, 2, input{})}
		c.Actors[0][1][0].Values[1] = map[int]int{}
		if _, err := spec.Compile(c); err == nil || !strings.Contains(err.Error(), "call 1 input must be comparable") {
			t.Fatal(err)
		}
	})
}

func TestBooleanRegression(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		var buf strings.Builder
		c := linear.Case[bool, bool]{Config: true, Actors: linear.Repeat(1, 1, false)}
		if err := c.WriteRegression(&buf, "demo", "TestFound", "spec", minimizedFailure(t)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "true") || strings.Contains(buf.String(), "false") {
			t.Fatal(buf.String())
		}
	})
}

type box[T comparable] struct{ X T }

func TestRegressionTypeSpellings(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		f := minimizedFailure(t)
		if err := (linear.Case[box[int], int]{}).WriteRegression(io.Discard, "linear_test", "TestX", "spec", f); err == nil || !strings.Contains(err.Error(), "generic") {
			t.Errorf("generic: %v", err)
		}
		for _, name := range []string{"uint8", "int32"} {
			if err := (linear.Case[[1]byte, rune]{}).WriteRegression(io.Discard, "demo", "TestX", name, f); err == nil {
				t.Errorf("accepted %q", name)
			}
		}
		if err := (linear.Case[int, int]{}).WriteRegression(io.Discard, "linear", "TestX", "spec", f); err == nil {
			t.Error("allowed self import")
		}
	})
}

// TestRegressionBuiltinCollision exercises both orders of the two bare
// type names that reflection prints alike.
//
//nolint:predeclared // The case needs types that shadow builtin names.
func TestRegressionBuiltinCollision(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		type uint8 int
		type int32 int
		f := minimizedFailure(t)
		if err := (linear.Case[uint8, byte]{}).WriteRegression(io.Discard, "linear_test", "TestX", "spec", f); err == nil {
			t.Error("accepted a type hiding byte's spelling")
		}
		if err := (linear.Case[[1]rune, int32]{}).WriteRegression(io.Discard, "linear_test", "TestX", "spec", f); err == nil {
			t.Error("accepted a type hiding rune's spelling")
		}
		if err := (linear.Case[uint8, uint8]{}).WriteRegression(io.Discard, "linear_test", "TestX", "spec", f); err != nil {
			t.Fatal(err)
		}
	})
}

type signedConfig struct{ X [1]float64 }

func TestMinimizeSignedConfig(t *testing.T) {
	schedtest.Run(t, testMinimizeSignedConfig)
}

func testMinimizeSignedConfig(t *testing.T) {
	spec := linear.Spec[signedConfig, int, int, int]{
		Initial: func(c signedConfig) int {
			if math.Signbit(c.X[0]) {
				return 1
			}
			return 0
		},
		Step: func(s, x int) (int, int) { return s, s },
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[signedConfig, int]) {
			linear.Run(s, h, p, func(int) int { return 0 })
		}}
	neg := signedConfig{[1]float64{math.Copysign(0, -1)}}
	got, err := spec.Minimize(linear.Case[signedConfig, int]{Config: signedConfig{[1]float64{-1}}, Actors: linear.Repeat(1, 1, 1)}, schedtest.Options{}, linear.Shrink[signedConfig, int]{
		Config: func(c signedConfig) []signedConfig {
			if c.X[0] == -1 {
				return []signedConfig{{}, neg}
			}
			return nil
		},
	})
	if err == nil || got.Config != neg || !math.Signbit(got.Config.X[0]) {
		t.Fatalf("got %v, %v", got.Config, err)
	}
}

func TestRegressionShadowedAliases(t *testing.T) {
	schedtest.Run(t, testRegressionShadowedAliases)
}

func testRegressionShadowedAliases(t *testing.T) {
	var out strings.Builder
	c := linear.Case[[1]byte, rune]{Config: [1]byte{255}, Actors: linear.Repeat[rune](1, 1, 'a')}
	if err := c.WriteRegression(&out, "demo", "TestFound", "spec", minimizedFailure(t)); err != nil {
		t.Fatal(err)
	}
	typecheckRegression(t, "demo", out.String(), map[string]any{
		"demo.go": `package demo
import "github.com/loov/schedtest/linear"
type uint8 int
type int32 int
var spec linear.Spec[[1]byte, int, rune, int]`,
	})

	out.Reset()
	shadow := linear.Case[[1]int, string]{Config: [1]int{7}, Actors: linear.Repeat(1, 1, "key")}
	if err := shadow.WriteRegression(&out, "demo", "TestFound", "spec", minimizedFailure(t)); err != nil {
		t.Fatal(err)
	}
	typecheckRegression(t, "demo", out.String(), map[string]any{
		"demo.go": `package demo
import "github.com/loov/schedtest/linear"
import "github.com/loov/schedtest/linear/testdata/aliases"
type int bool
type string bool
var spec linear.Spec[[1]aliases.Index, bool, aliases.Label, bool]`,
	})
}

// Repeating a passing shrink should leave enough budget to try the
// smaller failing input, even if the configuration contains a NaN.
func TestMinimizeNaNConfig(t *testing.T) {
	schedtest.Run(t, testMinimizeNaNConfig)
}

func testMinimizeNaNConfig(t *testing.T) {
	compiles := 0
	spec := linear.Spec[signedConfig, int, int, int]{
		Initial: func(signedConfig) int { compiles++; return 0 },
		Step:    swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[signedConfig, int]) {
			linear.Run(s, h, p, func(x int) int {
				if x == 0 {
					return 0
				}
				return -1
			})
		},
	}
	c := linear.Case[signedConfig, int]{Config: signedConfig{[1]float64{math.NaN()}}, Actors: linear.Repeat(1, 1, 2)}
	got, err := spec.Minimize(c, schedtest.Options{}, linear.Shrink[signedConfig, int]{Input: func(x int) []int {
		if x == 2 {
			return append(make([]int, 256), 1)
		}
		return nil
	}})
	if err == nil || compiles != 3 || !reflect.DeepEqual(got.Actors, linear.Repeat(1, 1, 1)) {
		t.Fatalf("got %v in %d compilations, %v", got, compiles, err)
	}
}
