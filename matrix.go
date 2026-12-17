package schedtest

import (
	"iter"
	"slices"
	"testing"
)

// Product enumerates every combination, with the last input varying
// fastest. The caller owns each returned slice.
func Product[T any](axes ...[]T) iter.Seq[[]T] {
	return func(yield func([]T) bool) {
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
// number of columns for each case. Each column identifies one input, such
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

// CheckCases runs each input as a separately replayable interpreted subtest.
// Names must be unique. Pass all valid inputs or a subset chosen by Pairwise.
func CheckCases[T any](t *testing.T, cases []T, name func(T) string, setup func(*Scenario, T), opts Options) {
	t.Helper()
	if len(cases) == 0 {
		t.Fatal("schedtest: empty scenario matrix")
	}
	seen := map[string]bool{}
	for _, c := range cases {
		label := name(c)
		if label == "" || seen[label] {
			t.Fatalf("schedtest: empty or duplicate case name %q", label)
		}
		seen[label] = true
		t.Run(label, func(t *testing.T) { CheckCase(t, c, setup, opts) })
	}
}
