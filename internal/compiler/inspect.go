package compiler

import "golang.org/x/tools/go/ssa"

// TestHost is set only by fixturetest.Main, before the package build.
// Bind can reserve a prefix for a concrete layout. An empty prefix lets
// the linker share identical factories as usual.
var TestHost interface {
	Fixed(fn *ssa.Function, cfg FixedConfig) (Source, error)
	Bind(fn *ssa.Function, layout TestLayout) string
	Files() ([]Source, error)
}

// TestLayout describes the default build of a setup. A managed-only
// setup may bypass specialization without producing a rejection.
type TestLayout struct {
	Shared   bool
	Fixed    bool
	Rejected error
}
