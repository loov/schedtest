//go:build schedtest_ssa

package schedtest

// ManagedFixture bypasses the selected factory so compiler tests can
// compare its states against independent managed frames.
func ManagedFixture(cfg ModelConfig, setup func(*Scenario)) (Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, nil)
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
