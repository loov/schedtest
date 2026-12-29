//go:build schedtest_ssa

package schedtest

import "github.com/loov/schedtest/internal/gosource"

// TrimmedPaths disambiguates a line directive outside its source
// directory from a local declaration at the same absolute filename.
func TrimmedPaths() bool { return gosource.TrimmedPaths() }

// Packages can shadow predeclared identifiers. Resolve the lookup
// signature in schedtest, independently of the importing package.
type LookupName = string
type LookupLine = int
type LookupFlag = bool
