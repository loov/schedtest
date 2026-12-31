package schedtest

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"runtime"
	"slices"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// frameOps implements the operations shared by generated blocks and the
// reference evaluator. Each method accepts a statically typed instruction.
// Actions advance the frame themselves and report whether execution parked.
// Value operations leave the destination and continuation to the caller.
type frameOps struct{}

func (frameOps) Jump(v *executor, f *frame, i *ssa.Jump) bool {
	if op := &f.ops[f.pc]; op.direct {
		f.pc = f.target(int32(op.dst))
		return false
	}
	v.branch(i.Block(), i.Block().Succs[0])
	return false
}

func (frameOps) If(v *executor, f *frame, i *ssa.If) bool {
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

func (frameOps) MapUpdate(v *executor, f *frame, i *ssa.MapUpdate) bool {
	v.update(i.Map, i.Key, i.Value)
	f.pc++
	return false
}

func (frameOps) Store(v *executor, f *frame, i *ssa.Store) bool {
	op := &f.ops[f.pc]
	addr, x := op.pair(v, i.Addr, i.Val)
	v.write(addr, op.size, x)
	f.pc++
	return false
}

func (frameOps) Go(v *executor, f *frame, i *ssa.Go) bool {
	v.startGo(&i.Call)
	f.pc++
	if v.mode != inSetup {
		v.t.gate, v.t.variants = "spawn", delivered
		return true
	}
	return false
}

func (frameOps) Call(v *executor, f *frame, i *ssa.Call) bool {
	stop, _ := (frameOps{}).CallNext(v, f, i)
	return stop
}

// CallNext reports whether the actor stopped and whether a generated
// block can continue at the next instruction. A running actor can still
// have changed frames or entered a callback.
func (frameOps) CallNext(v *executor, f *frame, i *ssa.Call) (stop, next bool) {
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

func (frameOps) Defer(v *executor, f *frame, i *ssa.Defer) bool {
	v.deferCall(f, &i.Call)
	f.pc++
	return false
}

func (frameOps) RunDefers(v *executor, f *frame, i *ssa.RunDefers) bool {
	if len(f.defers) == 0 {
		f.pc++
		return false
	}
	return v.runDefer(f)
}

func (frameOps) Return(v *executor, f *frame, i *ssa.Return) bool {
	if v.returnGap() {
		return true
	}
	var x int64
	if len(i.Results) == 1 {
		op := &f.ops[f.pc]
		x = op.input(v, op.x, i.Results[0])
	} else if len(i.Results) == 2 && f.ops[f.pc].direct {
		op := &f.ops[f.pc]
		x = v.pack(f.operand(op.x), f.operand(op.y))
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

func (frameOps) Panic(v *executor, f *frame, i *ssa.Panic) bool {
	if !i.Pos().IsValid() {
		v.checkRangePanic(i)
	}
	if _, boxed := i.X.(*ssa.MakeInterface); !boxed && v.eval(i.X) == 0 {
		msg := new(runtime.PanicNilError).Error()
		if !v.unwinds {
			v.panicType = "*runtime.PanicNilError"
			panic(search.RuntimeError(msg))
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
			panic(modelruntime.Limitation(formatPanic))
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

func (frameOps) OperandCheck(v *executor, f *frame, i *flow.OperandCheck) bool {
	if v.eval(i.Late) != v.eval(i.Early) {
		panic(modelruntime.Limitation(openOrder))
	}
	f.pc++
	return false
}

func (frameOps) Alloc(v *executor, i *ssa.Alloc, op *operands) int64 {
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
		panic(modelruntime.Limitation("stack allocation limit"))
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

func (frameOps) MakeMap(v *executor, i *ssa.MakeMap, op *operands) int64 {
	return v.mapStore(i.Type().Underlying().(*types.Map))
}

func (frameOps) Lookup(v *executor, i *ssa.Lookup, op *operands) int64 {
	return v.lookup(i)
}

func (frameOps) Range(v *executor, i *ssa.Range, op *operands) int64 {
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

func (frameOps) Next(v *executor, i *ssa.Next, op *operands) int64 {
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

func (frameOps) MakeChan(v *executor, i *ssa.MakeChan, op *operands) int64 {
	return v.channel(v.eval(i.Size), i.Type().Underlying().(*types.Chan).Elem())
}

func (frameOps) MakeClosure(v *executor, i *ssa.MakeClosure, op *operands) int64 {
	// Binding expressions have already run. Analysis omits the body
	// only when no consumer can read the resulting function value.
	if op.unusedClosure {
		return 0
	}
	var buf [8]int64
	return v.pack(v.arguments(append(buf[:0], v.function(i.Fn.(*ssa.Function)).id), i.Bindings)...)
}

func (frameOps) MakeInterface(v *executor, i *ssa.MakeInterface, op *operands) int64 {
	return v.boxed(i)
}

func (frameOps) TypeAssert(v *executor, i *ssa.TypeAssert, op *operands) int64 {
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

func (frameOps) ChangeInterface(v *executor, i *ssa.ChangeInterface, op *operands) int64 {
	return v.changeInterface(i.X.Type(), i.Type(), v.eval(i.X))
}

func (frameOps) ChangeType(v *executor, i *ssa.ChangeType, op *operands) int64 {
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

func (frameOps) Convert(v *executor, i *ssa.Convert, op *operands) int64 {
	if textSliceConversion(i) || isText(i.Type()) {
		return v.convertText(i)
	}
	if pointerCast(i) != nil {
		return v.eval(i.X)
	}
	from, ok := i.X.Type().Underlying().(*types.Basic)
	to, ok2 := i.Type().Underlying().(*types.Basic)
	if !ok || !ok2 || from.Info()&types.IsNumeric == 0 || to.Info()&types.IsNumeric == 0 {
		panic(modelruntime.Limitation("unsupported conversion " + i.String()))
	}
	if (from.Info()|to.Info())&(types.IsFloat|types.IsComplex) != 0 {
		return v.convertNumber(from, to, v.eval(i.X))
	}
	return narrow(v.eval(i.X), i.Type())
}

func (frameOps) UnOp(v *executor, i *ssa.UnOp, op *operands) int64 {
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

	panic(modelruntime.Limitation(fmt.Sprintf("unsupported %T: %s", i, i)))
}

func (frameOps) BinOp(v *executor, i *ssa.BinOp, op *operands) int64 {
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

func (frameOps) Extract(v *executor, i *ssa.Extract, op *operands) int64 {
	return v.values[op.input(v, op.x, i.Tuple)][i.Index]
}

func (frameOps) FieldAddr(v *executor, i *ssa.FieldAddr, op *operands) int64 {
	return op.fieldAddress(op.input(v, op.x, i.X))
}

func (op *operands) fieldAddress(base int64) int64 {
	if base == 0 {
		panic(nilDereference)
	}
	return base + op.offset
}

func (frameOps) Field(v *executor, i *ssa.Field, op *operands) int64 {
	return v.part(op.input(v, op.x, i.X), op.total, op.offset, op.size)
}

func (frameOps) IndexAddr(v *executor, i *ssa.IndexAddr, op *operands) int64 {
	a, n, _, size := v.slice(i.X)
	j := v.eval(i.Index)
	if j < 0 || j >= n {
		panic(v.indexError(j, n))
	}
	return a + j*size
}

func (frameOps) Index(v *executor, i *ssa.Index, op *operands) int64 {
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
		panic(modelruntime.Limitation("internal error: expected array"))
	}
	j := v.eval(i.Index)
	if j < 0 || j >= t.Len() {
		panic(v.indexError(j, t.Len()))
	}
	return v.part(v.eval(i.X), op.total, j*op.size, op.size)
}

func (frameOps) MakeSlice(v *executor, i *ssa.MakeSlice, op *operands) int64 {
	n, c := v.eval(i.Len), v.eval(i.Cap)
	elem := i.Type().Underlying().(*types.Slice).Elem()
	size := sliceStride(elem)
	if n < 0 || n > c || c > math.MaxInt || size > 0 && c > maxWords/size {
		if n > 0 && n <= math.MaxInt {
			if dst := appendOfMake(i); dst != nil {
				_, old, _, _ := v.slice(dst)
				if n > math.MaxInt-old || makeOverflow(old+n, gcSizes.Sizeof(elem), 0) {
					panic(search.RuntimeError("runtime error: growslice: len out of range"))
				}
			}
		}
		checkMakeSlice(n, c, elem)
		panic(modelruntime.Limitation("slice exceeds model allocation limit"))
	}
	if size == 0 {
		return v.zeroSizeSlice(elem, n, c)
	}
	return v.pack(v.allocateSlice(c*size, elem), n, c)
}

func (frameOps) Slice(v *executor, i *ssa.Slice, op *operands) int64 {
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
		if compiler.IsMakeSlice(i) {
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
