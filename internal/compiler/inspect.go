package compiler

import "golang.org/x/tools/go/ssa"

// TestHost is set only by fixturetest.Main, before the package build.
// Bind can reserve a prefix for a concrete layout. An empty prefix lets
// the linker share identical factories as usual.
var TestHost interface {
	Fixed(fn *ssa.Function, cfg FixedConfig) (Source, error)
	Bind(fn *ssa.Function, shared bool, rejected error) string
	Files() ([]Source, error)
}
