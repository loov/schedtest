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
		f := new(functionCode)
		f.ops = []operands{{size: tc.size, rangeResume: tc.resume}}
		f.slots = map[ssa.Value]int{addr: 0}
		if !f.bindInputs(0, tc.ins) || f.ops[0].bound != tc.want {
			t.Errorf("%T size %d resume %t: got %d, want %d", tc.ins, tc.size, tc.resume, f.ops[0].bound, tc.want)
		}
	}

	array := ssa.NewConst(nil, types.NewPointer(types.NewArray(types.Typ[types.Int], 3)))
	n := ssa.NewConst(constant.MakeInt64(2), types.Typ[types.Int])
	f := new(functionCode)
	f.ops = make([]operands, 3)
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
		{"empty string", fn, []ssa.Value{arg, ssa.NewConst(constant.MakeString(""), text.Type())}, nil, callFunc},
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
			f := new(functionCode)
			f.ops = []operands{{op: tc.intrinsic}}
			f.slots = map[ssa.Value]int{arg: 1}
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
	f := new(functionCode)
	f.ops = make([]operands, 1)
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
	named := types.NewNamed(types.NewTypeName(token.NoPos, nil, "Reason", nil), types.Typ[types.String], nil)
	for _, typ := range []types.Type{types.Typ[types.String], named} {
		empty := ssa.NewConst(constant.MakeString(""), typ)
		if slot, ok := f.frameInput(empty); !ok || slot != zero {
			t.Errorf("%v empty string: slot %d, bound %t", typ, slot, ok)
		}
		for _, val := range []constant.Value{constant.MakeString("\x00"), constant.MakeInt64(0)} {
			if _, ok := f.frameInput(ssa.NewConst(val, typ)); ok {
				t.Errorf("bound nonempty %v(%v)", typ, val)
			}
		}
	}
	text := ssa.NewConst(constant.MakeString("late"), types.Typ[types.String])
	call := &ssa.Call{Call: ssa.CallCommon{Value: new(ssa.Function), Args: []ssa.Value{c, text}}}
	if f.bindInputs(0, call) || len(f.literals) != 20 {
		t.Fatal("failed binding changed literals", f.literals)
	}
	active := frame{function: &function{functionCode: f}, regs: []int64{42}}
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
		op := &intrinsic{run: func(*executor, behavior, *ssa.CallCommon, words) (int64, outcome) {
			return 37, tc.out
		}}
		v := &executor{mode: tc.mode, t: new(thread)}
		fn := &function{functionCode: new(functionCode)}
		fn.ops = []operands{{bound: modeled, op: op}}
		f := &frame{function: fn, regs: []int64{0}}
		stop, next := (frameOps{}).CallNext(v, f, new(ssa.Call))
		if stop != tc.stop || next != tc.next || f.pc != tc.pc || f.regs[0] != int64(37*tc.pc) {
			t.Errorf("%+v: got stop %v next %v pc %d result %d", tc, stop, next, f.pc, f.regs[0])
		}
	}
}

func blockLookup(blocks map[uint64]compiledBlock) compiledBlocks {
	return func(k uint64) compiledBlock { return blocks[k] }
}

// Repeating a shape adds entries to the function's dispatch table.
// None of the entries should need their own machine-specific closure.
func TestFrameBlockBinding(t *testing.T) {
	f := new(functionCode)
	f.code = make([]ssa.Instruction, 32*frameSpan+1)
	f.ops = make([]operands, len(f.code))
	for j := range f.code {
		f.code[j] = &ssa.UnOp{Op: token.NOT}
	}
	blocks := make(map[uint64]compiledBlock)
	for _, part := range [][]ssa.Instruction{f.code[:frameSpan], f.code[:1]} {
		shape, _, err := frameShape(part)
		if err != nil {
			t.Fatal(err)
		}
		blocks[shape.Key()] = func(*executor, *frame, int) bool { return false }
	}
	lookup := blockLookup(blocks)
	allocs := testing.AllocsPerRun(100, func() { lookup.bind(f) })
	if len(f.bodies) != len(f.code) || allocs > 1 {
		t.Fatalf("bound %d instructions in %g allocations, want one table", len(f.bodies), allocs)
	}
}

// A shared access can park in the middle of a block. Calls that
// temporarily replace the top frame resume there too. Exercise each PC
// with an unaligned start, a full block and a short tail.
func TestFrameBlockResume(t *testing.T) {
	for _, end := range []ssa.Instruction{
		new(ssa.Jump), new(ssa.If), new(ssa.Return), new(ssa.Panic),
		new(ssa.Go), new(ssa.RunDefers), new(ssa.Send), new(ssa.Select),
		&ssa.UnOp{Op: token.ARROW},
	} {
		head := []ssa.Instruction{new(ssa.Call), new(ssa.Store), end}
		full := make([]ssa.Instruction, frameSpan)
		for j := range full {
			full[j] = new(ssa.BinOp)
		}
		tail := []ssa.Instruction{new(ssa.FieldAddr), new(ssa.Return)}
		blocks := make(map[uint64]compiledBlock)
		f := new(functionCode)
		for _, part := range [][]ssa.Instruction{head, full, tail} {
			start := len(f.code)
			f.code = append(f.code, part...)
			shape, n, err := frameShape(part)
			if err != nil || n != len(part) {
				t.Fatalf("%T at %d: size %d, want %d, error %v", end, start, n, len(part), err)
			}
			blocks[shape.Key()] = func(_ *executor, current *frame, entry int) bool {
				if entry < 0 || entry >= n || start+entry != current.pc {
					t.Errorf("%T: pc %d entered block %d at %d", end, current.pc, start, entry)
				}
				current.pc = -1
				return true
			}
		}
		f.ops = make([]operands, len(f.code))
		lookup := blockLookup(blocks)
		lookup.bind(f)
		v := &executor{t: &thread{frames: []frame{{function: &function{functionCode: f}}}}}
		for pc := range f.code {
			v.t.top().pc = pc
			if v.runCompiled() || v.t.top().pc != -1 {
				t.Fatalf("%T: did not resume pc %d", end, pc)
			}
		}
	}
}

// A binding reads the frame at execution. It cannot intern a literal
// early, drop a third result or omit a callee needed by a deferred op.
func TestFrameExitBinding(t *testing.T) {
	arg := new(ssa.Parameter)
	one := ssa.NewConst(constant.MakeInt64(1), types.Typ[types.Int])
	late := ssa.NewConst(constant.MakeString("late"), types.Typ[types.String])
	ret := func(results ...ssa.Value) *ssa.Return { return &ssa.Return{Results: results} }
	deferOp := func(args ...ssa.Value) *ssa.Defer { return &ssa.Defer{Call: ssa.CallCommon{Args: args}} }
	for _, tc := range []struct {
		name string
		ins  ssa.Instruction
		op   *intrinsic
		want bool
	}{
		{"pair", ret(arg, one), nil, true},
		{"duplicate", ret(arg, arg), nil, true},
		{"late", ret(one, late), nil, false},
		{"three", ret(one, arg, arg), nil, false},
		{"defer", deferOp(arg), &intrinsic{}, true},
		{"defer constant", deferOp(one), &intrinsic{}, true},
		{"defer late", deferOp(late), &intrinsic{}, false},
		{"defer callee", deferOp(arg), &intrinsic{use: takesCallee}, false},
		{"defer function", deferOp(arg), nil, false},
		{"defer zero", deferOp(), &intrinsic{}, false},
		{"defer two", deferOp(arg, arg), &intrinsic{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := new(functionCode)
			f.slots = map[ssa.Value]int{arg: 3}
			f.ops = []operands{{op: tc.op}}
			if got := f.bindInputs(0, tc.ins); got != tc.want || f.ops[0].direct != tc.want {
				t.Fatal(got, f.ops[0].direct)
			}
			if !tc.want && len(f.literals) != 0 {
				t.Fatal("retained literals", f.literals)
			}
		})
	}
}
