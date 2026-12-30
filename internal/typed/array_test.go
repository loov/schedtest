package typed

import (
	"go/types"
	"strconv"
	"testing"
)

// A slice can expose indices that the direct accesses to its backing
// array never use. Packing must account for both sets of indices.
func TestPackArrays(t *testing.T) {
	for _, tc := range []struct {
		name    string
		offset  int
		indices uint
		want    int
	}{
		{"common stride", 32, 0, 3},
		{"odd alias", 1, 0, 65},
		{"smaller stride", 32, 16, 5},
		{"unknown index", 32, ^uint(0), 65},
	} {
		t.Run(tc.name, func(t *testing.T) {
			array := func(local bool) *cell {
				a := &cell{typ: types.NewArray(types.Typ[types.Int], 65), local: local, indices: tc.indices}
				a.initArray(65)
				a.member(0)
				a.member(64)
				view := &cell{array: true, backing: a, offset: tc.offset}
				view.member(0)
				return a
			}
			c := compiler{shared: []*cell{array(false)}, locals: []*cell{array(true)}}
			c.packArrays()
			for _, a := range []*cell{c.shared[0], c.locals[0]} {
				if got := a.physicalLen(); got != tc.want {
					t.Errorf("local=%t: packed length %d, want %d", a.local, got, tc.want)
				}
				for _, i := range []int{0, tc.offset, 64} {
					slot, err := strconv.Atoi(a.member(i).subscript)
					if want := i * (tc.want - 1) / 64; err != nil || slot != want {
						t.Errorf("local=%t: index %d uses slot %q, want %d", a.local, i, a.member(i).subscript, want)
					}
				}
			}
		})
	}
}
