package ssac

import "golang.org/x/tools/go/ssa"

// Inspect is installed by the compiler test host before building a package.
// It can bind checks to a concrete snapshot before the factory erases its
// type. A rejected specialization has no prefix.
var Inspect func(fn *ssa.Function, shared bool, prefix string, rejected error) Source

// FixturePrefix reserves stable names for layouts inspected by Go tests.
var FixturePrefix func(fn *ssa.Function, shared bool) string

// LayoutTests are test files that depend on the linked declarations.
var LayoutTests []Source
