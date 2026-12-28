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

// A literal index is the complement of its table slot. Reusing an
// earlier word must survive later appends and a failed second operand.
func TestFrameLiterals(t *testing.T) {
	f := &function{ops: make([]operands, 1)}
	input := func(n int64) int32 {
		slot, ok := f.frameInput(ssa.NewConst(constant.MakeInt64(n), types.Typ[types.Int64]))
		if !ok || slot >= 0 {
			t.Fatal(n, slot, ok)
		}
		return slot
	}
	zero, one := input(0), input(1)
	for n := int64(2); n < 20; n++ {
		input(n)
	}
	if input(0) != zero || input(1) != one {
		t.Fatal("duplicated common literals")
	}
	c := ssa.NewConst(constant.MakeBool(true), types.Typ[types.Bool])
	if slot, ok := f.frameInput(c); !ok || slot != one {
		t.Fatal("did not share the encoded word")
	}
	text := ssa.NewConst(constant.MakeString("late"), types.Typ[types.String])
	call := &ssa.Call{Call: ssa.CallCommon{Value: new(ssa.Function), Args: []ssa.Value{c, text}}}
	if f.bindInputs(0, call) || len(f.literals) != 20 {
		t.Fatal("failed binding changed literals", f.literals)
	}
	active := frame{function: f, regs: []int64{42}}
	if active.operand(0) != 42 || active.operand(zero) != 0 || active.operand(one) != 1 {
		t.Fatal("register or literal changed")
	}
}

// A running actor may have entered a callback or spawned another actor.
// Only an ordinary result can go straight to the next instruction.
func TestFrameCallNext(t *testing.T) {
	for _, tc := range []struct {
		out        outcome
		mode       mode
		stop, next bool
		pc         int
	}{
		{finished, inActor, false, true, 1},
		{entered, inActor, false, false, 0},
		{stopped, inActor, true, false, 0},
		{spawned, inActor, true, false, 1},
		{spawned, inSetup, false, false, 1},
	} {
		op := &intrinsic{run: func(*Executor, behavior, *ssa.CallCommon, words) (int64, outcome) {
			return 37, tc.out
		}}
		v := &Executor{mode: tc.mode, t: new(thread)}
		f := &frame{function: &function{ops: []operands{{bound: modeled, op: op}}}, regs: []int64{0}}
		stop, next := (frameOps{}).CallNext(v, f, new(ssa.Call))
		if stop != tc.stop || next != tc.next || f.pc != tc.pc || f.regs[0] != int64(37*tc.pc) {
			t.Errorf("%+v: got stop %v next %v pc %d result %d", tc, stop, next, f.pc, f.regs[0])
		}
	}
}

// Repeating a shape adds entries to the function's dispatch table.
// None of the entries should need their own machine-specific closure.
func TestFrameBlockBinding(t *testing.T) {
	f := &function{code: make([]ssa.Instruction, 32*frameSpan+1)}
	for j := range f.code {
		f.code[j] = &ssa.UnOp{Op: token.NOT}
	}
	blocks := compiledBlocks{}
	for _, part := range [][]ssa.Instruction{f.code[:frameSpan], f.code[:1]} {
		shape, err := frameShape(part)
		if err != nil {
			t.Fatal(err)
		}
		blocks[shape.Key()] = func(*Executor, *frame, int) bool { return false }
	}
	allocs := testing.AllocsPerRun(100, func() { blocks.bind(f) })
	if len(f.bodies) != 33 || allocs > 1 {
		t.Fatalf("bound %d blocks in %g allocations, want 33 blocks in one table", len(f.bodies), allocs)
	}
}
