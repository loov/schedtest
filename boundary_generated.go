//go:build schedtest_ssa

package schedtest

import "github.com/loov/schedtest/internal/gosource"

// TrimmedPaths disambiguates a line directive outside its source
// directory from a local declaration at the same absolute filename.
func TrimmedPaths() bool { return gosource.TrimmedPaths() }

// Setup and block signatures are emitted into packages that can shadow
// predeclared identifiers. Resolve their types here instead.
type GoString = string
type GoInt = int
type GoBool = bool
type GoUint64 = uint64

func InvalidContinuation() bool { panic("invalid compiled continuation") }
