//go:build cgo

// Package native has a contract next to C code.
package native

import "C"

// N holds a number.
//
//schedtest:invariant n.V >= 0
type N struct{ V int }
