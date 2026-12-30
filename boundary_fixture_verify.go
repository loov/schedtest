//go:build schedtest_ssa && crosscheck

package schedtest

// Keep a custom search budget or an expected invalid swap local to a single
// reference build. Every other verification error still fails the test.
func fixtureCheck(steps, swap int) modeCheck {
	if steps == 0 && swap < 0 {
		return crossCheck()
	}
	opts := crossOptions{maxSteps: steps}
	if swap >= 0 {
		opts.rejectedSwap = &swap
	}
	return opts.checkModes
}

func probeCheck() modeCheck { return (crossOptions{probe: true}).checkModes }
