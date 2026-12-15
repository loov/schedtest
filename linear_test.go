package schedtest

import (
	"errors"
	"slices"
	"testing"
)

func TestLinearize(t *testing.T) {
	step := func(n int, op string) (int, int) {
		if op == "inc" {
			n++
		}
		return n, n
	}
	ops := []Operation[string, int]{{Start: 1, End: 4, Input: "inc", Output: 2}, {Start: 2, End: 3, Input: "inc", Output: 1}, {Start: 4, End: 5, Input: "get", Output: 2}}
	order, err := Linearize(0, ops, step)
	if err != nil || !slices.Equal(order, []int{1, 0, 2}) {
		t.Fatal(order, err)
	}
	ops[0].End = 2
	var violation Violation
	if _, err := Linearize(0, ops, step); !errors.As(err, &violation) {
		t.Fatal(err)
	}
}
