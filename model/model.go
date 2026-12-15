// Package model compiles Go scenarios into copied scheduler states.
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
func Lanes[T any](s *schedtest.Scenario, first int, data []T) {}

// InferLanes declares count interchangeable actors starting at first.
// Each must run the same closure and index each captured slice directly
// by its own zero-based loop variable. Checks and other actors must
// preserve the symmetry. Use Lanes for fields and indirect indexing.
func InferLanes(s *schedtest.Scenario, first, count int) {}

// Scratch declares data dead at every scheduling point. Use it after
// Lanes for temporary buffers that are overwritten before every read.
// Symmetry searches may discard their contents between steps.
func Scratch[T any](s *schedtest.Scenario, data []T) {}

// Both runs the same setup in two separately selectable subtests.
// Use scenarios with the same clock assumptions in both runners.
func Both(t *testing.T, setup func(*schedtest.Scenario)) {
	t.Helper()
	t.Run("native", func(t *testing.T) { schedtest.Test(t, setup) })
	t.Run("model", func(t *testing.T) { Test(t, setup) })
}

// TestCase supplies a table entry to a copied scenario. A pointer to
// a struct is copied into the machine. Its Invariant() bool method, if
// present, is checked after each transition.
func TestCase[T any](t *testing.T, input T, setup func(*schedtest.Scenario, T), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	m, err := CompileCase(input, setup)
	if err != nil {
		t.Fatal(err)
	}
	return search(t, m, options)
}

// CompileCase accepts scalars, arrays and structs of supported scalars,
// or one pointer to such a value.
func CompileCase[T any](input T, setup func(*schedtest.Scenario, T)) (schedtest.Machine[State], error) {
	return schedtest.CompileCase(input, setup)
}

// Test loads the current package's source, including its tests. The
// scenario can be named or inline. Allocate all shared data in setup.
func Test(t *testing.T, scenario func(*schedtest.Scenario), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	plan, err := Compile(scenario)
	if err != nil {
		t.Fatal(err)
	}
	return search(t, plan, options)
}
func search(t *testing.T, plan schedtest.Machine[State], options []schedtest.Option) schedtest.Stats {
	t.Helper()
	var opts schedtest.Options
	for _, o := range options {
		o(&opts)
	}
	if opts.Replay {
		t.Fatal("model: use a schedule to replay a copied execution")
	}
	return plan.Search(t, opts)
}

// Compile builds a machine for a scenario in the current package.
// Each State belongs to its machine.
func Compile(scenario func(*schedtest.Scenario)) (schedtest.Machine[State], error) {
	return Config{}.Compile(scenario)
}
