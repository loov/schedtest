//go:build schedtest_ssa

package schedtest

// ManagedFixture bypasses the selected factory so compiler tests can
// compare its states against independent managed frames.
func ManagedFixture(cfg ModelConfig, setup func(*Scenario)) (Machine[ModelState], error) {
	return managedFixture(cfg, setup, nil)
}

// ManagedCaseFixture uses the same input snapshot as CompileCaseWithConfig.
func ManagedCaseFixture[C any](cfg ModelConfig, input C, setup func(*Scenario, C)) (Machine[ModelState], error) {
	return managedFixture(cfg, setup, bindCase(input, setup))
}

func managedFixture(cfg ModelConfig, setup any, input *compiledCase) (Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		return Machine[ModelState]{}, err
	}
	return b.managed(crossCheck())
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
