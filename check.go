package schedtest

import "testing"

// Check explores a named or inline scenario inside RunTest or RunBenchmark.
// Unsupported operations fail the test during compilation.
func Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	if compiledCheck != nil {
		return compiledCheck(t, setup, opts)
	}
	return ModelConfig{}.Check(t, setup, opts)
}

// Check runs setup using cfg.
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
	t.Log("schedtest: compiled SSA runner")
	return m.Search(t, opts)
}
