package schedtest

import (
	"errors"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// Check explores a named or inline scenario and fails t on a compilation
// or search error. Call it inside [Run] or [RunBenchmark], or use
// [CompiledTestMain] for the whole package. To search the same scenario
// with several sets of options or a checkpoint, use [Compile].
func Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	return ModelConfig{}.Check(t, setup, opts)
}

// Check searches a compiled scenario using cfg. Use [RunWithVariants]
// when cfg changes the source seen by the model.
func (cfg ModelConfig) Check(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	if err := validateCheck(opts); err != nil {
		t.Fatal(err)
	}
	return cfg.checkScenario(t, setup, nil, opts)
}

// CheckCase copies input into a compiled scenario and searches it.
// Like [Check], it requires a compiled test binary. Use [CompileCase]
// to resume a search from a checkpoint.
func CheckCase[Case any](t testing.TB, input Case, setup func(*Scenario, Case), opts Options) Stats {
	t.Helper()
	return ModelConfig{}.CheckCase(t, input, setup, opts)
}

// CheckCase searches a fixed input using cfg.
func (cfg ModelConfig) CheckCase[Case any](t testing.TB, input Case, setup func(*Scenario, Case), opts Options) Stats {
	t.Helper()
	if err := validateCheck(opts); err != nil {
		t.Fatal(err)
	}
	return cfg.checkScenario(t, setup, bindCase(input, setup), opts)
}

// A checkpoint stores state IDs that only the creating machine can read.
// Check and CheckCase discard that machine when they return.
func validateCheck(opts Options) error {
	if opts.Checkpoint != nil {
		return errors.New("schedtest: a checkpoint requires a reusable machine from Compile or CompileCase")
	}
	return nil
}

// checkMachine reports compilation errors before starting the search.
func checkMachine[S comparable](t testing.TB, m search.Machine[S], err error, opts Options) Stats {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("schedtest: compiled scenarios")
	return m.Search(t, opts)
}
