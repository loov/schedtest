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
		want     string
	}{
		{a, b, "interface conversion: interface {} is p.T, not p.T (types from different packages)"},
		{types.NewSlice(a), types.NewSlice(b), "interface conversion: interface {} is []p.T, not []p.T (types from different scopes)"},
		{types.NewPointer(a), types.NewPointer(b), "interface conversion: interface {} is *p.T, not *p.T (types from different scopes)"},
	} {
		v := Executor{image: &image{program: &program{}}}
		v.values = [][]int64{nil, {v.table(tt.from), 0}}
		got := v.assertionError(types.Universe.Lookup("any").Type(), -stackBase-1, tt.to).text
		if got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

// A bug in the interpreter itself must not become a recoverable panic
// in the scenario, even when the arithmetic error has the same text.
func TestHostArithmeticPanic(t *testing.T) {
	var a analysis
	defer func() {
		if e := recover(); e == nil {
			t.Fatal("no host panic")
		} else if _, _, _, ok := a.recoverable(e); ok {
			t.Errorf("accepted host panic %v", e)
		}
	}()
	zero := 0
	_ = 1 / zero
}
