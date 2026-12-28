package schedtest

import (
	"go/constant"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Check which calls get a binding independently of the fallback, which
// produces the same results. Failed bindings must leave no literals behind.
func TestFrameCallBinding(t *testing.T) {
	fn := new(ssa.Function)
	arg := new(ssa.Parameter)
	one := ssa.NewConst(constant.MakeInt64(1), types.Typ[types.Int])
	text := ssa.NewConst(constant.MakeString("late"), types.Typ[types.String])
	for _, tc := range []struct {
		name      string
		target    ssa.Value
		args      []ssa.Value
		intrinsic *intrinsic
		want      opcode
	}{
		{"empty", fn, nil, nil, callFunc},
		{"direct", fn, []ssa.Value{arg, one}, nil, callFunc},
		{"dynamic", arg, []ssa.Value{one}, nil, slow},
		{"capture", &ssa.Function{FreeVars: []*ssa.FreeVar{{}}}, nil, nil, slow},
		{"wide", fn, []ssa.Value{arg, one, arg}, nil, slow},
		{"interned", fn, []ssa.Value{one, text}, nil, slow},
		{"operation", fn, []ssa.Value{arg}, intrinsics["sync.Mutex.Lock"], modeled},
		{"callee", arg, nil, intrinsics["context.cancel"], slow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := function{slots: map[ssa.Value]int{arg: 1}, ops: []operands{{op: tc.intrinsic}}}
			call := &ssa.Call{Call: ssa.CallCommon{Value: tc.target, Args: tc.args}}
			ok := f.bindInputs(0, call)
			op := f.ops[0]
			if ok != (tc.want != slow) || op.direct != ok || op.bound != tc.want {
				t.Fatal(ok, op.direct, op.bound)
			}
			if !ok && len(f.literals) != 0 {
				t.Fatal("leaked literals", f.literals)
			}
		})
	}
}
