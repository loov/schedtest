package schedtest

import (
	"fmt"
	"iter"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Product enumerates every combination, with the last input varying
// fastest. The caller owns each returned slice. With no axes it yields one
// empty combination, and an empty axis yields none.
func Product[T any](axes ...[]T) iter.Seq[[]T] {
	return func(yield func([]T) bool) {
		for _, axis := range axes {
			if len(axis) == 0 {
				return
			}
		}
		row := make([]T, len(axes))
		var visit func(int) bool
		visit = func(i int) bool {
			if i == len(axes) {
				return yield(slices.Clone(row))
			}
			for _, v := range axes[i] {
				row[i] = v
				if !visit(i + 1) {
					return false
				}
			}
			return true
		}
		visit(0)
	}
}

// Pairwise selects a deterministic subset of valid cases that covers every
// pair of factor values present in cases. factors must return the same
// positive number of columns for each case. Each column identifies one input, such
// as the number of slots or the identity of the slow reader.
//
// This greedy selection favors earlier cases on ties. Keep known regressions
// separately when they depend on interactions between three or more inputs.
func Pairwise[T any](cases []T, factors func(T) []int) []T {
	type pair struct{ i, j, x, y int }
	rows := make([][]pair, len(cases))
	missing := map[pair]bool{}
	width := 0
	for k, c := range cases {
		values := factors(c)
		if k == 0 {
			width = len(values)
		}
		if width == 0 || len(values) != width {
			panic("schedtest: expected a fixed positive number of factors")
		}
		for i, x := range values {
			// A diagonal pair covers a single-column matrix.
			for j := i; j < width; j++ {
				if i == j && width > 1 {
					continue
				}
				p := pair{i, j, x, values[j]}
				rows[k] = append(rows[k], p)
				missing[p] = true
			}
		}
	}
	var selected []T
	for len(missing) > 0 {
		best, most := 0, 0
		for i, row := range rows {
			n := 0
			for _, p := range row {
				if missing[p] {
					n++
				}
			}
			if n > most {
				best, most = i, n
			}
		}
		selected = append(selected, cases[best])
		for _, p := range rows[best] {
			delete(missing, p)
		}
		rows[best] = nil
	}
	return selected
}

// CheckCases runs each input as a separately replayable subtest.
// After go test rewrites names, each name must be unique and cannot
// name a parent of another case. For example, "a" and "a/b" conflict.
// Pass all valid inputs or a subset chosen by Pairwise. Every case shares
// opts, including Graph. For checkpoints, keep a separate [CompileCase]
// result for each input and resume the search on that machine.
func CheckCases[T any](t *testing.T, cases []T, name func(T) string, setup func(*Scenario, T), opts Options) {
	t.Helper()
	ModelConfig{}.CheckCases(t, cases, name, setup, opts)
}

// CheckCases runs each named subtest using cfg.
func (cfg ModelConfig) CheckCases[T any](t *testing.T, cases []T, name func(T) string, setup func(*Scenario, T), opts Options) {
	t.Helper()
	labels, err := validateCases(cases, name, opts)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		t.Run(labels[i], func(t *testing.T) { cfg.CheckCase(t, c, setup, opts) })
	}
}

// validateCases checks the whole matrix before starting the first subtest.
func validateCases[T any](cases []T, name func(T) string, opts Options) ([]string, error) {
	if err := validateCheck(opts); err != nil {
		return nil, err
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("schedtest: empty scenario matrix")
	}
	labels := make([]string, len(cases))
	seen := map[string]bool{}
	for i, c := range cases {
		label := name(c)
		key := command.RewriteName(label)
		if label == "" || seen[key] {
			return nil, fmt.Errorf("schedtest: empty or duplicate case name %q", label)
		}
		seen[key] = true
		labels[i] = label
	}
	// A -run pattern selects the parents of a matching subtest too.
	// Check the complete set so the order of the cases does not matter.
	for _, label := range labels {
		key := command.RewriteName(label)
		for i, r := range key {
			if r == '/' && seen[key[:i]] {
				return nil, fmt.Errorf("schedtest: case %q would also replay its parent %q", label, key[:i])
			}
		}
	}
	return labels, nil
}
