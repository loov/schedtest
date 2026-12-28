//go:build !schedtest_ssa

package modeltest

// Keep the interpreter as the reference for tests that bypass schedgen.
const useInterpreter = true
