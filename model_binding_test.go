package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFrameMemoryBinding(t *testing.T) {
	addr := new(ssa.Parameter)
	load := &ssa.UnOp{Op: token.MUL, X: addr}
	store := &ssa.Store{Addr: addr, Val: addr}
	for _, tc := range []struct {
		ins    ssa.Instruction
		size   int64
		resume bool
		want   opcode
	}{
		{load, 1, false, loadWord},
		{store, 1, false, storeWord},
		{load, 1, true, slow},
		{load, 2, false, slow},
		{store, 2, false, slow},
	} {
		f := function{slots: map[ssa.Value]int{addr: 0}, ops: []operands{{size: tc.size, rangeResume: tc.resume}}}
		if !f.bindInputs(0, tc.ins) || f.ops[0].bound != tc.want {
			t.Errorf("%T size %d resume %t: got %d, want %d", tc.ins, tc.size, tc.resume, f.ops[0].bound, tc.want)
		}
	}

	array := ssa.NewConst(nil, types.NewPointer(types.NewArray(types.Typ[types.Int], 3)))
	n := ssa.NewConst(constant.MakeInt64(2), types.Typ[types.Int])
	f := function{ops: make([]operands, 3)}
	if !f.bindInputs(0, &ssa.Slice{X: array, High: n}) || f.ops[0].total != 3 ||
		f.bindInputs(1, &ssa.Slice{X: array, Low: n}) ||
		f.bindInputs(2, &ssa.Slice{X: array, High: n, Max: n}) {
		t.Fatal("expected only the array prefix to bind")
	}
}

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
		{"step", fn, []ssa.Value{arg, text}, intrinsics["schedtest.Actor.Step"], labeledChoice},
		{"count", fn, []ssa.Value{arg, text, one}, intrinsics["schedtest.Actor.Choose"], labeledChoice},
		{"names", fn, []ssa.Value{arg, text, arg}, intrinsics["schedtest.Actor.ChooseNamed"], labeledChoice},
		{"dynamic label", fn, []ssa.Value{arg, arg, one}, intrinsics["schedtest.Actor.Choose"], slow},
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
