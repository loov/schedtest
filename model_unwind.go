package schedtest

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/token"
	"go/types"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"syscall"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

// recoverFailure records a panic from the running actor as the image's
// failure. Scenario panics keep their message. Model limitations and
// host runtime errors from the model are recorded with limit. Call
// it directly with defer.
//
// With a non-nil unwound, a panic that Go lets a deferred function
// recover starts unwinding the top frame instead, and
// recoverFailure sets *unwound.
func (v *executor) recoverFailure(unwound *bool) {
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
			f.unwind = f.unwind.panicked()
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
			// A string panic from a library call follows the same path
			// as panic(s). escapedPanic appends its payload on escape.
			if v.delayedPanic(f.panicValue) {
				msg = ""
			}
			f.panicText = v.str(site + ": " + msg)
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
				v.projectPayload(search.RuntimeError(msg))
			}
		}
		v.failure = site + ": " + msg
		if v.panicType == "" { // panic(nil) already supplied its type
			v.panicType = typ
		}
		return
	}
	switch e := e.(type) {
	case search.ModelPanic:
		v.failure, v.panicType = site+": "+e.Error(), e.Type
	case fatalUnlock:
		if v.projectedPanic != nil {
			*v.projectedPanic = e
		}
		v.failure = site + ": " + string(e)
	case search.Misuse:
		v.failure, v.misused = site+": "+string(e), true
	case search.ContractViolation:
		v.failure = string(e)
		v.violation = true
	case modelruntime.Limitation:
		v.limit(site + ": " + string(e))
	case runtime.Error:
		v.limit(fmt.Sprintf("internal error at %s: %v", site, e))
	default:
		v.failure = fmt.Sprintf("%s: %v", site, e)
	}
}

// deferCall puts the call at the current instruction on the list of f with the
// operands it has now. The first word of an entry is the function to call or,
// for an operation of the model, a negative number that stands for an element
// of compiledProgram.deferred.
func (v *executor) deferCall(f *frame, c *ssa.CallCommon) {
	var buf [8]int64
	data := buf[:0]
	switch op := &f.ops[f.pc]; {
	case op.direct:
		data = append(data, -op.deferred, f.operand(op.x))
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
func (v *executor) runDefer(f *frame) bool {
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
func (v *executor) unwind(f *frame) bool {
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
		panic(modelruntime.Limitation(formatPanic))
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
func (v *executor) delayedPanic(x int64) bool {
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

func (v *executor) escapedPanic(f *frame) {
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
func (v *executor) panicWordType(x int64) string {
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
func (v *executor) rangeCaller(yield int) int {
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
func (v *executor) checkRangePanic(i *ssa.Panic) {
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
		panic(search.RuntimeError(prefix + "recovered a loop body panic and did not resume panicking"))
	}
	if _, body := i.Parent().Syntax().(*ast.RangeStmt); !body || pred.Succs[1] != b || state.Int64() != 0 {
		return
	}
	// The runtime marks the callback busy even when the entry check
	// fails, so the iterator cannot silently swallow this panic.
	v.Store(v.eval(jump.X), -1)
	switch v.eval(jump) {
	case -1:
		panic(search.RuntimeError(prefix + "continued iteration after loop body panic"))
	case -2:
		panic(search.RuntimeError(prefix + "continued iteration after whole loop exit"))
	}
	panic(search.RuntimeError(prefix + "continued iteration after function for loop body returned false"))
}

// Go 1.28 binds recover in a range body to the enclosing function.
var recoverInRange = slices.Contains(build.Default.ReleaseTags, "go1.28")

// recover stops the panic of the frame that called the running deferred
// function and returns its value. Go returns nil anywhere else.
func (v *executor) recover() int64 {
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
func (v *executor) panicText(x ssa.Value) string {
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
func (v *executor) formatWord(w int64, t types.Type) (string, bool) {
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
