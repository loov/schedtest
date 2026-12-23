package schedtest

import (
	"go/types"
	"testing"
)

func TestAssertionPackages(t *testing.T) {
	named := func(path string) types.Type {
		pkg := types.NewPackage(path, "p")
		return types.NewNamed(types.NewTypeName(0, pkg, "T", nil), types.Typ[types.Int], nil)
	}
	a, b := named("a/p"), named("b/p")
	for _, tt := range []struct {
		from, to types.Type
		want     runtimeError
	}{
		{a, b, "interface conversion: interface {} is p.T, not p.T (types from different packages)"},
		{types.NewSlice(a), types.NewSlice(b), "interface conversion: interface {} is []p.T, not []p.T (types from different scopes)"},
		{types.NewPointer(a), types.NewPointer(b), "interface conversion: interface {} is *p.T, not *p.T (types from different scopes)"},
	} {
		v := Executor{image: &image{program: &program{}}}
		v.values = [][]int64{nil, {v.table(tt.from), 0}}
		got := v.assertionError(types.Universe.Lookup("any").Type(), -stackBase-1, tt.to)
		if got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
