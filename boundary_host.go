//go:build !schedtest_ssa

package schedtest

import "github.com/loov/schedtest/internal/command"

// Only a compiled child needs to adapt a typed machine to ModelState.
type compiledExecution[S comparable] struct {
	workspace *searchScratch[S]
}

func (e *compiledExecution[S]) scratch() *searchScratch[S] { return e.workspace }

func (*compiledExecution[S]) scheduling() command.Scheduling { return command.Machine }

func (*compiledExecution[S]) specialized() bool { return false }

func (*compiledExecution[S]) reference() bool { return false }

func (m *Machine[S]) directSearch(Options) searchMethods { return nil }

func (m *Machine[S]) unmodifiedTypedMachine() searchMethods { return nil }

func (*compiledExecution[S]) script() *compiledScript[S] { return nil }

func (*Machine[S]) bindExchange(searchMethods, int, int) {}
