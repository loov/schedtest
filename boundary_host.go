//go:build !schedtest_ssa

package schedtest

// Only a compiled child needs to adapt a typed machine to ModelState.
type compiledExecution struct{}

func (m *Machine[S]) directSearch(Options) searchMethods { return nil }
