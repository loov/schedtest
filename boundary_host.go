//go:build !schedtest_ssa

package schedtest

import (
	"testing"
)

const compiledChild = false

func (ModelConfig) compileScenario(any, *compiledCase, modeCheck) (modelMachine, error) {
	return modelMachine{}, errMissingBoundary
}

func (ModelConfig) checkScenario(t testing.TB, _ any, _ *compiledCase, _ Options) Stats {
	t.Helper()
	t.Fatal(errMissingBoundary)
	return Stats{}
}
