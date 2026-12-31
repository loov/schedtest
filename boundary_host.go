//go:build !schedtest_ssa

package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/search"
)

const compiledChild = false

func (ModelConfig) compileScenario(any, *compiledCase, modeCheck) (search.Machine[ModelState], error) {
	return search.Machine[ModelState]{}, errMissingBoundary
}

func (ModelConfig) checkScenario(t testing.TB, _ any, _ *compiledCase, _ Options) Stats {
	t.Helper()
	t.Fatal(errMissingBoundary)
	return Stats{}
}
