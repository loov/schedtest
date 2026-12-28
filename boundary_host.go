//go:build !schedtest_ssa

package schedtest

// Only a compiled child needs to adapt a typed machine to ModelState.
type compiledExecution[S comparable] struct{}

func (*compiledExecution[S]) reference() bool { return false }

func (m *Machine[S]) directSearch(Options) searchMethods { return nil }

func (m *Machine[S]) compiledSource() searchMethods { return nil }

func (*compiledExecution[S]) script() *compiledScript[S] { return nil }
