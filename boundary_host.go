//go:build !schedtest_ssa

package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search/visited"
)

const compiledChild = false

func (ModelConfig) compileScenario(any, *compiledCase, modeCheck) (Machine[ModelState], error) {
	return Machine[ModelState]{}, errMissingBoundary
}

func (ModelConfig) checkScenario(t testing.TB, _ any, _ *compiledCase, _ Options) Stats {
	t.Helper()
	t.Fatal(errMissingBoundary)
	return Stats{}
}

// Only a compiled child needs to adapt a typed machine to ModelState.
type compiledExecution[S comparable] struct{}

func (*compiledExecution[S]) scratch() *visited.Scratch[S] { return nil }

func (*compiledExecution[S]) scheduling() command.Scheduling { return command.Machine }

func (*compiledExecution[S]) specialized() bool { return false }

func (*compiledExecution[S]) reference() bool { return false }

func (m *Machine[S]) directSearch(Options) searchMethods { return nil }

func (m *Machine[S]) unmodifiedCompiledMachine() bool       { return false }
func (m *Machine[S]) unmodifiedTypedMachine() searchMethods { return nil }

func (*compiledExecution[S]) script() *compiledScript[S] { return nil }

func (*Machine[S]) bindExchange(searchMethods, int, int) {}
