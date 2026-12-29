package schedtest

import "testing"

// Check explores a named or inline scenario inside Run or RunBenchmark.
// Unsupported operations fail the test during compilation.
func Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	if compiledCheck != nil {
		return compiledCheck(t, setup, opts)
	}
	return ModelConfig{}.Check(t, setup, opts)
}

// Check searches a compiled scenario using cfg. Use [RunWithVariants]
// when cfg changes the source seen by the model.
func (cfg ModelConfig) Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	m, err := cfg.Compile(setup)
	return checkMachine(t, m, err, opts)
}

// CheckCase copies input into a compiled scenario and searches it.
// Call it inside [Run] or [RunBenchmark].
func CheckCase[Case any](t testing.TB, input Case, setup func(*Scenario, Case), opts Options) Stats {
	t.Helper()
	m, err := CompileCase(input, setup)
	return checkMachine(t, m, err, opts)
}

// checkMachine reports compilation errors before starting the search.
func checkMachine(t testing.TB, m Machine[ModelState], err error, opts Options) Stats {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("schedtest: compiled scenarios")
	return m.Search(t, opts)
}
