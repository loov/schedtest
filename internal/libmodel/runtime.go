package libmodel

import "runtime"

// The wording of panic(nil) depends on the toolchain.
func panicNilText() string { return new(runtime.PanicNilError).Error() }

func PanicNilError(*runtime.PanicNilError) string { return panicNilText() }
func PanicNilRuntimeError(*runtime.PanicNilError) {}

// RuntimeError is the value a deferred function recovers from a runtime
// error of the interpreter, such as an index out of range.
type RuntimeError string

func (e RuntimeError) Error() string { return string(e) }

// RuntimeError marks the type as a runtime.Error.
func (RuntimeError) RuntimeError() {}
