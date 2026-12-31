//go:build crosscheck

package schedtest

import (
	"bytes"
	"errors"
	"math"
	"os"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

type hiddenInput int

func (hiddenInput) GoString() string { return "input" }

func TestCrosscheckInputs(t *testing.T) {
	setup := func(s *Scenario, x *hiddenInput) { s.Go("read", func(*Actor) { _ = *x }) }
	count := func() int { n := 0; crossSeen.Range(func(any, any) bool { n++; return true }); return n }
	x := new(hiddenInput)
	*x = hiddenInput(count())
	if _, err := CompileCase(x, setup); err != nil {
		t.Fatal(err)
	}
	before := count()
	(*x)++
	if _, err := CompileCase(x, setup); err != nil {
		t.Fatal(err)
	}
	if count() != before+1 {
		t.Fatal("two inputs shared one crosscheck")
	}
}

func crossMachine() search.Machine[ModelState] {
	return search.Machine[ModelState]{Actors: 1,
		Offer: func(s ModelState, i int) (string, int) {
			if s == 0 {
				return "go", 1
			}
			return "", 0
		},
		Resume: func(s ModelState, c Choice) ModelState { return 1 },
	}
}

func TestCrosscheckReplay(t *testing.T) {
	prev := *search.ReplayFlag
	defer func() { *search.ReplayFlag = prev }()
	*search.ReplayFlag = "0"
	if fail, complete, wrong := (crossOptions{}).compareModes(crossMachine()); fail != nil || !complete || len(wrong) != 0 {
		t.Fatal(fail, complete, wrong)
	}
}

func TestCrosscheckReductions(t *testing.T) {
	m := crossMachine()
	// Keep the exhaustive Verify pass from independently calling Canonical on the initial state.
	m.Offer = func(s ModelState, i int) (string, int) {
		if s == 0 {
			return "go", crossVerify + 1
		}
		return "", 0
	}
	entry, dpor := false, false
	search.Bind(&m).Entry = func(search.Machine[ModelState]) ([]Choice, func(ModelState) bool) { entry = true; return nil, nil }
	m.Canonical = func(s ModelState) ModelState {
		if s == 0 {
			dpor = true
		}
		return s
	}
	m.Access = func(ModelState, int) search.Access { return search.Access{Unknown: true} }
	if fail, complete, wrong := (crossOptions{}).compareModes(m); fail != nil || !complete || len(wrong) != 0 || !entry || !dpor {
		t.Error(fail, complete, wrong, entry, dpor)
	}
}

func TestCrosscheckFailures(t *testing.T) {
	m := crossMachine()
	m.Terminal = func(ModelState) error { return Violation("bug") }
	m.Access = func(ModelState, int) search.Access { panic("broken reduction") }
	if _, _, wrong := (crossOptions{}).compareModes(m); len(wrong) == 0 {
		t.Error("accepted a reduction panic instead of a terminal violation")
	}
}

func TestCrosscheckLarge(t *testing.T) {
	m := crossMachine()
	m.Offer = func(s ModelState, i int) (string, int) {
		if s == 0 {
			return "go", crossRuns + 1
		}
		return "", 0
	}
	m.Access = func(ModelState, int) search.Access { panic("broken reduction") }
	if _, complete, wrong := (crossOptions{}).compareModes(m); complete || len(wrong) == 0 {
		t.Error(complete, wrong)
	}
}

func TestCrosscheckProbe(t *testing.T) {
	m := crossMachine()
	m.Offer = func(s ModelState, i int) (string, int) {
		if s == 0 {
			return "go", 2
		}
		return "", 0
	}
	probe := crossOptions{probe: true}
	if fail, complete, wrong := probe.compareModes(m); fail != nil || complete || len(wrong) != 0 {
		t.Fatal(fail, complete, wrong)
	}
	m.Access = func(ModelState, int) search.Access { panic("broken reduction") }
	if _, _, wrong := probe.compareModes(m); len(wrong) == 0 {
		t.Fatal("bounded probe missed a reduction failure")
	}
}

func TestCrosscheckLinearOverlay(t *testing.T) {
	setup := func(s *Scenario, h *History[int, int]) {
		s.Go("actor", func(*Actor) { h.End(h.Begin(17), 17) })
	}
	for _, cfg := range []ModelConfig{{}, crossConfig()} {

		var calls atomic.Int64
		step := func(state, x int) (int, int) { calls.Store(int64(x)); return state, x }
		if _, err := CompileLinear(cfg, 0, step, setup); err != nil {
			t.Fatal(err)
		}
		want := int64(17)
		if cfg.Overlay != nil {
			want = 23
		}
		if got := calls.Load(); got != want {
			t.Errorf("linear crosscheck called with %d, want %d", got, want)
		}
	}
}

func TestCrosscheckCoverageBudget(t *testing.T) {
	setup := func(s *Scenario, n int) {
		var v int
		s.Go("actor", func(a *Actor) { v = a.Choose("pick", crossRuns+2) })
		s.Cover("goal", func() bool { return v == n })
	}
	for _, n := range []int{crossVerify + 1, crossRuns} {
		if _, err := CompileCase(n, setup); err != nil {
			t.Error(n, err)
		}
	}
}
func TestCrosscheckRetry(t *testing.T) {
	prepare := func(bool) search.Machine[ModelState] {
		m := crossMachine()
		m.Access = func(ModelState, int) search.Access { panic("broken reduction") }
		return m
	}
	for range 2 {
		if err := crossCheck()(ModelConfig{}, prepare, nil, false, prepare); err == nil {
			t.Error("accepted a broken reduction")
		}
	}
}

func TestCrosscheckSigns(t *testing.T) {
	type input struct{ Z [1]complex128 }
	setup := func(*Scenario, *input) {}
	// Reuse the pointer just as a table-driven caller can.
	x := new(input)
	crossSeen.Clear()
	calls := 0
	check := func(z complex128) {
		x.Z[0] = z
		if err := crossCheck()(ModelConfig{}, setup, x, false, func(bool) search.Machine[ModelState] { calls++; return crossMachine() }); err != nil {
			t.Fatal(err)
		}
	}
	neg := math.Copysign(0, -1)
	check(0)
	check(complex(neg, 0))
	check(complex(0, neg))
	check(0)
	if calls != 6 {
		t.Fatalf("prepared %d machines, want two for each of three distinct inputs", calls)
	}
}

func TestCrosscheckExemptions(t *testing.T) {
	left := 1
	fixture := crossOptions{rejectedSwap: &left}
	rejected := search.SwapError(left, "state identity")
	for _, opts := range []Options{{Verify: true, Symmetry: true}, {Verify: true, Auto: true}} {
		if !fixture.expectedSwap(opts, rejected) ||
			(crossOptions{}).expectedSwap(opts, rejected) ||
			fixture.expectedSwap(opts, search.SwapError(0, "state identity")) ||
			fixture.expectedSwap(opts, errors.Join(rejected, errors.New("other error"))) {
			t.Fatalf("wrong swap expectation for %+v", opts)
		}
	}
	if fixture.expectedSwap(Options{Symmetry: true}, rejected) || fixture.expectedSwap(Options{Verify: true}, rejected) {
		t.Fatal("accepted rejection outside symmetry verification")
	}

	const (
		timer    = "github.com/loov/schedtest/internal/modeltest.TestDiscardStoppedTimer.func1"
		scratch  = "github.com/loov/schedtest/internal/modeltest.indexed"
		waiters  = "github.com/loov/schedtest/internal/modeltest.TestWaiters.func1"
		hits     = "github.com/loov/schedtest/examples/race.PageHits"
		batch    = "github.com/loov/schedtest/internal/compiler/testdata/boundary/batch.hits"
		initial  = "github.com/loov/schedtest/internal/compilertest/slices.Initial"
		ready    = "github.com/loov/schedtest/internal/compilertest/boundary_test.initialize"
		snapshot = "github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram.Setup"
		loop     = "github.com/loov/schedtest/internal/modeltest.TestRecoveredRuntimeErrorLoop.func1"
	)
	model := &modelExecution{checkSites: []string{"race.go:17"}}
	hit := &Failure{Cause: Violation(model.checkSites[0])}
	after := func(op string, err error) error {
		return &Failure{Path: []Choice{{Label: op}}, Cause: err}
	}
	limit := after("actor0", Limitation("model: no scheduling point"))
	fault := Fault("example")
	escaped := search.ModelPanic{Fault: fault, Type: "string"}
	assert := &Failure{Cause: Violation("assert failed at program.go:42")}
	for _, test := range []struct {
		name, scenario string
		overlay        bool
		plain, shared  error
		want           bool
	}{
		{"shared invariant", hits, false, nil, hit, true},
		{"first write", ready, false, nil, after("init", hit.Cause), true},
		{"later write", ready, false, nil, after("write", hit.Cause), false},
		{"other worker", ready, false, nil, &Failure{Path: []Choice{{Actor: 1, Label: "init"}}, Cause: hit.Cause}, false},
		{"initial assertion", ready, false, nil, after("init", assert.Cause), false},
		{"array update", initial, false, nil, after("write", hit.Cause), true},
		{"array read", initial, false, nil, after("read", hit.Cause), false},
		{"array other site", initial, false, nil, after("write", assert.Cause), false},
		{"batch invariant", batch, false, nil, hit, true},
		{"batch plain", batch, false, hit, nil, false},
		{"batch other site", batch, false, nil, assert, false},
		{"batch overlay", batch, true, nil, hit, false},
		{"plain invariant", hits, false, hit, nil, false},
		{"other package", "other/race.PageHits", false, nil, hit, false},
		{"other invariant", hits, false, nil, &Failure{Cause: Violation("race.go:23")}, false},
		{"other failure", hits, false, nil, &Failure{Cause: Fault("invariant failed")}, false},
		{"same words in report", hits, false, nil, &Failure{Cause: Deadlock(1), Details: "invariant failed"}, false},
		{"plain limitation", loop, false, limit, nil, true},
		{"shared limitation", loop, false, nil, limit, false},
		{"late limitation", loop, false, after("read", Limitation("model: no scheduling point")), nil, false},
		{"timer stop", timer, false, nil, after("Timer.Stop", escaped), true},
		{"timer reset", timer, false, nil, after("Timer.Reset", escaped), false},
		{"timer fault", timer, false, nil, after("Timer.Stop", fault), false},
		{"timer panic type", timer, false, nil, after("Timer.Stop", search.ModelPanic{Fault: fault, Type: "int"}), false},
		{"scratch read", scratch, false, nil, after("read", fault), true},
		{"scratch write", scratch, false, nil, after("write", fault), false},
		{"scratch panic", scratch, false, nil, after("read", escaped), false},
		{"requires", waiters, false, nil, after("contract", Violation("requires failed")), true},
		{"other waiters violation", waiters, false, nil, after("read", Violation("requires failed")), false},
		{"snapshot overlay", snapshot, true, nil, assert, true},
		{"plain snapshot", snapshot, true, assert, nil, false},
		{"reference assertion", snapshot + "Plain", true, nil, &Failure{Cause: escaped}, true},
		{"reference fault", snapshot + "Plain", true, nil, &Failure{Cause: fault}, false},
		{"reference violation", snapshot + "Plain", true, nil, assert, false},
		{"snapshot panic", snapshot, true, nil, &Failure{Cause: Fault("assert failed")}, false},
		{"unmodified snapshot", snapshot, false, nil, assert, false},
		{"other snapshot", "other/snapshotprogram.Setup", true, nil, assert, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := expectedCrossFailure(test.scenario, test.overlay, model, test.plain, test.shared); got != test.want {
				t.Errorf("exempt = %t, want %t", got, test.want)
			}
		})
	}
}

func TestCrosscheckDynamicBudget(t *testing.T) {
	checkBudgetFailure(t, "github.com/loov/schedtest/internal/compilertest/dynamic.exercise", []Choice{{Label: "actor"}, {Label: "receiver"}, {Label: "leaf"}})
}

func TestCrosscheckFrameBudget(t *testing.T) {
	checkBudgetFailure(t, "github.com/loov/schedtest/internal/compilertest/boundary.frameRecovery", []Choice{{Label: "recover"}, {Label: "loop"}})
}

func checkBudgetFailure(t *testing.T, symbol string, path []Choice) {
	t.Helper()
	var model modelExecution
	model.stepLimit = 40
	limit := Limitation("instruction budget")
	fail := &Failure{Path: path, Cause: limit}
	if !expectedCrossFailure(symbol, false, &model, fail, nil) {
		t.Fatal("shared accesses can split the final step")
	}
	other := slices.Clone(path)
	other[1].Variant = 1
	for _, test := range []struct {
		name          string
		plain, shared error
	}{
		{"shared", nil, fail},
		{"earlier", &Failure{Path: path[:len(path)-1], Cause: limit}, nil},
		{"other choice", &Failure{Path: other, Cause: limit}, nil},
		{"fault", &Failure{Path: path, Cause: Fault("instruction budget")}, nil},
		{"wrapped", &Failure{Path: path, Cause: errors.Join(limit)}, nil},
	} {
		if expectedCrossFailure(symbol, false, &model, test.plain, test.shared) {
			t.Errorf("accepted %s failure", test.name)
		}
	}
	if expectedCrossFailure(symbol, true, &model, fail, nil) {
		t.Fatal("accepted a failure from different source")
	}
	model.stepLimit = instructionLimit
	if expectedCrossFailure(symbol, false, &model, fail, nil) {
		t.Fatal("accepted a failure with the default instruction budget")
	}
}

func crossConfig() ModelConfig {
	src, err := os.ReadFile("crosscheck_test.go")
	if err != nil {
		panic(err)
	}
	return ModelConfig{Overlay: map[string][]byte{"crosscheck_test.go": bytes.Replace(src, []byte("h.Begin(17), 17"), []byte("h.Begin(23), 23"), 1)}}
}

// An incorrect state ID makes every merged search skip the second
// successor. The exhaustive probe alone sees the terminal violation.
func TestCrosscheckExhaustiveFailure(t *testing.T) {
	m := crossMachine()
	m.Offer = func(s ModelState, _ int) (string, int) {
		switch s {
		case 0:
			return "branch", 2
		case 2:
			return "finish", 1
		}
		return "", 0
	}
	m.Resume = func(s ModelState, c Choice) ModelState { return s + 1 + ModelState(c.Variant) }
	search.Bind(&m).StateID = func(ModelState) uint32 { return 1 }
	m.Terminal = func(s ModelState) error {
		if s == 3 {
			return Violation("hidden")
		}
		return nil
	}
	fail, complete, wrong := (crossOptions{}).compareModes(m)
	if fail != nil || !complete || !slices.ContainsFunc(wrong, func(err error) bool { return errors.Is(err, Violation("hidden")) }) {
		t.Error(fail, complete, wrong)
	}
	search.Bind(&m).StateID = nil
	if fail, complete, wrong := (crossOptions{}).compareModes(m); !errors.Is(fail, Violation("hidden")) || !complete || len(wrong) != 0 {
		t.Error(fail, complete, wrong)
	}
	// A reference path that merely hit crossSteps proves nothing.
	m.Resume = func(ModelState, Choice) ModelState { return 0 }
	if fail, complete, wrong := (crossOptions{}).compareModes(m); fail != nil || !complete || len(wrong) != 0 {
		t.Error(fail, complete, wrong)
	}
}

func TestCrosscheckStepLimit(t *testing.T) {
	m := crossMachine()
	m.Offer = func(s ModelState, _ int) (string, int) {
		if s < 3 {
			return "one", 1
		}
		return "", 0
	}
	m.Resume = func(s ModelState, _ Choice) ModelState { return s + 1 }
	for range 2 {
		for _, limit := range []int{0, 2, 3, search.DefaultMaxSteps + 1} {
			fail, complete, wrong := (crossOptions{maxSteps: limit}).compareModes(m)
			if !complete || len(wrong) > 0 || (limit == 2 && !errors.Is(fail, search.PathLimit(2))) || (limit != 2 && fail != nil) {
				t.Errorf("limit=%d progress=%t: failure %v complete=%t disagreements %v", limit, m.Eventually != nil, fail, complete, wrong)
			}
		}
		m.Eventually = func(s ModelState) bool { return s == 3 }
	}
}
