package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"slices"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// instruction encodes one SSA instruction. Negative operands select literals
// and the zero opcode sends execution back to the SSA interpreter.
type instruction struct {
	kind      opcode
	branch    bool
	aux       uint16 // integer token or slice element width
	dst, x, y int32
}

// opcode selects the fast path for a common single-word operation.
type opcode uint8

const (
	slow opcode = iota
	address
	fieldLoad
	loadWord
	storeWord
	equal
	unequal
	integerOp
	sliceAddress
	sliceLength
	negate
	nativeBlock
	jump
	branchOp
	modeled // an operation of the model on the object that x points to
	nativeRegion
	callFunc      // x indexes function.calls
	ret           // aux is 1 when x holds the result
	arrayAddress  // x points to an array, aux indexes function.arrays
	narrowInteger // integerOp with aux token|kind<<8 narrowed to the kind
	labeledChoice // x is the actor, y the optional count or names
)

// arrayShape is the length and element width of an array reached through
// a pointer.
type arrayShape struct{ n, size int64 }

// indexLayout uses a negative length for a slice, whose length comes
// from its descriptor. An oversized element must only fail if the
// program reaches the index, after checking an array pointer for nil.
func indexLayout(t types.Type) (n, stride int64, ok bool) {
	var elem types.Type
	switch u := t.Underlying().(type) {
	case *types.Slice:
		n, elem = -1, u.Elem()
	case *types.Pointer:
		arr, array := u.Elem().Underlying().(*types.Array)
		if !array {
			return 0, 0, false
		}
		n, elem = arr.Len(), arr.Elem()
	default:
		return 0, 0, false
	}
	ok = withinLimits(func() { stride = sliceStride(elem) })
	return n, stride, ok
}

// directCall is a call to a function value known at lowering. The callee
// is resolved on first use, since lowering may still be building it.
type directCall struct {
	fn     *ssa.Function
	callee *function
	args   []int32
}

// operand reads a register or, for a negative index, a literal.
func (f *frame) operand(i int32) int64 {
	if i < 0 {
		return f.literals[^i]
	}
	return f.regs[i]
}

const maxPhiMoves = 8

// A negative branch target selects a set of simultaneous register moves.
type phiEdge struct {
	pc    int
	moves []phiMove
}

type phiMove struct{ dst, src int32 }

func (op instruction) successor(cond int64) int32 {
	if cond != 0 {
		return op.dst
	}
	return op.y
}

func (f *frame) target(pc int32) int {
	if pc >= 0 {
		return int(pc)
	}
	return f.phi(f.edges[^pc])
}

func (f *frame) phi(edge phiEdge) int {
	// Read all sources first. A back edge can swap two registers.
	var values [maxPhiMoves]int64
	for j, m := range edge.moves {
		values[j] = f.operand(m.src)
	}
	for j, m := range edge.moves {
		f.regs[m.dst] = values[j]
	}
	return edge.pc
}

// branchTarget binds all phi moves on one edge or leaves the edge to
// branch. The caller rolls back literals and edges if either arm fails.
func (f *function) branchTarget(from *ssa.BasicBlock, index int, input func(ssa.Value) (int32, bool)) (int32, bool) {
	to := from.Succs[index]
	start := f.start[to]
	if _, hasPhi := to.Instrs[0].(*ssa.Phi); !hasPhi {
		return int32(start), true
	}
	pred := slices.Index(to.Preds, from)
	edge := phiEdge{pc: start}
	for _, next := range to.Instrs {
		phi, yes := next.(*ssa.Phi)
		if !yes {
			break
		}
		if len(edge.moves) == maxPhiMoves {
			return 0, false
		}
		src, ok := input(phi.Edges[pred])
		if !ok {
			return 0, false
		}
		edge.moves = append(edge.moves, phiMove{int32(f.slots[phi]), src})
		edge.pc++
	}
	f.edges = append(f.edges, edge)
	return ^int32(len(f.edges) - 1), true
}

// binaryOpcode selects operations that can work directly on register
// words. Only narrowInteger needs the result kind for truncation.
func binaryOpcode(i *ssa.BinOp) (opcode, types.BasicKind) {
	switch i.Op {
	case token.ADD, token.SUB, token.MUL, token.REM, token.AND, token.OR, token.XOR, token.AND_NOT, token.LSS, token.GTR, token.LEQ, token.GEQ:
		t, ok := i.X.Type().Underlying().(*types.Basic)
		if !ok || t.Info()&types.IsInteger == 0 {
			return slow, 0
		}
		if t.Kind() == types.Int && strconv.IntSize == 64 || t.Kind() == types.Int64 {
			return integerOp, 0
		}
		switch i.Op {
		case token.REM, token.LSS, token.GTR, token.LEQ, token.GEQ:
			// These depend on signedness. See binary.
			return slow, 0
		}
		return narrowInteger, t.Kind()
	case token.EQL, token.NEQ:
		// Interface comparisons can panic. Floating point comparisons
		// must account for NaNs and signed zeros inside aggregates.
		if needsGoEquality(i.X.Type()) && !nilConst(i.X) && !nilConst(i.Y) {
			return slow, 0
		}
		if i.Op == token.NEQ {
			return unequal, 0
		}
		return equal, 0
	}
	return slow, 0
}

type registerInput struct {
	value ssa.Value
	slot  int
}

// bindInputs resolves the operands used by a generated frame operation.
// Read the registers anew on each visit, including after a suspension.
// Leave boxing and interning until the original instruction runs.
func (f *function) bindInputs(pc int, ins ssa.Instruction) bool {
	op := &f.ops[pc]
	var bound opcode
	var x, y ssa.Value
	var branch *ssa.BasicBlock
	switch i := ins.(type) {
	case *ssa.Call:
		c := &i.Call
		if op.op.chooses() && (len(c.Args) == 2 || len(c.Args) == 3) {
			label, ok := c.Args[1].(*ssa.Const)
			if ok && label.Value != nil && label.Value.Kind() == constant.String {
				bound, x = labeledChoice, c.Args[0]
				if len(c.Args) == 3 {
					y = c.Args[2]
				}
				break
			}
		}
		if len(c.Args) > 2 {
			return false
		}
		switch {
		case op.op != nil:
			// Cancellation and stop operations also need the callee.
			if op.op.use&takesCallee != 0 {
				return false
			}
			bound = modeled
		case sliceLen(c):
			bound = sliceLength
		default:
			fn, ok := c.Value.(*ssa.Function)
			if !ok || len(fn.FreeVars) != 0 {
				return false
			}
			bound = callFunc
		}
		if len(c.Args) > 0 {
			x = c.Args[0]
		}
		if len(c.Args) > 1 {
			y = c.Args[1]
		}
	case *ssa.Defer:
		// Bind the slot. The defer reads it each time it runs. A call
		// that needs its callee has another word to capture.
		if op.op == nil || op.op.use&takesCallee != 0 || len(i.Call.Args) != 1 {
			return false
		}
		x = i.Call.Args[0]
	case *ssa.Return:
		switch len(i.Results) {
		case 1:
			x = i.Results[0]
		case 2:
			x, y = i.Results[0], i.Results[1]
		default:
			return false
		}
	case *ssa.If:
		x, branch = i.Cond, i.Block()
	case *ssa.Jump:
		branch = i.Block()
	case *ssa.Store:
		if op.size == 1 {
			bound = storeWord
		}
		x, y = i.Addr, i.Val
	case *ssa.UnOp:
		if op.wordLoad(i) {
			bound = loadWord
		}
		x = i.X
	case *ssa.BinOp:
		var kind types.BasicKind
		bound, kind = binaryOpcode(i)
		op.basic = uint8(kind)
		x, y = i.X, i.Y
	case *ssa.FieldAddr:
		x = i.X
	case *ssa.Field:
		x = i.X
	case *ssa.Extract:
		x = i.Tuple
	case *ssa.Slice:
		// An array prefix needs only the base and optional length.
		// This includes make([]T, n, constantCap).
		if i.Low != nil || i.Max != nil {
			return false
		}
		n, _, ok := indexLayout(i.X.Type())
		if !ok || n < 0 {
			return false
		}
		op.total = n
		x, y = i.X, i.High
	case *ssa.IndexAddr:
		n, stride, ok := indexLayout(i.X.Type())
		if !ok {
			return false
		}
		f.ops[pc].total, f.ops[pc].size = n, stride
		x, y = i.X, i.Index
	default:
		return false
	}
	n := len(f.literals)
	ok := true
	if x != nil {
		op.x, ok = f.frameInput(x)
	}
	if ok && y != nil {
		op.y, ok = f.frameInput(y)
	}
	if ok && branch != nil {
		// As in instruction, dst is the first target and y the second.
		edges := len(f.edges)
		var dst int32
		dst, ok = f.branchTarget(branch, 0, f.frameInput)
		op.dst = int(dst)
		if ok && len(branch.Succs) == 2 {
			op.y, ok = f.branchTarget(branch, 1, f.frameInput)
		}
		if !ok {
			f.edges = f.edges[:edges]
		}
	}
	if !ok {
		f.literals = f.literals[:n]
		return false
	}
	op.direct = true
	op.bound = bound
	return true
}

func (op *operands) wordLoad(i *ssa.UnOp) bool {
	return i.Op == token.MUL && op.size == 1 && !op.rangeResume
}

func sliceLen(c *ssa.CallCommon) bool {
	b, ok := c.Value.(*ssa.Builtin)
	if !ok || b.Object() != types.Universe.Lookup("len") {
		return false
	}
	_, ok = c.Args[0].Type().Underlying().(*types.Slice)
	return ok
}

func (f *function) frameInput(x ssa.Value) (int32, bool) {
	if slot, ok := f.slots[x]; ok {
		return int32(slot), true
	}
	c, ok := x.(*ssa.Const)
	if !ok {
		return 0, false
	}
	var word int64
	switch {
	case c.IsNil():
	case c.Value != nil && c.Value.Kind() == constant.String && constant.StringVal(c.Value) == "":
		// Every program reserves word zero for the empty string.
		// Other strings get their IDs when the instruction runs.
	case c.Value != nil && c.Value.Kind() == constant.Bool:
		word = boolWord(constant.BoolVal(c.Value))
	case c.Value != nil && c.Value.Kind() == constant.Int && hasInfo(c.Type(), types.IsInteger):
		word, ok = constant.Int64Val(c.Value)
		if !ok {
			u, ok := constant.Uint64Val(c.Value)
			if !ok {
				return 0, false
			}
			word = int64(u)
		}
	default:
		return 0, false
	}
	// Loop bounds, field values and indexes often reuse the same
	// words. Limit the scan so a long list of distinct constants
	// still takes linear time to bind.
	if i := slices.Index(f.literals[:min(8, len(f.literals))], word); i >= 0 {
		return ^int32(i), true
	}
	f.literals = append(f.literals, word)
	return -int32(len(f.literals)), true
}

// cacheInputs resolves the register operands of instructions that still
// run through eval. Skip wide calls and selects to bound the linear scan.
func (p *program) cacheInputs(f *function) {
	var buf [8]*ssa.Value
	var inputs [len(buf)]registerInput
	for pc, ins := range f.code {
		if f.fast != nil && f.fast[pc].kind != slow {
			continue
		}
		if _, phi := ins.(*ssa.Phi); phi {
			continue
		}
		if p.compiledBlocks != nil && f.bindInputs(pc, ins) {
			continue
		}
		args := ins.Operands(buf[:0])
		if len(args) > len(buf) {
			continue
		}
		var n int
		for _, x := range args {
			if x == nil {
				continue
			}
			if slot, ok := f.slots[*x]; ok {
				inputs[n] = registerInput{*x, slot}
				n++
			}
		}
		f.ops[pc].inputs = p.inputs.save(inputs[:n])
	}
}

// lower translates common SSA operations in place so both execution paths use
// the same program counters.
func (p *program) lower(f *function) {
	f.fast = make([]instruction, len(f.code))
	if p.sharedMemory {
		return
	}
	for pc, ins := range f.code {
		ok := true
		literals, edges := len(f.literals), len(f.edges)
		input := func(x ssa.Value) (int32, bool) {
			if r, found := f.slots[x]; found {
				return int32(r), true
			}
			// Analysis accepts a float constant in a block that never runs.
			if c, constant := x.(*ssa.Const); constant && !floating(c.Type()) {
				f.literals = append(f.literals, p.constant(c))
				return -int32(len(f.literals)), true
			}
			return 0, false
		}
		arg := func(x ssa.Value) int32 {
			slot, bound := input(x)
			ok = ok && bound
			return slot
		}
		target := func(index int) int32 {
			dst, bound := f.branchTarget(ins.Block(), index, input)
			ok = ok && bound
			return dst
		}
		op := instruction{dst: int32(f.ops[pc].dst)}
		switch i := ins.(type) {
		case *ssa.FieldAddr:
			op.kind, op.x, op.y = address, arg(i.X), int32(f.ops[pc].offset)
			if pc+1 < len(f.code) {
				if next, yes := f.code[pc+1].(*ssa.UnOp); yes && next.X == i && f.ops[pc+1].wordLoad(next) {
					op.kind = fieldLoad
				}
			}
		case *ssa.IndexAddr:
			n, size, bound := indexLayout(i.X.Type())
			if !bound {
				continue
			}
			if n < 0 {
				if size > math.MaxUint16 {
					continue
				}
				op.kind, op.x, op.y, op.aux = sliceAddress, arg(i.X), arg(i.Index), uint16(size)
			} else {
				if len(f.arrays) == math.MaxUint16 {
					continue
				}
				f.arrays = append(f.arrays, arrayShape{n, size})
				op.kind, op.x, op.y, op.aux = arrayAddress, arg(i.X), arg(i.Index), uint16(len(f.arrays)-1)
			}
		case *ssa.UnOp:
			if i.Op == token.NOT {
				op.kind, op.x = negate, arg(i.X)
			}
			if f.ops[pc].wordLoad(i) {
				op.kind, op.x = loadWord, arg(i.X)
			}
		case *ssa.Store:
			if f.ops[pc].size == 1 {
				op.kind, op.x, op.y = storeWord, arg(i.Addr), arg(i.Val)
			}
		case *ssa.BinOp:
			var kind types.BasicKind
			op.kind, kind = binaryOpcode(i)
			switch op.kind {
			case slow:
				continue
			case integerOp, narrowInteger:
				op.aux = uint16(i.Op) | uint16(kind)<<8
			}
			op.x, op.y = arg(i.X), arg(i.Y)
		case *ssa.Call:
			if sliceLen(&i.Call) {
				op.kind, op.x = sliceLength, arg(i.Call.Args[0])
				break
			}
			if callee, direct := i.Call.Value.(*ssa.Function); direct && f.ops[pc].op == nil && len(callee.FreeVars) == 0 {
				call := directCall{fn: callee}
				for _, a := range i.Call.Args {
					call.args = append(call.args, arg(a))
				}
				if !ok {
					break
				}
				f.calls = append(f.calls, call)
				op.kind, op.x = callFunc, int32(len(f.calls)-1)
				break
			}
			if f.ops[pc].op == nil || len(i.Call.Args) != 1 {
				continue
			}
			if _, pointer := i.Call.Args[0].Type().Underlying().(*types.Pointer); !pointer {
				continue
			}
			op.kind = modeled
			op.x = arg(i.Call.Args[0])
		case *ssa.Return:
			switch len(i.Results) {
			case 0:
				op.kind = ret
			case 1:
				op.kind, op.x, op.aux = ret, arg(i.Results[0]), 1
			}
		case *ssa.Jump:
			op.kind, op.dst = jump, target(0)
		case *ssa.If:
			op.kind, op.x, op.dst, op.y = branchOp, arg(i.Cond), target(0), target(1)
		}
		if !ok {
			// Drop the operands of an instruction left to the interpreter.
			f.literals, f.edges = f.literals[:literals], f.edges[:edges]
		} else {
			f.fast[pc] = op
			// Keep the branch instruction for other incoming edges and
			// generated blocks, which stop before control flow.
			if op.kind == branchOp && pc > 0 {
				prev := &f.fast[pc-1]
				switch prev.kind {
				case equal, unequal, integerOp, negate:
					prev.branch = prev.dst == op.x
				}
			}
		}
	}
}
