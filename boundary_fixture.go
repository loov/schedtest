//go:build schedtest_ssa

package schedtest

import "github.com/loov/schedtest/internal/search"

// ManagedFixture bypasses the selected factory so compiler tests can
// compare its states against independent managed frames.
func ManagedFixture(cfg ModelConfig, setup func(*Scenario)) (search.Machine[ModelState], error) {
	return CompileFixture(cfg, setup, 0, -1)
}

// ManagedCaseFixture uses the same input snapshot as CompileCaseWithConfig.
func ManagedCaseFixture[C any](cfg ModelConfig, input C, setup func(*Scenario, C)) (search.Machine[ModelState], error) {
	return managedFixture(cfg, setup, bindCase(input, setup), crossCheck())
}

// CompileFixture compares the managed reference with the requested
// search budget and the expected first actor in a rejected swap.
func CompileFixture(cfg ModelConfig, setup func(*Scenario), steps, swap int) (search.Machine[ModelState], error) {
	return managedFixture(cfg, setup, nil, fixtureCheck(steps, swap))
}

// CompileCaseProbe uses the ordinary factory and bounds crosscheck to
// one path per mode for tests of the initial state of a large group.
func CompileCaseProbe[C any](input C, setup func(*Scenario, C)) (search.Machine[ModelState], error) {
	return (ModelConfig{}).compileScenario(setup, bindCase(input, setup), probeCheck())
}

// CompileSwapFixture tests the ordinary factory for a deliberately
// invalid actor swap. Verify must identify the requested actor.
func CompileSwapFixture(setup func(*Scenario), left int) (search.Machine[ModelState], error) {
	return (ModelConfig{}).compileScenario(setup, nil, fixtureCheck(0, left))
}

func managedFixture(cfg ModelConfig, setup any, input *compiledCase, check modeCheck) (search.Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		return search.Machine[ModelState]{}, err
	}
	return b.managed(check)
}

const CallbackSlots = callbackSlots

func EntryLabel(m search.Machine[ModelState], s ModelState, id int) string {
	label, ok := managed(m).nativeStep(s, id)
	if !ok {
		panic("missing native entry")
	}
	return label
}

// RejectedSwap returns the left actor of a failed symmetry check, or -1
// if the failure has another cause.
func RejectedSwap(err error) int {
	if v, ok := err.(search.SwapViolation); ok {
		return v.Left
	}
	return -1
}

// WorkspaceCapacity reports idle backing capacity for one search layout.
// This is separate from allocated bytes per search and live model data.
func WorkspaceCapacity[S comparable](m search.Machine[S], compact bool) int {
	held := search.Bind(&m).Execution.Scratch().Retained()
	if compact {
		return held.CompactBytes
	}
	return held.CopyBytes
}

// An anonymous setup inside a test has no package-level Go name.
// Use the physical setup address from the compiler, even for a line directive.
func CompileLiteral(cfg ModelConfig, source string, offset int, input ...any) (search.Machine[ModelState], error) {
	root := compiledRoot{code: &generatedBlocks, source: source, offset: offset, inputs: len(input)}
	var value any
	if len(input) == 1 {
		value = input[0]
	}
	return cfg.prepareMachine(nil, value, &root, nil, nil)
}

// ReplayFixtureHistory uses the same history callback as failure reporting.
func ReplayFixtureHistory(m search.Machine[ModelState], events []Event) {
	search.ReplayHistory(m)(events)
}
