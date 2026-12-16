// Package model holds helpers for the interpreted runner. [Both] runs one
// scenario on the native and interpreted runners. [Lanes], [InferLanes]
// and [Scratch] declare indexed data for symmetry reduction. [Test],
// [TestCase], [Compile] and [CompileCase] forward to [schedtest.Check],
// [schedtest.CheckCase], [schedtest.Compile] and [schedtest.CompileCase].
package model

import (
	"testing"

	"github.com/loov/schedtest"
)

// Config selects the interpreter and external call replacements.
type Config = schedtest.ModelConfig

// State identifies an immutable snapshot in one compiled machine.
type State = schedtest.ModelState

// Lanes declares a slice indexed by interchangeable actors in a copied
// scenario. Actor first+i owns data[i]. A captured zero-based index
// with a named int type must use that type only for its own index.
// Call once per parallel slice.
// Permuting these actors and their data must preserve every check.
func Lanes[Elem any](s *schedtest.Scenario, first int, data []Elem) {}

// InferLanes declares count interchangeable actors starting at first.
// Each must run the same closure and index each captured slice directly
// by its own zero-based loop variable. Checks and other actors must
// preserve the symmetry. Use Lanes for fields and indirect indexing.
func InferLanes(s *schedtest.Scenario, first, count int) {}

// Scratch declares data dead at every scheduling point. Use it after
// Lanes for temporary buffers that are overwritten before every read.
// Symmetry searches may discard their contents between steps.
func Scratch[Elem any](s *schedtest.Scenario, data []Elem) {}

// Both runs the same setup in two separately selectable subtests.
// Use scenarios with the same clock assumptions in both runners.
func Both(t *testing.T, setup func(*schedtest.Scenario)) {
	t.Helper()
	t.Run("native", func(t *testing.T) { schedtest.Test(t, setup) })
	t.Run("interpreted", func(t *testing.T) { Test(t, setup) })
}

// TestCase supplies a table entry to an interpreted scenario. A pointer to
// a struct is copied into the machine. Its Invariant() bool method, if
// present, is checked after each transition.
func TestCase[Case any](t *testing.T, input Case, setup func(*schedtest.Scenario, Case), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	return schedtest.CheckCase(t, input, setup, options...)
}

// CompileCase accepts scalars, arrays and structs of supported scalars,
// or one pointer to such a value.
func CompileCase[Case any](input Case, setup func(*schedtest.Scenario, Case)) (schedtest.Machine[State], error) {
	return schedtest.CompileCase(input, setup)
}

// Test loads the current package's source, including its tests. The
// scenario can be named or inline. Allocate all shared data in setup.
func Test(t *testing.T, scenario func(*schedtest.Scenario), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	return Config{}.Check(t, scenario, options...)
}

// Compile builds a machine for a scenario in the current package.
// Each State belongs to its machine.
func Compile(scenario func(*schedtest.Scenario)) (schedtest.Machine[State], error) {
	return schedtest.Compile(scenario)
}
