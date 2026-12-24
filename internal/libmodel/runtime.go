package libmodel

import "runtime"

// The wording of panic(nil) depends on the toolchain.
func panicNilText() string { return new(runtime.PanicNilError).Error() }

func PanicNilError(*runtime.PanicNilError) string { return panicNilText() }
func PanicNilRuntimeError(*runtime.PanicNilError) {}

func assertionText(e *runtime.TypeAssertionError) string { return e.Error() }

func TypeAssertionError(e *runtime.TypeAssertionError) string { return assertionText(e) }
func TypeAssertionRuntimeError(*runtime.TypeAssertionError)   {}

// RuntimeError is the value a deferred function recovers from a runtime
// error of the interpreter, such as an index out of range.
type RuntimeError string

func (e RuntimeError) Error() string { return string(e) }

// RuntimeError marks the type as a runtime.Error.
func (RuntimeError) RuntimeError() {}

// Runtime panics of different types cannot share an atomic.Value.
type PlainError string

func (e PlainError) Error() string { return string(e) }
func (PlainError) RuntimeError()   {}

type UnhashableError struct {
	Text string
	Type int64
}

func (e UnhashableError) Error() string { return e.Text }
func (UnhashableError) RuntimeError()   {}

// A negative index hides the limit in the message, but not in equality.
type BoundsError struct {
	Text         string
	Index, Limit int64
	Unsigned     bool
	Code         int64
}

func (e BoundsError) Error() string { return e.Text }
func (BoundsError) RuntimeError()   {}
