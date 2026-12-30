//go:build schedtest_ssa

package schedtest

// ManagedFixture bypasses the selected factory so compiler tests can
// compare its states against independent managed frames.
func ManagedFixture(cfg ModelConfig, setup func(*Scenario)) (Machine[ModelState], error) {
	return CompileFixture(cfg, setup, 0, -1)
}

// ManagedCaseFixture uses the same input snapshot as CompileCaseWithConfig.
func ManagedCaseFixture[C any](cfg ModelConfig, input C, setup func(*Scenario, C)) (Machine[ModelState], error) {
	return managedFixture(cfg, setup, bindCase(input, setup), crossCheck())
}

// CompileFixture compares the managed reference with the requested
// search budget and the expected first actor in a rejected swap.
func CompileFixture(cfg ModelConfig, setup func(*Scenario), steps, swap int) (Machine[ModelState], error) {
	return managedFixture(cfg, setup, nil, fixtureCheck(steps, swap))
}

// CompileCaseProbe uses the ordinary factory and bounds crosscheck to
// one path per mode for tests of the initial state of a large group.
func CompileCaseProbe[C any](input C, setup func(*Scenario, C)) (Machine[ModelState], error) {
	return (ModelConfig{}).compileScenario(setup, bindCase(input, setup), probeCheck())
}

// CompileSwapFixture tests the ordinary factory for a deliberately
// invalid actor swap. Verify must identify the requested actor.
func CompileSwapFixture(setup func(*Scenario), left int) (Machine[ModelState], error) {
	return (ModelConfig{}).compileScenario(setup, nil, fixtureCheck(0, left))
}

func managedFixture(cfg ModelConfig, setup any, input *compiledCase, check modeCheck) (Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		return Machine[ModelState]{}, err
	}
	return b.managed(check)
}

const CallbackSlots = callbackSlots

func EntryLabel(m Machine[ModelState], s ModelState, id int) string {
	label, ok := m.model.nativeStep(s, id)
	if !ok {
		panic("missing native entry")
	}
	return label
}

// RejectedSwap returns the left actor of a failed symmetry check, or -1
// if the failure has another cause.
func RejectedSwap(err error) int {
	if v, ok := err.(swapViolation); ok {
		return v.left
	}
	return -1
}
