//go:build schedtest_ssa

package schedtest

// Managed blocks run in a package that can shadow any predeclared name.
type FrameIndex = int
type FrameResult = bool

func InvalidContinuation() bool { panic("invalid compiled continuation") }
