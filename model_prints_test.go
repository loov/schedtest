package schedtest

import (
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestPrintsUnknownCall(t *testing.T) {
	x := ssa.NewConst(nil, types.NewSlice(anyType))
	for _, tt := range []struct {
		pkg, name string
		safe      bool
	}{
		{"fmt", "Appendln", true}, {"fmt", "Fprintf", true}, {"fmt", "Sscan", false}, {"fmt", "Future", false},
		{"log", "Panicf", true}, {"log", "PrintFuture", false},
	} {
		pkg := types.NewPackage(tt.pkg, tt.pkg)
		call := &ssa.CallCommon{Method: types.NewFunc(token.NoPos, pkg, tt.name, nil)}
		if got := prints(call, x, types.Typ[types.Int]); got != tt.safe {
			t.Errorf("%s.%s: got %v", tt.pkg, tt.name, got)
		}
	}
}
