//go:build crosscheck

package schedtest

// CompileFixture keeps these settings local to one reference build.
func CompileFixture(cfg ModelConfig, setup func(*Scenario), steps, swap int) (Machine[ModelState], error) {
	opts := crossOptions{maxSteps: steps}
	if swap >= 0 {
		opts.rejectedSwap = &swap
	}
	return cfg.compileScenario(setup, nil, opts.checkModes)
}
