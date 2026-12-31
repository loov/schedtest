package schedtest

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"unicode/utf8"

	modelruntime "github.com/loov/schedtest/internal/runtime"

	"golang.org/x/tools/go/ssa"
)

// executor runs generated Go blocks on managed frames.
type executor struct {
	work           *workspace
	compiledPrefix int // completed instructions before a panic in generated code

	// mapEdits holds private entry lists until the end of the step.
	mapEdits map[int64][]int64
	nan      nanCursor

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

func (m mode) String() string {
	return [...]string{inActor: "actor", inSetup: "setup", inInvariant: "invariant", inProbe: "Can probe", inContract: "contract"}[m]
}

// runsIn reports whether the executor is in mode m or in a contract there.
func (v *executor) runsIn(m mode) bool {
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
func (v *executor) push(f *function, captures, args []int64) {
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
func (v *executor) invoke(fn int64, args ...int64) {
	if fn == 0 {
		panic(nilDereference)
	}
	closure := v.values[fn]
	v.push(&v.list[closure[0]], closure[1:], args)
}

// A callback passed directly to a probe or check may be the stop
// function from context.AfterFunc. It has no managed frame.
func (v *executor) runCallback(fn int64, args ...int64) {
	if v.stopFunc(fn) {
		defer v.recoverFailure(nil)
		v.result, _ = v.operate(intrinsics["context.stop"], noGap, nil, words{fn})
		return
	}
	v.invoke(fn, args...)
	v.run()
}

// args evaluates the call operands in order.
func (v *executor) args(xs []ssa.Value) []int64 {
	return v.arguments(nil, xs)
}

// arguments appends the evaluated operands to dst.
func (v *executor) arguments(dst []int64, xs []ssa.Value) []int64 {
	for _, x := range xs {
		dst = append(dst, v.eval(x))
	}
	return dst
}

// constant encodes an SSA constant as a register word.
func (p *modelExecution) constant(x *ssa.Const) int64 {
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

func (op *operands) input(v *executor, slot int32, x ssa.Value) int64 {
	if op.direct {
		return v.t.top().operand(slot)
	}
	return v.eval(x)
}

func (op *operands) pair(v *executor, x, y ssa.Value) (int64, int64) {
	if op.direct {
		f := v.t.top()
		return f.operand(op.x), f.operand(op.y)
	}
	return v.eval(x), v.eval(y)
}

// eval reads a value from the active frame or the program's constants.
func (v *executor) eval(x ssa.Value) int64 {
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
	// Phi inputs on slow edges use the function-wide register map.
	i, ok := f.slots[x]
	if !ok {
		panic(limitation("internal error: unknown operand " + x.String()))
	}
	return f.regs[i]
}

// mutableGlobal reports whether g lives in a heap cell the scenario can
// write.
func (v *executor) mutableGlobal(g *ssa.Global) bool {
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
func (v *executor) binary(i *ssa.BinOp, x, y int64) int64 {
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
func (v *modelExecution) less(t types.Type, x, y int64) bool {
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
func (*executor) Integer(op token.Token, x, y int64) int64 {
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
func (v *executor) branch(from, to *ssa.BasicBlock) {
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
func (v *executor) memoryGate(ins ssa.Instruction) bool {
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

// limitation is a panic value for unsupported Go behavior.
// It reports a gap in schedtest.
type limitation = modelruntime.Limitation

// openOrder is the limitation for an operand whose value depends on how the
// compiler orders the statement.
const openOrder = "a later call or receive in the statement changes this operand, and Go does not say which value it has (assign the operand to a variable first)"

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

// run executes the current actor until it parks or exits.
func (v *executor) run() {
	v.compiledPrefix = 0
	v.nan = nanCursor{}
	for v.runCompiled() {
	}
	if len(v.mapEdits) != 0 {
		v.publishMaps()
	}
}

// returnGap is the gap before a return that finishes a Once or releases
// the counter of WaitGroup.Go.
func (v *executor) returnGap() bool {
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
func (v *executor) pop(x int64) {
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
