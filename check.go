package schedtest

import "testing"

// Check explores a named or inline scenario inside Run or RunBenchmark.
// Unsupported operations fail the test during compilation.
func Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	return ModelConfig{}.Check(t, setup, opts)
}

// Check searches a compiled scenario using cfg. Use [RunWithVariants]
// when cfg changes the source seen by the model.
func (cfg ModelConfig) Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	return cfg.checkScenario(t, setup, nil, opts)
}

// CheckCase copies input into a compiled scenario and searches it.
// Call it inside [Run] or [RunBenchmark].
func CheckCase[Case any](t testing.TB, input Case, setup func(*Scenario, Case), opts Options) Stats {
	t.Helper()
	return ModelConfig{}.checkScenario(t, setup, bindCase(input, setup), opts)
}

// checkMachine reports compilation errors before starting the search.
func checkMachine[S comparable](t testing.TB, m Machine[S], err error, opts Options) Stats {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("schedtest: compiled scenarios")
	return m.Search(t, opts)
}
