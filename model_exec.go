package schedtest

import (
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"math/bits"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/gosource"

	"golang.org/x/tools/go/ssa"
)

// Executor runs interpreted instructions and compiled register blocks.
// Its memory operations check addresses and track accesses for both.
type Executor struct {
	work           *workspace
	compiledPrefix int // completed instructions before a panic in generated code

	// mapEdits holds private entry lists until the end of the step.
	mapEdits map[int64][]int64

	*image
	t        *thread
	mode     mode
	outer    mode // around the running contract
	resuming bool
	// acted reports that the step has done something that another actor can
	// observe or influence, see gap.
	acted   bool
	resumes string // the gate the actor resumes from, see park
	variant int64
	result  int64
	// contract is the heap size where the running contract started. It may
	// allocate, so it can write addresses from here on. contractDepth is
	// the number of frames at that time.
	contract      int64
	contractDepth int
	keeps         bool // the contract saves what it reads for a later one
	restart       *restart
	contractTemps map[int64]bool // allocations private to contracts during setup
}

// readOnly names the read-only mode the executor is in, for failures.
func (v *Executor) readOnly() string {
	if v.mode == inContract {
		return "contract"
	}
	return "invariant"
}

// runsIn reports whether the executor is in mode m or in a contract there.
func (v *Executor) runsIn(m mode) bool {
	return v.mode == m || v.mode == inContract && v.outer == m
}

// top returns the active call frame of a running thread.
func (t *thread) top() *frame { return &t.frames[len(t.frames)-1] }

// site identifies the current instruction or the gate where the actor is
// waiting.
func (t *thread) site() string {
	if len(t.frames) == 0 {
		return t.gate
	}
	return t.top().site()
}

// position locates the current instruction in the original Go source.
func (f *frame) position() token.Position {
	pos := f.fn.Prog.Fset.Position(f.fn.Pos())
	if f.pc < len(f.code) && f.code[f.pc].Pos().IsValid() {
		pos = f.fn.Prog.Fset.Position(f.code[f.pc].Pos())
	}
	return pos
}

// site formats the file, line and function for a trace.
func (f *frame) site() string {
	pos := f.position()
	return fmt.Sprintf("%s:%d %s", filepath.Base(pos.Filename), pos.Line, f.fn.Name())
}

// push puts captured values and arguments in consecutive registers.
func (v *Executor) push(f *function, captures, args []int64) {
	if len(v.t.frames) > v.depthLimit {
		panic(limitation(fmt.Sprintf("call depth exceeds %d frames", v.depthLimit)))
	}
	if len(captures)+len(args) != len(f.fn.Params)+len(f.fn.FreeVars) {
		panic(limitation("internal error: invalid argument count for " + f.fn.String()))
	}
	regs := v.work.regs(len(v.t.frames), len(f.slots))
	copy(regs, captures)
	copy(regs[len(captures):], args)
	v.t.frames = append(v.t.frames, frame{function: f, regs: regs, base: len(v.t.stack)})
	if v.work != nil {
		v.work.frames = v.t.frames
	}
	if v.log != nil {
		v.log.enter(v.image, v.t)
	}
}

// invoke calls a closure with its captured values before the explicit
// arguments.
func (v *Executor) invoke(fn int64, args ...int64) {
	if fn == 0 {
		panic(nilDereference)
	}
	closure := v.values[fn]
	v.push(v.list[closure[0]], closure[1:], args)
}

// A callback passed directly to a probe or check may be the stop
// function from context.AfterFunc. It has no interpreted frame.
func (v *Executor) runCallback(fn int64, args ...int64) {
	if v.stopFunc(fn) {
		defer v.recoverFailure(nil)
		v.result, _ = v.operate(intrinsics["context.stop"], noGap, nil, words{fn})
		return
	}
	v.invoke(fn, args...)
	v.run()
}

// args evaluates the call operands in order.
func (v *Executor) args(xs []ssa.Value) []int64 {
	return v.arguments(nil, xs)
}

// arguments appends the evaluated operands to dst.
func (v *Executor) arguments(dst []int64, xs []ssa.Value) []int64 {
	for _, x := range xs {
		dst = append(dst, v.eval(x))
	}
	return dst
}

// constant encodes an SSA constant as a register word.
func (p *program) constant(x *ssa.Const) int64 {
	if x.IsNil() || x.Value == nil {
		return 0
	}
	if floating(x.Type()) {
		return p.numberConstant(x.Type().Underlying().(*types.Basic).Kind(), x.Value)
	}
	// SSA can keep the original constant value when it changes the type,
	// for example in T('A') or in a shift by 3.0.
	c := x.Value
	if hasInfo(x.Type(), types.IsInteger) {
		c = constant.ToInt(c)
	}
	switch c.Kind() {
	case constant.Bool:
		return boolWord(constant.BoolVal(c))
	case constant.String:
		return p.str(constant.StringVal(c))
	case constant.Int:
		n, ok := constant.Int64Val(c)
		if isText(x.Type()) {
			if !ok {
				n = utf8.RuneError
			}
			return p.runeString(n)
		}
		if ok {
			return n
		}
		if n, ok := constant.Uint64Val(c); ok {
			return int64(n)
		}
	}
	panic(limitation("unsupported constant " + x.String()))
}

func (op *operands) input(v *Executor, slot int32, x ssa.Value) int64 {
	if op.direct {
		return v.t.top().operand(slot)
	}
	return v.eval(x)
}

func (op *operands) pair(v *Executor, x, y ssa.Value) (int64, int64) {
	if op.direct {
		f := v.t.top()
		return f.operand(op.x), f.operand(op.y)
	}
	return v.eval(x), v.eval(y)
}

// eval reads a value from the active frame or the program's constants.
func (v *Executor) eval(x ssa.Value) int64 {
	switch x := x.(type) {
	case *ssa.Const:
		return v.constant(x)
	case *ssa.Function:
		return v.pack(v.function(x).id)
	case *ssa.Global:
		if _, ok := v.pools[x]; ok {
			return v.globalValues[x]
		}
		if addr := v.receivers[x]; addr != 0 {
			return addr
		}
		panic(limitation("unsupported mutable global " + x.String()))
	}
	f := v.t.top()
	for _, input := range f.ops[f.pc].inputs {
		if input.value == x {
			return f.regs[input.slot]
		}
	}
	// The reference interpreter and phi inputs on slow edges still
	// use the function-wide register map.
	i, ok := f.slots[x]
	if !ok {
		panic(limitation("internal error: unknown operand " + x.String()))
	}
	return f.regs[i]
}

// mutableGlobal reports whether g lives in a heap cell the scenario can
// write.
func (v *Executor) mutableGlobal(g *ssa.Global) bool {
	addr := v.receivers[g]
	return addr != 0 && !v.receiverWords[addr]
}

// boolWord encodes true as one and false as zero.
func boolWord(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// narrow truncates an integer to the width and signedness of t.
func narrow(x int64, t types.Type) int64 {
	if b, ok := t.Underlying().(*types.Basic); ok {
		return narrowKind(x, b.Kind())
	}
	return x
}

// narrowKind wraps x to an integer kind narrower than a register. On a
// 32-bit target that includes int, uint and uintptr.
func narrowKind(x int64, kind types.BasicKind) int64 {
	switch kind {
	case types.Int8:
		return int64(int8(x))
	case types.Int16:
		return int64(int16(x))
	case types.Int32:
		return int64(int32(x))
	case types.Uint8:
		return int64(uint8(x))
	case types.Uint16:
		return int64(uint16(x))
	case types.Uint32:
		return int64(uint32(x))
	case types.Int:
		return int64(int(x))
	case types.Uint, types.Uintptr:
		return int64(uint(x))
	}
	return x
}

// binary evaluates a binary operation using the operands' Go types.
func (v *Executor) binary(i *ssa.BinOp, x, y int64) int64 {
	t := i.X.Type()
	if floating(t) {
		return v.numberBinary(t.Underlying().(*types.Basic).Kind(), i.Op, x, y)
	}
	switch i.Op {
	case token.EQL, token.NEQ:
		equal := x == y
		if types.IsInterface(t) {
			// SSA can compare distinct interfaces without converting either.
			equal = v.equalWords(v.lockerBox(t, x), v.lockerBox(i.Y.Type(), y))
		} else if needsGoEquality(t) {
			equal = v.equalParts(t, v.words(x, width(t)), v.words(y, width(t)), uncomparable)
		}
		return boolWord(equal == (i.Op == token.EQL))
	case token.LSS:
		return boolWord(v.less(t, x, y))
	case token.GTR:
		return boolWord(v.less(t, y, x))
	case token.LEQ:
		return boolWord(!v.less(t, y, x))
	case token.GEQ:
		return boolWord(!v.less(t, x, y))
	}
	if isText(t) && i.Op == token.ADD {
		checkText("string concatenation", int64(len(v.text[x]))+int64(len(v.text[y])))
		return v.str(v.text[x] + v.text[y])
	}
	unsigned := hasInfo(t, types.IsUnsigned)
	if (i.Op == token.SHL || i.Op == token.SHR) && hasInfo(i.Y.Type(), types.IsUnsigned) {
		// An unsigned count can exceed the signed word. Shifting by the
		// full count gives Go's result for counts of 64 or more.
		n := uint64(y)
		switch {
		case i.Op == token.SHL:
			return x << n
		case unsigned:
			return int64(uint64(x) >> n)
		}
		return x >> n
	}
	if y < 0 && (i.Op == token.SHL || i.Op == token.SHR) {
		// Go obtains the map slot before checking the shift count. SSA
		// leaves the update after the shift, unreachable on this path.
		if read, ok := i.X.(*ssa.Lookup); ok && compoundMapUpdate(read, i) {
			v.update(read.X, read.Index, read)
		}
		panic(negativeShift)
	}
	if unsigned {
		switch i.Op {
		case token.QUO:
			if y == 0 {
				panic(divideByZero)
			}
			return int64(uint64(x) / uint64(y))
		case token.REM:
			if y == 0 {
				panic(divideByZero)
			}
			return int64(uint64(x) % uint64(y))
		case token.SHR:
			return int64(uint64(x) >> y)
		}
	}
	return v.Integer(i.Op, x, y)
}

// hasInfo reports whether t is a basic type with any of the given flags.
func hasInfo(t types.Type, info types.BasicInfo) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&info != 0
}

// less orders two register words of type t. Strings compare by text and
// unsigned integers by their unsigned value, not by the raw word.
func (v *program) less(t types.Type, x, y int64) bool {
	switch {
	case isText(t):
		return v.text[x] < v.text[y]
	case hasInfo(t, types.IsUnsigned):
		return uint64(x) < uint64(y)
	}
	return x < y
}

// Integer applies a signed integer operator to two register words.
// Generated blocks also use it when the operation can panic.
func (*Executor) Integer(op token.Token, x, y int64) int64 {
	switch op {
	case token.LSS:
		return boolWord(x < y)
	case token.GTR:
		return boolWord(x > y)
	case token.LEQ:
		return boolWord(x <= y)
	case token.GEQ:
		return boolWord(x >= y)
	case token.ADD:
		return x + y
	case token.SUB:
		return x - y
	case token.MUL:
		return x * y
	case token.QUO:
		if y == 0 {
			panic(divideByZero)
		}
		return x / y
	case token.REM:
		if y == 0 {
			panic(divideByZero)
		}
		return x % y
	case token.AND:
		return x & y
	case token.OR:
		return x | y
	case token.XOR:
		return x ^ y
	case token.AND_NOT:
		return x &^ y
	case token.SHL:
		if y < 0 {
			panic(negativeShift)
		}
		return x << y
	case token.SHR:
		if y < 0 {
			panic(negativeShift)
		}
		return x >> y
	}
	panic(limitation("unsupported operator " + op.String()))
}

// branch stages all phi inputs before assigning registers so a loop edge can
// swap two values.
func (v *Executor) branch(from, to *ssa.BasicBlock) {
	f := v.t.top()
	pred := 0
	for to.Preds[pred] != from {
		pred++
	}
	var buf [8]int64
	values := buf[:0]
	for _, ins := range to.Instrs {
		phi, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		values = append(values, v.eval(phi.Edges[pred]))
	}
	for j, x := range values {
		f.regs[f.slots[to.Instrs[j].(*ssa.Phi)]] = x
	}
	f.pc = f.start[to] + len(values)
}

// memoryGate uses the SSA allocation decision for locals and resolves the
// address at each access to catch aliases through calls and slice elements.
// It gates only Load and Store instructions, each as one step whatever its
// width, so torn reads of multi-word values and the words that copy,
// append, maps and intrinsics that take a slice read or write are not
// interleaved. Those count as acts, so another actor can still come between
// them and what follows. The model's code for a library call is no different,
// see libraryStep.
func (v *Executor) memoryGate(ins ssa.Instruction) bool {
	var ptr ssa.Value
	var kind string
	switch op := ins.(type) {
	case *ssa.UnOp:
		if op.Op != token.MUL {
			return false
		}
		if g, global := op.X.(*ssa.Global); global && !v.mutableGlobal(g) {
			return false
		}
		ptr, kind = op.X, "read"
	case *ssa.Store:
		ptr, kind = op.Addr, "write"
	default:
		if f := v.t.top(); readsMemory(ins, f.ops[f.pc].op != nil) {
			v.act()
		}
		return false
	}
	addr := v.eval(ptr)
	if addr <= 0 || addr >= stackBase {
		return false
	}
	f := v.t.top()
	if f.unshared {
		return false
	}
	if v.mode == inContract {
		// A contract writes only what no other actor can reach.
		if kind == "read" {
			v.act()
		}
		return false
	}
	if v.park(kind, 1) {
		return true
	}
	if v.log != nil {
		for off := range f.ops[f.pc].size {
			v.note(kind, addr+off)
		}
	}
	return false
}

// readsMemory reports whether an instruction other than a load or store
// touches the elements of a map, a slice or a string of bytes. That includes
// the ones that write. modeled tells that the model runs a call itself.
func readsMemory(ins ssa.Instruction, modeled bool) bool {
	switch i := ins.(type) {
	case *ssa.MapUpdate, *ssa.Range, *ssa.Next:
		return true
	case *ssa.Lookup:
		return !isText(i.X.Type())
	case *ssa.Convert:
		return textSliceConversion(i)
	case *ssa.Call:
		if b, ok := i.Call.Value.(*ssa.Builtin); ok {
			switch b.Name() {
			case "append", "copy", "clear", "delete":
				return true
			case "len":
				_, ok := i.Call.Args[0].Type().Underlying().(*types.Map)
				return ok
			}
			return false
		}
		// An intrinsic reads the elements of a slice it takes, such as
		// the variadic arguments of fmt.Sprint.
		return modeled && slices.ContainsFunc(i.Call.Args, func(x ssa.Value) bool {
			_, ok := x.Type().Underlying().(*types.Slice)
			return ok
		})
	}
	return false
}

// instructionLimit bounds the instructions an actor may run between two
// scheduling points, so a loop that never parks fails instead of hanging.
const instructionLimit = 1 << 20

// maxCallDepth bounds the frames of one actor. Go grows stacks on demand,
// so exceeding it is a model limitation rather than a stack overflow.
const maxCallDepth = 128

// limitation is a panic value for Go behavior the interpreter does not
// model. It reports a gap in schedtest, not a bug in the scenario.
type limitation string

// implementsKey caches types.Implements for type assertions to interfaces.
type implementsKey struct {
	typ   types.Type
	iface *types.Interface
}

// limit records a model limitation as the image's failure. checkError
// reports it as a Limitation rather than a Fault.
func (s *image) limit(msg string) {
	s.failure, s.limited = "model: "+msg, true
}

// recoverFailure records a panic from the running actor as the image's
// failure. Scenario panics keep their message. Model limitations and
// host runtime errors from the interpreter are recorded with limit. Call
// it directly with defer.
//
// With a non-nil unwound, a panic that Go lets a deferred function
// recover starts unwinding the top frame instead, and
// recoverFailure sets *unwound.
func (v *Executor) recoverFailure(unwound *bool) {
	e := recover()
	if e == nil {
		return
	}
	if _, blocked := e.(blockedProbe); blocked && v.runsIn(inProbe) {
		return
	}
	site := v.t.site()
	if len(v.t.frames) > 0 {
		// The compiler may run a call before the operand panics.
		if f := v.t.top(); f.unwind == 0 && f.ops[f.pc].early.IsValid() {
			if _, _, _, ok := v.recoverable(e); ok {
				pos := f.fn.Prog.Fset.Position(f.ops[f.pc].early)
				v.limit(fmt.Sprintf("%s:%d %s: %s", filepath.Base(pos.Filename), pos.Line, f.fn.Name(), openOrder))
				return
			}
		}
	}
	if msg, table, typ, ok := v.recoverable(e); ok {
		if unwound != nil && v.unwinds && len(v.t.frames) > 0 && (v.mode != inContract || len(v.t.frames) > v.contractDepth) {
			f := v.t.top()
			f.unwind, f.panicText = f.unwind.panicked(), v.str(site+": "+msg)
			value := v.str(msg)
			storage := sharedBox
			switch e := e.(type) {
			case *boundsPanic:
				storage = freshBox
				defer v.recoverFailure(nil) // allocating the box can hit the heap limit
				value = v.pack(value, e.index.x, e.limit, boolWord(e.index.unsigned), e.code)
			case unhashablePanic:
				value = v.pack(value, e.table)
			case assertionPanic:
				// A second failed assertion has its own pointer even if the
				// message is identical. Allocation can hit the heap limit.
				defer v.recoverFailure(nil)
				addr := v.allocate(1, v.tables[table-1].typ.Underlying().(*types.Pointer).Elem())
				v.Store(addr, v.assertionID(e))
				value = addr
			}
			f.panicValue = v.interfaceBox(table, value, storage)
			// An instruction can panic before it reaches the gate that the
			// actor resumes from. The deferred functions park on their own.
			v.resuming = false
			*unwound = true
			return
		}
		if v.formatting() {
			v.limit(site + ": " + formatPanic)
			return
		}
		if v.projectedPanic != nil {
			switch e := e.(type) {
			case *boundsPanic:
				v.projectPayload(projectedBounds{e.index, e.limit, e.code})
			case assertionPanic:
				v.projectPayload(v.projectTypes(e.from, e.concrete, e.to))
			case unhashablePanic:
				v.projectPayload(v.projectTypes(nil, v.tables[e.table-1].typ, nil))
			case libraryPanic:
				v.projectPayload(msg)
			default:
				v.projectPayload(runtimeError(msg))
			}
		}
		v.failure = site + ": " + msg
		if v.panicType == "" { // panic(nil) already supplied its type
			v.panicType = typ
		}
		return
	}
	switch e := e.(type) {
	case modelPanic:
		v.failure, v.panicType = site+": "+e.Error(), e.typ
	case fatalUnlock:
		if v.projectedPanic != nil {
			*v.projectedPanic = e
		}
		v.failure = site + ": " + string(e)
	case misuse:
		v.failure, v.misused = site+": "+string(e), true
	case contractViolation:
		v.failure = string(e)
		v.violation = true
	case limitation:
		v.limit(site + ": " + string(e))
	case runtime.Error:
		v.limit(fmt.Sprintf("internal error at %s: %v", site, e))
	default:
		v.failure = fmt.Sprintf("%s: %v", site, e)
	}
}

// run executes the current actor until it parks or exits.
func (v *Executor) run() {
	if v.blockBinders != nil {
		v.compiledPrefix = 0
		for v.runCompiled() {
		}
	} else {
		for unwound, steps := v.runFrames(0); unwound; unwound, steps = v.runFrames(steps + v.compiledPrefix + 1) {
		}
	}
	if len(v.mapEdits) != 0 {
		v.publishMaps()
	}
}

// runFrames runs the current actor until it parks, exits or panics with
// a runtime error that a deferred function may recover. It reports
// whether the actor started unwinding from such an error and the number
// of instructions run so far, which starts at start.
func (v *Executor) runFrames(start int) (unwound bool, steps int) {
	defer v.recoverFailure(&unwound)
	v.compiledPrefix = 0
	limit := v.stepLimit
frames:
	for steps = start; len(v.t.frames) > 0; steps++ {
		f := v.t.top()
		if f.unwind != 0 {
			// Propagating the last panic requires no more actor code.
			// Invoking another deferred call does.
			if len(f.defers) > 0 && steps >= limit {
				panic(limitation(fmt.Sprintf("no scheduling point within %d instructions", limit)))
			}
			if v.unwind(f) {
				return
			}
			continue
		}
		if !v.reference {
			// Only calls and returns change frames. They restart the
			// outer loop, which reloads the top frame.
			fast := f.fast
		dispatch:
			for ; steps < limit; steps++ {
				op := fast[f.pc]
				switch op.kind {
				case nativeRegion:
					// Regions check the budget at back edges. Reserve
					// enough for a final forward path, then interpret
					// one instruction at a time near the limit.
					budget := limit - steps - len(fast) + 1
					if budget <= 0 {
						break dispatch
					}
					steps += f.region(v, &f.pc, f.regs, f.literals, budget) - 1
					continue
				case nativeBlock:
					if int(op.x) > limit-steps {
						// An early instruction may panic within budget.
						break dispatch
					}
					f.native[f.pc](v, &f.pc, f.regs, f.literals)
					steps += int(op.x) - 1
					continue
				case integerOp:
					f.regs[op.dst] = v.Integer(token.Token(op.aux), f.operand(op.x), f.operand(op.y))
				case sliceAddress:
					f.regs[op.dst] = v.Index(f.operand(op.x), f.operand(op.y), int64(op.aux))
				case sliceLength:
					f.regs[op.dst] = v.Len(f.operand(op.x))
				case negate:
					f.regs[op.dst] = boolWord(f.operand(op.x) == 0)
				case slow:
					break dispatch
				case address, fieldLoad:
					base := f.operand(op.x)
					if base == 0 {
						panic(nilDereference)
					}
					addr := base + int64(op.y)
					f.regs[op.dst] = addr
					f.pc++
					// A bound block can replace the load that lowering
					// fused with this address.
					if op.kind == fieldLoad && fast[f.pc].kind == loadWord && steps+1 < limit {
						f.regs[fast[f.pc].dst] = v.Load(addr)
						f.pc++
						steps++
					}
					continue
				case loadWord:
					f.regs[op.dst] = v.Load(f.operand(op.x))
				case storeWord:
					v.Store(f.operand(op.x), f.operand(op.y))
				case equal:
					f.regs[op.dst] = boolWord(f.operand(op.x) == f.operand(op.y))
				case unequal:
					f.regs[op.dst] = boolWord(f.operand(op.x) != f.operand(op.y))
				case modeled:
					site := &f.ops[f.pc]
					x, out := v.operate(site.op, site.gap, &f.code[f.pc].(*ssa.Call).Call, words{f.operand(op.x)})
					if out != finished {
						if v.finish(f, x, out) {
							return
						}
						continue frames
					}
					f.regs[op.dst] = x
				case callFunc:
					call := &f.calls[op.x]
					if call.callee == nil {
						call.callee = v.function(call.fn)
					}
					var buf [8]int64
					args := buf[:0]
					for _, a := range call.args {
						args = append(args, f.operand(a))
					}
					v.push(call.callee, nil, args)
					continue frames
				case ret:
					if v.returnGap() {
						return
					}
					var x int64
					if op.aux != 0 {
						x = f.operand(op.x)
					}
					if len(v.t.frames) == 1 {
						v.t.stack = v.t.stack[:f.base]
						v.t.frames = v.t.frames[:0]
						v.result = x
						return false, steps
					}
					v.pop(x)
					continue frames
				case arrayAddress:
					shape := f.arrays[op.aux]
					f.regs[op.dst] = v.ArrayIndex(f.operand(op.x), f.operand(op.y), shape.n, shape.size)
				case narrowInteger:
					f.regs[op.dst] = narrowKind(v.Integer(token.Token(op.aux&0xff), f.operand(op.x), f.operand(op.y)), types.BasicKind(op.aux>>8))
				case jump:
					f.pc = f.target(op.dst)
					continue
				case branchOp:
					f.pc = f.target(op.successor(f.operand(op.x)))
					continue
				}
				f.pc++
				if op.branch && steps+1 < limit {
					f.pc = f.target(fast[f.pc].successor(f.regs[op.dst]))
					steps++
				}
			}
		}
		if steps >= limit {
			panic(limitation(fmt.Sprintf("no scheduling point within %d instructions", limit)))
		}
		if v.stepSSA(f) {
			return false, steps
		}
	}
	return false, steps
}

// returnGap is the gap before a return that finishes a Once or releases
// the counter of WaitGroup.Go.
func (v *Executor) returnGap() bool {
	if !v.syncState {
		return false
	}
	if n := len(v.t.frames); n > 1 {
		caller := &v.t.frames[n-2]
		return caller.unwind == 0 && caller.ops[caller.pc].op.is("sync.Once.Do") && v.gap("Once.Do")
	}
	return v.t.join != 0 && v.gap("WaitGroup.Go")
}

// pop returns x from the top frame to a caller, which takes it only when
// it is stopped at the call rather than running defers.
func (v *Executor) pop(x int64) {
	f := v.t.top()
	v.t.stack = v.t.stack[:f.base]
	v.t.frames = v.t.frames[:len(v.t.frames)-1]
	caller := v.t.top()
	if call, ok := caller.code[caller.pc].(*ssa.Call); ok && caller.unwind == 0 {
		if caller.ops[caller.pc].op.is("sync.Once.Do") {
			v.Store(v.eval(call.Call.Args[0]), 2)
			v.act()
		}
		caller.regs[caller.ops[caller.pc].dst] = x
		caller.pc++
	}
}

// stepSSA executes one instruction and reports whether the actor stopped.
func (v *Executor) stepSSA(f *frame) bool {
	ins := f.code[f.pc]
	if v.sharedMemory && (v.mode == inActor || v.mode == inContract && v.outer == inActor && v.keeps) && v.memoryGate(ins) {
		return true
	}
	if channelOp(ins) {
		return v.communicate()
	}
	switch i := ins.(type) {
	case *ssa.Jump:
		return frameOps{}.Jump(v, f, i)
	case *ssa.If:
		return frameOps{}.If(v, f, i)
	case *ssa.MapUpdate:
		return frameOps{}.MapUpdate(v, f, i)
	case *ssa.Store:
		return frameOps{}.Store(v, f, i)
	case *ssa.Go:
		return frameOps{}.Go(v, f, i)
	case *ssa.Call:
		return frameOps{}.Call(v, f, i)
	case *ssa.Defer:
		return frameOps{}.Defer(v, f, i)
	case *ssa.RunDefers:
		return frameOps{}.RunDefers(v, f, i)
	case *ssa.Return:
		return frameOps{}.Return(v, f, i)
	case *ssa.Panic:
		return frameOps{}.Panic(v, f, i)
	case *operandCheck:
		return frameOps{}.OperandCheck(v, f, i)
	default:
		value, ok := ins.(ssa.Value)
		if !ok {
			panic(limitation("unsupported instruction " + ins.String()))
		}
		op := &f.ops[f.pc]
		f.regs[op.dst] = v.value(value, op)
		f.pc++
	}
	return false
}

// frameOps implements the operations shared by generated blocks and the
// reference evaluator. Each method accepts a statically typed instruction.
// Actions advance the frame themselves and report whether execution parked.
// Value operations leave the destination and continuation to the caller.
type frameOps struct{}

func (frameOps) Jump(v *Executor, f *frame, i *ssa.Jump) bool {
	if op := &f.ops[f.pc]; op.direct {
		f.pc = f.target(int32(op.dst))
		return false
	}
	v.branch(i.Block(), i.Block().Succs[0])
	return false
}

func (frameOps) If(v *Executor, f *frame, i *ssa.If) bool {
	op := &f.ops[f.pc]
	if op.direct {
		dst := int32(op.dst)
		if f.operand(op.x) == 0 {
			dst = op.y
		}
		f.pc = f.target(dst)
		return false
	}
	j := 0
	if v.eval(i.Cond) == 0 {
		j = 1
	}
	v.branch(i.Block(), i.Block().Succs[j])
	return false
}

func (frameOps) MapUpdate(v *Executor, f *frame, i *ssa.MapUpdate) bool {
	v.update(i.Map, i.Key, i.Value)
	f.pc++
	return false
}

func (frameOps) Store(v *Executor, f *frame, i *ssa.Store) bool {
	op := &f.ops[f.pc]
	if op.bound == storeWord {
		v.Store(f.operand(op.x), f.operand(op.y))
	} else {
		addr, x := op.pair(v, i.Addr, i.Val)
		v.write(addr, op.size, x)
	}
	f.pc++
	return false
}

func (frameOps) Go(v *Executor, f *frame, i *ssa.Go) bool {
	v.startGo(&i.Call)
	f.pc++
	if v.mode != inSetup {
		v.t.gate, v.t.variants = "spawn", delivered
		return true
	}
	return false
}

func (frameOps) Call(v *Executor, f *frame, i *ssa.Call) bool {
	stop, _ := (frameOps{}).CallNext(v, f, i)
	return stop
}

// CallNext reports whether the actor stopped and whether a generated
// block can continue at the next instruction. A running actor can still
// have changed frames or entered a callback.
func (frameOps) CallNext(v *Executor, f *frame, i *ssa.Call) (stop, next bool) {
	op := &f.ops[f.pc]
	switch op.bound {
	case sliceLength:
		f.regs[op.dst] = v.Len(f.operand(op.x))
		f.pc++
		return false, true
	case callFunc, modeled, labeledChoice:
		var args words
		n := len(i.Call.Args)
		if n > 0 {
			args[0] = f.operand(op.x)
		}
		if op.bound == labeledChoice {
			// A label on an unreachable path must not use the string budget.
			args[1] = v.str(constant.StringVal(i.Call.Args[1].(*ssa.Const).Value))
			if n == 3 {
				args[2] = f.operand(op.y)
			}
		} else if n > 1 {
			args[1] = f.operand(op.y)
		}
		if op.bound == callFunc {
			// Resolve replacements at the call. A recursive callee can
			// still be under construction when we bind its caller.
			v.push(v.function(i.Call.Value.(*ssa.Function)), nil, args[:n])
			return false, false
		}
		x, out := v.operate(op.op, op.gap, &i.Call, args)
		return v.finish(f, x, out), out == finished
	default:
		return v.call(i), false
	}
}

func (frameOps) Defer(v *Executor, f *frame, i *ssa.Defer) bool {
	v.deferCall(f, &i.Call)
	f.pc++
	return false
}

func (frameOps) RunDefers(v *Executor, f *frame, i *ssa.RunDefers) bool {
	if len(f.defers) == 0 {
		f.pc++
		return false
	}
	return v.runDefer(f)
}

func (frameOps) Return(v *Executor, f *frame, i *ssa.Return) bool {
	if v.returnGap() {
		return true
	}
	var x int64
	if len(i.Results) == 1 {
		op := &f.ops[f.pc]
		x = op.input(v, op.x, i.Results[0])
	} else if len(i.Results) > 1 {
		var buf [4]int64
		x = v.pack(v.arguments(buf[:0], i.Results)...)
	}
	if len(v.t.frames) == 1 {
		v.t.stack = v.t.stack[:f.base]
		v.t.frames = v.t.frames[:0]
		v.result = x
		return true
	}
	v.pop(x)
	return false
}

func (frameOps) Panic(v *Executor, f *frame, i *ssa.Panic) bool {
	if !i.Pos().IsValid() {
		v.checkRangePanic(i)
	}
	if _, boxed := i.X.(*ssa.MakeInterface); !boxed && v.eval(i.X) == 0 {
		msg := new(runtime.PanicNilError).Error()
		if !v.unwinds {
			v.panicType = "*runtime.PanicNilError"
			panic(runtimeError(msg))
		}
		f.unwind, f.panicText = panicking, v.str(v.t.site()+": "+msg)
		f.panicValue = v.nilPanicValue
		return false
	}
	text := "panic: "
	if !v.unwinds || !v.delayedPanic(v.eval(i.X)) {
		text += v.panicText(i.X)
	}
	if !v.unwinds {
		if v.formatting() {
			panic(limitation(formatPanic))
		}
		if v.projectedPanic != nil {
			if x, ok := i.X.(*ssa.MakeInterface); ok {
				v.projectPayload(v.panicPayload(x.X.Type(), v.eval(x.X)))
			} else {
				v.projectPanic(v.eval(i.X))
			}
		}
		if x, ok := i.X.(*ssa.MakeInterface); ok {
			v.panicType = v.writeType(x.X.Type(), true)
		} else {
			v.panicType = v.panicWordType(v.eval(i.X))
		}
		panic(text)
	}
	f.unwind, f.panicValue, f.panicText = panicking, v.eval(i.X), v.str(v.t.site()+": "+text)
	return false
}

func (frameOps) OperandCheck(v *Executor, f *frame, i *operandCheck) bool {
	if v.eval(i.late) != v.eval(i.early) {
		panic(limitation(openOrder))
	}
	f.pc++
	return false
}

// deferCall puts the call at the current instruction on the list of f with the
// operands it has now. The first word of an entry is the function to call or,
// for an operation of the model, a negative number that stands for an element
// of program.deferred.
func (v *Executor) deferCall(f *frame, c *ssa.CallCommon) {
	var buf [8]int64
	data := buf[:0]
	switch op := &f.ops[f.pc]; {
	case op.op != nil:
		a := v.operands(op.op, c)
		data = append(append(data, -op.deferred), a[:len(v.deferred[op.deferred-1].operands)]...)
	case c.IsInvoke():
		fn, args := v.method(c)
		data = append(append(data, fn), args...)
	default:
		data = v.arguments(append(data, v.eval(c.Value)), c.Args)
	}
	if v.work != nil && len(f.defers) == cap(f.defers) {
		buf := v.work.deferBuffer(len(v.t.frames)-1, len(f.defers)+1)
		f.defers = append(buf, f.defers...)
	}
	f.defers = append(f.defers, v.pack(data...))
}

// runDefer runs the last deferred call of f and reports whether the actor
// parked. A deferred function runs in a frame of its own.
func (v *Executor) runDefer(f *frame) bool {
	// Go takes the call off the list before it runs, so a call that panics
	// does not run again while the frame unwinds.
	n := len(f.defers)
	d := v.values[f.defers[n-1]]
	f.defers = f.defers[:n-1]
	var op *intrinsic
	var a words
	switch {
	case d[0] < 0:
		op = v.deferred[-d[0]-1].op
		copy(a[:], d[1:])
	case v.stopFunc(d[0]):
		op, a[0] = intrinsics["context.stop"], d[0]
	default:
		v.invoke(d[0], d[1:]...)
		return false
	}
	_, out := v.operate(op, op.gap, nil, a)
	if out == stopped {
		// The call resumes from the list.
		f.defers = f.defers[:n]
	}
	return out == stopped
}

// unwinding says why a frame runs its deferred calls outside RunDefers.
type unwinding uint8

const (
	panicking     unwinding = 1 + iota
	recovered               // a deferred call recovered the panic
	exiting                 // runtime.Goexit
	exitPanicking           // a deferred call panicked during runtime.Goexit
)

// panics reports whether recover can stop the unwinding.
func (u unwinding) panics() bool { return u == panicking || u == exitPanicking }

// panicked returns the state of a frame after a call it made panics. A
// pending runtime.Goexit outlives the panic and resumes on recovery.
func (u unwinding) panicked() unwinding {
	if u == exiting || u == exitPanicking {
		return exitPanicking
	}
	return panicking
}

// unwind runs the next deferred call of a frame that panicked or exited
// and reports whether the actor stopped. Once the frame has no deferred
// calls left, a recovered frame returns through its Recover block, and
// otherwise the frame passes the panic or exit on to its caller.
func (v *Executor) unwind(f *frame) bool {
	if len(f.defers) > 0 {
		return v.runDefer(f)
	}
	if (f.unwind == exiting || len(v.t.frames) > 1) && f.unwind != recovered && v.returnGap() {
		return true
	}
	switch f.unwind {
	case recovered:
		f.unwind, f.panicValue, f.panicText = 0, 0, 0
		f.pc = f.start[f.fn.Recover]
		return false
	case panicking, exitPanicking:
		if len(v.t.frames) == 1 {
			v.escapedPanic(f)
			return true
		}
	case exiting:
		if len(v.t.frames) == 1 {
			v.t.stack = v.t.stack[:f.base]
			v.t.frames = v.t.frames[:0]
			v.result = 0
			return true
		}
	}
	if f.unwind.panics() && formatsErrors(v.t.frames[len(v.t.frames)-2].fn) {
		panic(limitation(formatPanic))
	}
	if v.mode == inContract && len(v.t.frames)-1 <= v.contractDepth {
		// The program must not recover a panic of the contract.
		v.escapedPanic(f)
		return true
	}
	unwind, value, text := f.unwind, f.panicValue, f.panicText
	v.t.stack = v.t.stack[:f.base]
	v.t.frames = v.t.frames[:len(v.t.frames)-1]
	caller := v.t.top()
	if caller.unwind == 0 && caller.ops[caller.pc].op.is("sync.Once.Do") {
		// Do counts a panicking call as done.
		v.Store(v.eval(caller.code[caller.pc].(*ssa.Call).Call.Args[0]), 2)
		v.act()
	}
	if unwind == panicking {
		unwind = caller.unwind.panicked()
	}
	caller.unwind, caller.panicValue, caller.panicText = unwind, value, text
	return false
}

// Render errors and strings only if they escape. A join can contain
// an opaque value or even point to itself. Adding the site to a string
// can exceed the limit even when the payload fits.
func (v *Executor) delayedPanic(x int64) bool {
	switch kindOf(x) {
	case wordError, wordSentinel:
		return true
	case wordBox:
		// recoverFailure already supplies the full diagnostic for
		// runtime errors, some of which have underlying type string.
		t := v.dynamicType(x)
		return isText(t) && !types.Implements(t, stringError.(*types.Interface))
	}
	return false
}

func (v *Executor) escapedPanic(f *frame) {
	v.projectPanic(f.panicValue)
	v.failure = v.text[f.panicText]
	v.panicType = v.panicWordType(f.panicValue)
	if v.delayedPanic(f.panicValue) {
		text, _ := v.formatWord(f.panicValue, anyType)
		v.failure += text
	}
}

// panicWordType uses the full import path and local type number, as
// in a Go type argument. Unboxed errors and contexts and the model's
// copies of runtime errors have their own concrete Go type names.
func (v *Executor) panicWordType(x int64) string {
	switch kindOf(x) {
	case wordBox:
		switch v.values[-stackBase-x][0] {
		case v.runtimeError, v.plainError, v.boundsError, v.unhashableError:
			return v.dynamicTypeName(x)
		}
		return v.writeType(v.dynamicType(x), true)
	case wordSentinel:
		if g, value := v.opaque(x); g != nil {
			if value.typ != nil {
				return v.writeType(value.typ, true)
			}
			// A sentinel can have a known identity but an unknown type.
			return "sentinel " + g.String()
		}
	}
	return v.dynamicTypeName(x)
}

// rangeCaller returns the frame running the iterator that received this
// yield closure, or -1 if the loop has already exited.
func (v *Executor) rangeCaller(yield int) int {
	frames := v.t.frames
	fn := frames[yield].fn
	for i := yield - 1; i >= 0; i-- {
		f := &frames[i]
		if f.fn != fn.Parent() {
			continue
		}
		call, ok := f.code[f.pc].(*ssa.Call)
		if !ok || len(call.Call.Args) != 1 {
			continue
		}
		if closure, ok := call.Call.Args[0].(*ssa.MakeClosure); ok && closure.Fn == fn {
			// The first capture is go/ssa's jump variable. Its address
			// distinguishes different executions of the same loop.
			if v.values[f.regs[f.slots[closure]]][1] == frames[yield].regs[0] {
				return i
			}
		}
	}
	return -1
}

// go/ssa uses positionless string panics for both checks on the
// range-over-func jump variable. Go raises runtime errors instead.
func (v *Executor) checkRangePanic(i *ssa.Panic) {
	b := i.Block()
	if len(b.Preds) != 1 {
		return
	}
	pred := b.Preds[0]
	test, ok := pred.Instrs[len(pred.Instrs)-1].(*ssa.If)
	if !ok {
		return
	}
	cond, ok := test.Cond.(*ssa.BinOp)
	if !ok || cond.Op != token.EQL {
		return
	}
	jump, load := cond.X.(*ssa.UnOp)
	state, fixed := cond.Y.(*ssa.Const)
	if !load || jump.Op != token.MUL || !fixed || !hasInfo(state.Type(), types.IsInteger) {
		return
	}
	const prefix = "runtime error: range function "
	if pred.Succs[0] == b && state.Int64() == -1 { // busy on iterator return
		panic(runtimeError(prefix + "recovered a loop body panic and did not resume panicking"))
	}
	if _, body := i.Parent().Syntax().(*ast.RangeStmt); !body || pred.Succs[1] != b || state.Int64() != 0 {
		return
	}
	// The runtime marks the callback busy even when the entry check
	// fails, so the iterator cannot silently swallow this panic.
	v.Store(v.eval(jump.X), -1)
	switch v.eval(jump) {
	case -1:
		panic(runtimeError(prefix + "continued iteration after loop body panic"))
	case -2:
		panic(runtimeError(prefix + "continued iteration after whole loop exit"))
	}
	panic(runtimeError(prefix + "continued iteration after function for loop body returned false"))
}

// Go 1.28 binds recover in a range body to the enclosing function.
var recoverInRange = slices.Contains(gobuild.Default.ReleaseTags, "go1.28")

// recover stops the panic of the frame that called the running deferred
// function and returns its value. Go returns nil anywhere else.
func (v *Executor) recover() int64 {
	n := len(v.t.frames) - 2
	for recoverInRange && n >= 0 {
		if _, body := v.t.frames[n+1].fn.Syntax().(*ast.RangeStmt); !body {
			break
		}
		caller := v.rangeCaller(n + 1)
		if caller < 0 {
			return 0
		}
		// A newer panic or Goexit in the iterator hides the panic
		// that deferred the function containing the loop.
		for ; n > caller; n-- {
			if v.t.frames[n].unwind != 0 {
				return 0
			}
		}
		n--
	}
	for n >= 0 && wrapper(v.t.frames[n].fn) {
		n--
	}
	// A contract can recover a panic of its own, but cannot stop one
	// that the program was already unwinding when the check began.
	if v.mode == inContract && n < v.contractDepth {
		return 0
	}
	if n < 0 || !v.t.frames[n].unwind.panics() {
		return 0
	}
	p := &v.t.frames[n]
	value, next := p.panicValue, recovered
	if p.unwind == exitPanicking {
		next = exiting
	}
	p.unwind, p.panicValue, p.panicText = next, 0, 0
	return value
}

// wrapper reports whether go/ssa made fn to call a method value, method
// expression or promoted method. Go's recover looks through these. No other
// function that runs lacks both a source and a package: literals and
// instances have syntax, and a package initializer has its package. The
// cases "recover in a method value", "recover in a method expression" and
// "recover in a promoted method" of TestGoBehavior depend on this.
func wrapper(fn *ssa.Function) bool {
	return fn.Syntax() == nil && fn.Pkg == nil
}

// panicText formats a panic value as Go prints it for strings, integers,
// booleans and modeled errors, and falls back to the SSA operand.
func (v *Executor) panicText(x ssa.Value) string {
	w, t := v.eval(x), x.Type()
	if m, ok := x.(*ssa.MakeInterface); ok {
		w, t = v.eval(m.X), m.X.Type()
	}
	if text, ok := v.formatWord(w, t); ok {
		return text
	}
	return x.String()
}

// formatWord formats a string, integer, boolean or modeled error word of
// type t, looking through interface boxes.
func (v *Executor) formatWord(w int64, t types.Type) (string, bool) {
	switch {
	case types.IsInterface(t):
		if v.builtinError(w) {
			return v.errorLabel(w), true
		}
		if kindOf(w) == wordBox {
			box := v.values[-stackBase-w]
			return v.formatWord(box[1], v.tables[box[0]-1].typ)
		}
	case isSpecial(t, libModelPath, "BoundsError") || isSpecial(t, libModelPath, "UnhashableError"):
		return v.text[v.values[w][0]], true
	case assertionPointer(t) && w != 0 && v.Load(w) != 0:
		return v.text[v.assertionText(w)], true
	case panicNilPointer(t):
		return new(runtime.PanicNilError).Error(), true
	case isSpecial(t, libModelPath, "RuntimeError") || isSpecial(t, libModelPath, "PlainError"):
		return v.text[w], true
	case isSpecial(t, "syscall", "Errno"):
		return syscall.Errno(w).Error(), true
	case types.Implements(t, stringError.(*types.Interface)):
		// Like assertionMessage, never print the underlying payload
		// of a custom error in place of its Error method.
		return "(" + t.String() + ")", true
	case floating(t):
		return fmt.Sprint(v.formatArg(t, w)), true
	case isText(t):
		return v.text[w], true
	case hasInfo(t, types.IsUnsigned):
		return strconv.FormatUint(uint64(w), 10), true
	case hasInfo(t, types.IsInteger):
		return strconv.FormatInt(w, 10), true
	case hasInfo(t, types.IsBoolean):
		return strconv.FormatBool(w != 0), true
	}
	return "", false
}

// value evaluates an SSA instruction that produces a register value.
func (v *Executor) value(x ssa.Value, op *operands) int64 {
	switch i := x.(type) {
	case *ssa.Alloc:
		return frameOps{}.Alloc(v, i, op)
	case *ssa.MakeMap:
		return frameOps{}.MakeMap(v, i, op)
	case *ssa.Lookup:
		return frameOps{}.Lookup(v, i, op)
	case *ssa.Range:
		return frameOps{}.Range(v, i, op)
	case *ssa.Next:
		return frameOps{}.Next(v, i, op)
	case *ssa.MakeChan:
		return frameOps{}.MakeChan(v, i, op)
	case *ssa.MakeClosure:
		return frameOps{}.MakeClosure(v, i, op)
	case *ssa.MakeInterface:
		return frameOps{}.MakeInterface(v, i, op)
	case *ssa.TypeAssert:
		return frameOps{}.TypeAssert(v, i, op)
	case *ssa.ChangeInterface:
		return frameOps{}.ChangeInterface(v, i, op)
	case *ssa.ChangeType:
		return frameOps{}.ChangeType(v, i, op)
	case *ssa.Convert:
		return frameOps{}.Convert(v, i, op)
	case *ssa.UnOp:
		return frameOps{}.UnOp(v, i, op)
	case *ssa.BinOp:
		return frameOps{}.BinOp(v, i, op)
	case *ssa.Extract:
		return frameOps{}.Extract(v, i, op)
	case *ssa.FieldAddr:
		return frameOps{}.FieldAddr(v, i, op)
	case *ssa.Field:
		return frameOps{}.Field(v, i, op)
	case *ssa.IndexAddr:
		return frameOps{}.IndexAddr(v, i, op)
	case *ssa.Index:
		return frameOps{}.Index(v, i, op)
	case *ssa.MakeSlice:
		return frameOps{}.MakeSlice(v, i, op)
	case *ssa.Slice:
		return frameOps{}.Slice(v, i, op)
	}
	panic(limitation(fmt.Sprintf("unsupported %T: %s", x, x)))
}

func (frameOps) Alloc(v *Executor, i *ssa.Alloc, op *operands) int64 {
	elem := i.Type().Underlying().(*types.Pointer).Elem()
	n := op.size
	if i.Heap {
		addr := v.allocate(n, elem)
		if v.runsIn(inSetup) {
			v.labels[addr] = i.Comment
		}
		return addr
	}
	// Go zeroes a local Alloc in place each time it executes, so a
	// loop reuses the slot instead of growing the stack.
	f := v.t.top()
	base := int64(f.base) + op.offset
	if n < 0 || base+n > maxWords {
		panic(limitation("stack allocation limit"))
	}
	if end := base + n; end > int64(len(v.t.stack)) {
		v.t.stack = append(v.t.stack, make([]int64, end-int64(len(v.t.stack)))...)
		if v.work != nil {
			v.work.stack = v.t.stack
		}
	}
	clear(v.t.stack[base : base+n])
	if !slices.ContainsFunc(f.locals, func(o object) bool { return o.base == base && o.size == n }) {
		f.locals = v.work.addLocal(len(v.t.frames)-1, f.locals, object{base, n, elem})
	}
	return stackBase + base
}

func (frameOps) MakeMap(v *Executor, i *ssa.MakeMap, op *operands) int64 {
	return v.mapStore(i.Type().Underlying().(*types.Map))
}

func (frameOps) Lookup(v *Executor, i *ssa.Lookup, op *operands) int64 {
	return v.lookup(i)
}

func (frameOps) Range(v *Executor, i *ssa.Range, op *operands) int64 {
	addr := v.eval(i.X)
	if isText(i.X.Type()) {
		it := v.allocate(2, types.Typ[types.Int])
		v.Store(it, addr)
		return it
	}
	var keys types.Type
	key := i.X.Type().Underlying().(*types.Map).Key()
	if addressKey(key) || types.IsInterface(key) {
		keys = v.backingType(keysStorage, key, nil)
	}
	size := int64(3)
	if dynamicKey(key) {
		size = 5
	}
	it := v.backingStore(size, iteratorStorage, keys)
	if addr != 0 && dynamicKey(key) {
		v.Store(it+3, v.Load(addr+1))
	}
	v.Store(it, addr)
	if addr != 0 {
		// Next reads only the keys. Values can hold references,
		// which the collector does not relocate in an iterator.
		entries := v.entries(addr)
		if len(entries) > 0 {
			keys := make([]int64, len(entries)/2)
			for j := range keys {
				keys[j] = entries[2*j]
			}
			v.Store(it+1, v.pack(keys...))
		}
	}
	return it
}

func (frameOps) Next(v *Executor, i *ssa.Next, op *operands) int64 {
	if i.IsString {
		it := v.eval(i.Iter)
		s, j := v.text[v.Load(it)], v.Load(it+1)
		if j == int64(len(s)) {
			return v.pack(0, 0, 0)
		}
		r, size := utf8.DecodeRuneInString(s[j:])
		v.Store(it+1, j+int64(size))
		return v.pack(1, j, int64(r))
	}
	return v.next(i)
}

func (frameOps) MakeChan(v *Executor, i *ssa.MakeChan, op *operands) int64 {
	return v.channel(v.eval(i.Size), i.Type().Underlying().(*types.Chan).Elem())
}

func (frameOps) MakeClosure(v *Executor, i *ssa.MakeClosure, op *operands) int64 {
	// Binding expressions have already run. Analysis omits the body
	// only when no consumer can read the resulting function value.
	if op.unusedClosure {
		return 0
	}
	var buf [8]int64
	return v.pack(v.arguments(append(buf[:0], v.function(i.Fn.(*ssa.Function)).id), i.Bindings)...)
}

func (frameOps) MakeInterface(v *Executor, i *ssa.MakeInterface, op *operands) int64 {
	return v.boxed(i)
}

func (frameOps) TypeAssert(v *Executor, i *ssa.TypeAssert, op *operands) int64 {
	x := v.lockerBox(i.X.Type(), v.eval(i.X))
	var value int64
	ok := false
	if x != 0 {
		iface, isInterface := i.AssertedType.Underlying().(*types.Interface)
		if g, _ := v.opaque(x); g != nil {
			ok = v.opaqueHolds(x, i.AssertedType)
			value = x // it refuses a concrete type that can match
		} else if typ := v.dynamicType(x); isInterface {
			key := implementsKey{typ, iface}
			var cached bool
			if ok, cached = v.implements[key]; !cached {
				ok = types.Implements(typ, iface)
				v.implements[key] = ok
			}
			value = x
		} else if ok = types.Identical(typ, i.AssertedType); ok {
			value = v.values[-stackBase-x][1]
		}
		if !ok {
			value = 0
		} else if special(i.AssertedType) == "sync.Locker" {
			value = v.lockerWord(value)
		}
	}
	if i.CommaOk {
		return v.pack(value, boolWord(ok))
	}
	if !ok {
		if methodValueCheck(i) {
			panic(nilDereference)
		}
		panic(v.assertionError(i.X.Type(), x, i.AssertedType))
	}
	return value
}

func (frameOps) ChangeInterface(v *Executor, i *ssa.ChangeInterface, op *operands) int64 {
	return v.changeInterface(i.X.Type(), i.Type(), v.eval(i.X))
}

func (frameOps) ChangeType(v *Executor, i *ssa.ChangeType, op *operands) int64 {
	x := v.eval(i.X)
	if types.IsInterface(i.Type()) {
		return v.changeInterface(i.X.Type(), i.Type(), x)
	}
	if fn := v.cancelClosures[special(i.X.Type())]; fn != nil && x != 0 && !cancelFunc(i.Type()) {
		// The closure captures the cancel function by reference.
		cell := v.allocate(1, i.X.Type())
		v.Store(cell, x)
		return v.pack(v.function(fn).id, cell)
	}
	return x
}

func (frameOps) Convert(v *Executor, i *ssa.Convert, op *operands) int64 {
	if textSliceConversion(i) || isText(i.Type()) {
		return v.convertText(i)
	}
	if pointerCast(i) != nil {
		return v.eval(i.X)
	}
	from, ok := i.X.Type().Underlying().(*types.Basic)
	to, ok2 := i.Type().Underlying().(*types.Basic)
	if !ok || !ok2 || from.Info()&types.IsNumeric == 0 || to.Info()&types.IsNumeric == 0 {
		panic(limitation("unsupported conversion " + i.String()))
	}
	if (from.Info()|to.Info())&(types.IsFloat|types.IsComplex) != 0 {
		return v.convertNumber(from, to, v.eval(i.X))
	}
	return narrow(v.eval(i.X), i.Type())
}

func (frameOps) UnOp(v *Executor, i *ssa.UnOp, op *operands) int64 {
	if op.bound == loadWord {
		return v.Load(v.t.top().operand(op.x))
	}
	if g, ok := i.X.(*ssa.Global); ok && i.Op == token.MUL {
		if x, ok := v.globalValues[g]; ok {
			return x
		}
		if v.receivers[g] == 0 {
			return v.sentinel(g)
		}
	}
	a := op.input(v, op.x, i.X)
	switch i.Op {
	case token.MUL:
		x := v.read(a, op.size)
		if op.rangeResume && x > 0 {
			// SSA stores DONE for normal exhaustion only. Preserve the
			// exit id for dispatch but mark a saved yield exhausted too.
			v.Store(a, -2)
		}
		return x
	case token.NOT:
		return boolWord(a == 0)
	case token.SUB:
		if floating(i.Type()) {
			k := i.Type().Underlying().(*types.Basic).Kind()
			if hasInfo(i.Type(), types.IsComplex) {
				return v.complexWord(k, -v.complexValue(k, a))
			}
			return floatWord(k, -floatValue(k, a))
		}
		return narrow(-a, i.Type())
	case token.XOR:
		return narrow(^a, i.Type())
	}

	panic(limitation(fmt.Sprintf("unsupported %T: %s", i, i)))
}

func (frameOps) BinOp(v *Executor, i *ssa.BinOp, op *operands) int64 {
	x, y := op.pair(v, i.X, i.Y)
	switch op.bound {
	case equal:
		return boolWord(x == y)
	case unequal:
		return boolWord(x != y)
	case integerOp:
		return v.Integer(i.Op, x, y)
	case narrowInteger:
		return narrowKind(v.Integer(i.Op, x, y), types.BasicKind(op.basic))
	}
	return narrow(v.binary(i, x, y), i.Type())
}

func (frameOps) Extract(v *Executor, i *ssa.Extract, op *operands) int64 {
	return v.values[op.input(v, op.x, i.Tuple)][i.Index]
}

func (frameOps) FieldAddr(v *Executor, i *ssa.FieldAddr, op *operands) int64 {
	base := op.input(v, op.x, i.X)
	if base == 0 {
		panic(nilDereference)
	}
	return base + op.offset
}

func (frameOps) Field(v *Executor, i *ssa.Field, op *operands) int64 {
	return v.part(op.input(v, op.x, i.X), op.total, op.offset, op.size)
}

func (frameOps) IndexAddr(v *Executor, i *ssa.IndexAddr, op *operands) int64 {
	if op.direct {
		f := v.t.top()
		base, j := f.operand(op.x), f.operand(op.y)
		if op.total < 0 {
			return v.Index(base, j, op.size)
		}
		return v.ArrayIndex(base, j, op.total, op.size)
	}
	a, n, _, size := v.slice(i.X)
	j := v.eval(i.Index)
	if j < 0 || j >= n {
		panic(v.indexError(j, n))
	}
	return a + j*size
}

func (frameOps) Index(v *Executor, i *ssa.Index, op *operands) int64 {
	if isText(i.X.Type()) {
		text := v.text[v.eval(i.X)]
		j := v.eval(i.Index)
		if j < 0 || j >= int64(len(text)) {
			panic(v.indexError(j, int64(len(text))))
		}
		return int64(text[j])
	}
	t, ok := i.X.Type().Underlying().(*types.Array)
	if !ok {
		panic(limitation("internal error: expected array"))
	}
	j := v.eval(i.Index)
	if j < 0 || j >= t.Len() {
		panic(v.indexError(j, t.Len()))
	}
	return v.part(v.eval(i.X), op.total, j*op.size, op.size)
}

func (frameOps) MakeSlice(v *Executor, i *ssa.MakeSlice, op *operands) int64 {
	n, c := v.eval(i.Len), v.eval(i.Cap)
	elem := i.Type().Underlying().(*types.Slice).Elem()
	size := sliceStride(elem)
	if n < 0 || n > c || c > math.MaxInt || size > 0 && c > maxWords/size {
		if n > 0 && n <= math.MaxInt {
			if dst := appendOfMake(i); dst != nil {
				_, old, _, _ := v.slice(dst)
				if n > math.MaxInt-old || makeOverflow(old+n, gcSizes.Sizeof(elem), 0) {
					panic(runtimeError("runtime error: growslice: len out of range"))
				}
			}
		}
		checkMakeSlice(n, c, elem)
		panic(limitation("slice exceeds model allocation limit"))
	}
	if size == 0 {
		return v.zeroSizeSlice(elem, n, c)
	}
	return v.pack(v.allocate(c*size, elem), n, c)
}

func (frameOps) Slice(v *Executor, i *ssa.Slice, op *operands) int64 {
	if op.direct {
		f := v.t.top()
		base := f.operand(op.x)
		if base == 0 {
			panic(nilDereference)
		}
		n := op.total
		if i.High != nil {
			n = f.operand(op.y)
		}
		// Let the general path report invalid signed and unsigned
		// bounds and distinguish a make failure from a slice panic.
		if uint64(n) <= uint64(op.total) {
			if op.total == 0 {
				base = -1
			}
			return v.pack(base, n, op.total)
		}
	}
	if isText(i.X.Type()) {
		text := v.text[v.eval(i.X)]
		low, high := v.bound(i.Low, 0), v.bound(i.High, int64(len(text)))
		if err := sliceError(low, high, indexBound{}, int64(len(text)), false, false); err != nil {
			panic(err)
		}
		return v.str(text[low.x:high.x])
	}
	a, n, c, size := v.slice(i.X)
	_, array := i.X.Type().Underlying().(*types.Pointer)
	lowBound, high, most := v.bound(i.Low, 0), v.bound(i.High, n), v.bound(i.Max, c)
	if err := sliceError(lowBound, high, most, c, !array, i.Max != nil); err != nil {
		// go/ssa lowers make([]T, n, constCap) to an allocation
		// and a slice at the same source position.
		if a, ok := i.X.(*ssa.Alloc); ok && i.Pos().IsValid() && a.Pos() == i.Pos() && i.High != nil {
			checkMakeSlice(high.x, c, i.Type().Underlying().(*types.Slice).Elem())
		}
		panic(err)
	}
	if a == 0 {
		return 0
	}
	low := lowBound.x
	n, c = high.x, most.x
	if low == c {
		// The collector drops the address of a slice without
		// capacity. Drop it here too so equal states match.
		return v.pack(-1, 0, 0)
	}
	return v.pack(a+low*size, n-low, c-low)
}

// Match runtime.maxAlloc (internal/runtime/sys.MaxAlloc in Go 1.28).
// This is an allocation limit, not a bound on unsafe.Slice views.
var maxAllocationBytes = func() int64 {
	switch {
	case runtime.GOARCH == "mips" || runtime.GOARCH == "mipsle":
		return 1<<31 - 1
	case bits.UintSize == 32:
		return 1<<32 - 1
	case runtime.GOARCH == "wasm":
		return 1 << 32
	case runtime.GOOS == "ios" && runtime.GOARCH == "arm64":
		return 1 << 40
	case runtime.GOOS == "openbsd" && runtime.GOARCH == "arm64" && slices.Contains(gobuild.Default.ReleaseTags, "go1.28"):
		return 1 << 39
	default:
		return 1 << 48
	}
}()

func makeOverflow(n, size, header int64) bool {
	return n < 0 || n > math.MaxInt || size > 0 && n > (maxAllocationBytes-header)/size
}

// appendOfMake returns s when the compiler fuses append(s, make([]T, n)...)
// into growslice. Like cmd/compile, only fuse a dynamic length when
// converting it to uint cannot truncate a positive value.
// A named temporary or explicit capacity can have the same SSA operands.
func appendOfMake(m *ssa.MakeSlice) ssa.Value {
	if _, constant := m.Len.(*ssa.Const); !constant && gcSizes.Sizeof(m.Len.Type()) > gcSizes.Sizeof(types.Typ[types.Uint]) {
		return nil
	}
	body := m.Parent().Syntax()
	if body == nil || gosource.Instrumented() {
		return nil
	}
	for node := range ast.Preorder(body) {
		a, ok := node.(*ast.CallExpr)
		if !ok || !a.Ellipsis.IsValid() || len(a.Args) != 2 {
			continue
		}
		mk, ok := ast.Unparen(a.Args[1]).(*ast.CallExpr)
		if !ok || mk.Lparen != m.Pos() || len(mk.Args) != 2 {
			continue
		}
		for _, ins := range m.Block().Instrs {
			if call, ok := ins.(*ssa.Call); ok && call.Pos() == a.Lparen {
				fn, ok := call.Call.Value.(*ssa.Builtin)
				// A fused map assignment evaluates the make first.
				if ok && fn.Name() == "append" && mapAppendRead(call) == nil {
					return call.Call.Args[0]
				}
			}
		}
	}
	return nil
}

func checkMakeSlice(n, c int64, elem types.Type) {
	size := gcSizes.Sizeof(elem)
	if makeOverflow(n, size, 0) {
		panic(runtimeError("runtime error: makeslice: len out of range"))
	}
	if n > c || makeOverflow(c, size, 0) {
		panic(runtimeError("runtime error: makeslice: cap out of range"))
	}
}

// methodValueCheck reports whether i is not an assertion in the source but
// the nil check that package ssa adds before it binds a method of an
// interface. The check has the position of the method value, or none for a
// type parameter.
func methodValueCheck(i *ssa.TypeAssert) bool {
	return !i.Pos().IsValid() || slices.ContainsFunc(i.Block().Instrs, func(next ssa.Instruction) bool {
		bound, ok := next.(*ssa.MakeClosure)
		return ok && bound.Pos() == i.Pos()
	})
}

// A zero-size element still needs a model address, but the same storage
// can serve every index. In particular, len and cap can reach MaxInt.
func sliceStride(elem types.Type) int64 {
	if zeroSize(elem) {
		return 0
	}
	return width(elem)
}

// Only arrays and structs can occupy zero bytes. Asking go/types for
// the exact size allocates field offsets on every struct access.
func zeroSize(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len() == 0 || zeroSize(u.Elem())
	case *types.Struct:
		for i := range u.NumFields() {
			if !zeroSize(u.Field(i).Type()) {
				return false
			}
		}
		return true
	}
	return false
}

func (v *Executor) zeroSizeSlice(elem types.Type, n, c int64) int64 {
	base := int64(-1)
	if c > 0 {
		base = v.allocate(width(elem), elem)
	}
	return v.pack(base, n, c)
}

// slice decodes a slice into its base address, length, capacity and element
// width.
func (v *Executor) slice(x ssa.Value) (base, n, c, size int64) {
	id := v.eval(x)
	switch t := x.Type().Underlying().(type) {
	case *types.Pointer:
		arr := t.Elem().Underlying().(*types.Array)
		if id == 0 {
			panic(nilDereference)
		}
		return id, arr.Len(), arr.Len(), sliceStride(arr.Elem())
	case *types.Slice:
		size = sliceStride(t.Elem())
		if id == 0 {
			return
		}
		d := v.values[id]
		return d[0], d[1], d[2], size
	}
	panic(limitation("internal error: expected slice or pointer to array"))
}
