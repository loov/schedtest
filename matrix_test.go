package schedtest

import (
	"slices"
	"strconv"
	"testing"
)

func TestPairwise(t *testing.T) {
	type row [4]int
	var cases []row
	for i := range 32 {
		if i%4 != 3 {
			cases = append(cases, row{i % 2, i / 2 % 2, i / 4 % 2, i / 8})
		}
	}
	columns := func(c row) []int { return c[:] }
	got := Pairwise(cases, columns)
	if len(got) >= len(cases) || !slices.Equal(got, Pairwise(cases, columns)) {
		t.Fatal(got)
	}
	for _, c := range cases {
		for i := range c {
			for j := range i {
				if !slices.ContainsFunc(got, func(v row) bool { return v[i] == c[i] && v[j] == c[j] }) {
					t.Fatalf("missing %d,%d for %v", i, j, c)
				}
			}
		}
	}
	single := Pairwise([]int{5, 5, 7}, func(v int) []int { return []int{v} })
	if !slices.Equal(single, []int{5, 7}) {
		t.Fatal(single)
	}
	CheckCases(t, single, strconv.Itoa, func(s *Scenario, n int) {
		s.Go("actor", func(a *Actor) {
			if n != 5 && n != 7 {
				a.Fatal("wrong case")
			}
		})
	}, Options{})
}

func TestProduct(t *testing.T) {
	// Detect an empty product before traversing its trillion prefixes.
	axes := make([][]int, 41)
	for i := range 40 {
		axes[i] = []int{1, 2}
	}
	for range Product(axes...) {
		t.Fatal("late empty axis")
	}
	got := slices.Collect(Product([]int{1, 2}, []int{3, 4}))
	want := [][]int{{1, 3}, {1, 4}, {2, 3}, {2, 4}}
	if !slices.EqualFunc(got, want, slices.Equal[[]int]) {
		t.Fatal(got)
	}
	for range Product([]int{1}, []int{}) {
		t.Fatal("empty axis")
	}
	for range Product([]int{1, 2}) {
		break
	}
	if got := slices.Collect(Product[int]()); len(got) != 1 || len(got[0]) != 0 {
		t.Fatal(got)
	}
}

// TestCaseNames checks that names that go test would rewrite to the same
// subtest name are rejected before any case runs.
func TestCaseNames(t *testing.T) {
	id := func(s string) string { return s }
	opts := Options{Checkpoint: new(Checkpoint)}
	if _, err := validateCases([]string{"a", "b"}, id, opts); err == nil {
		t.Fatal("accepted a shared checkpoint")
	}
	if _, err := validateCases([]string{"a"}, id, opts); err == nil {
		t.Fatal("accepted a checkpoint for a one-shot search")
	}
	for _, pair := range [][]string{
		{"a b", "a_b"}, {"a\tb", "a_b"}, {"a\x00", `a\x00`},
		{"a", "a/b"}, {"a/b", "a"}, {"a b/c", "a_b/c/d/e"}, {"a/b/", "a/b//c"},
	} {
		if _, err := validateCases(pair, id, Options{}); err == nil {
			t.Errorf("accepted %q, which collide after rewriting", pair)
		}
	}
	if _, err := validateCases([]string{"a/b", "a/c", "a/bb", "ab"}, id, Options{}); err != nil {
		t.Errorf("distinct cases: %v", err)
	}
	if _, err := validateCases([]string{"a", ""}, id, Options{}); err == nil {
		t.Fatal("accepted an empty name")
	}
	if got, err := validateCases([]string{"a", "b"}, id, Options{}); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(got, err)
	}
}
