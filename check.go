package schedtest

import (
	"reflect"
	"sync"
	"testing"
)

// registeredPlan lets a named scenario run a generated plan without exposing
// its snapshot type.
type registeredPlan interface {
	// Search explores copies of the generated state.
	Search(testing.TB, Options) Stats
	// Replay runs the generated actors as goroutines.
	Replay(*testing.T, Options) Stats
}

var plans sync.Map // key by closure identity, as in observer

// RegisterPlan associates a generated constructor with its named scenario.
// Generated test files call it during initialization.
func RegisterPlan[Snapshot comparable](setup func(*Scenario), build func() Plan[Snapshot]) {
	if compiledOnly {
		return
	}
	key := reflect.ValueOf(setup)
	if _, loaded := plans.LoadOrStore(key, func() registeredPlan { return build() }); loaded {
		panic("schedtest: duplicate scenario plan")
	}
}

// lookupPlan builds a fresh plan for setup or returns nil if no generator
// registered it.
func lookupPlan(setup func(*Scenario)) registeredPlan {
	if compiledOnly {
		return nil
	}
	build, ok := plans.Load(reflect.ValueOf(setup))
	if !ok {
		return nil
	}
	return build.(func() registeredPlan)()
}

// Replay runs the generated plan for a named scenario with goroutines.
func Replay(t *testing.T, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	plan := lookupPlan(setup)
	if plan == nil {
		t.Fatal("schedtest: replay requires a generated plan. Use schedtest.Test for native scenarios")
	}
	return plan.Replay(t, opts)
}

// Check explores a named or inline scenario. Inside RunTest or
// RunBenchmark it uses compiled SSA. Otherwise it uses a registered plan when one
// exists and the interpreter otherwise.
// Unsupported operations fail the test during compilation. Use Test for
// the native runner.
func Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	if compiledCheck != nil {
		return compiledCheck(t, setup, opts)
	}
	if plan := lookupPlan(setup); plan != nil {
		t.Log("schedtest: generated runner")
		return plan.Search(t, opts)
	}
	return ModelConfig{}.Check(t, setup, opts)
}

// Check runs setup using cfg, even if a generated plan exists.
// Inside RunTest or RunBenchmark it uses the compiled scenario.
func (cfg ModelConfig) Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	m, err := cfg.Compile(setup)
	return checkMachine(t, m, err, opts)
}

// CheckCase copies input into a scenario and searches it.
func CheckCase[Case any](t testing.TB, input Case, setup func(*Scenario, Case), opts Options) Stats {
	t.Helper()
	m, err := CompileCase(input, setup)
	return checkMachine(t, m, err, opts)
}

// checkMachine reports compilation errors and the number of linked blocks
// before starting the search.
func checkMachine(t testing.TB, m Machine[ModelState], err error, opts Options) Stats {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if compiledCheck != nil {
		t.Log("schedtest: compiled SSA runner")
	} else if m.CompiledBlocks > 0 {
		t.Logf("schedtest: interpreted runner with %d compiled blocks", m.CompiledBlocks)
	} else {
		t.Log("schedtest: interpreted runner")
	}
	return m.Search(t, opts)
}
