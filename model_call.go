package schedtest

import (
	"fmt"
	"go/constant"
	"go/types"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/gosource"
)

// osDeadlineExceeded is os.ErrDeadlineExceeded. Like the context errors it
// has a fixed ID, so its Timeout methods and type need no lookup.
const osDeadlineExceeded int64 = -3

// sentinel gives a package error a stable identity across loads.
func (v *Executor) sentinel(g *ssa.Global) int64 {
	value, known := v.errorValues[g]
	if known {
		g = value.root
	}
	if g.Pkg.Pkg.Path() == "context" {
		if g.Name() == "Canceled" {
			return canceled
		}
		if g.Name() == "DeadlineExceeded" {
			return deadlineExceeded
		}
	}
	if g.Pkg.Pkg.Path() == "os" && g.Name() == "ErrDeadlineExceeded" {
		return osDeadlineExceeded
	}
	// Every consumer, including compiled nil comparisons, must see
	// zero for a nil interface. Never give it a nonzero identity.
	if value.presence == nilSentinel {
		return 0
	}
	if known && value.typ == nil && value.presence != nonNilSentinel {
		panic(limitation(needsValue("whether the error is nil", g)))
	}
	if id, ok := v.sentinels[g]; ok {
		return id
	}
	// Negative IDs below the deadline errors keep sentinels apart from
	// heap addresses in an interface word. See kindOf.
	id := osDeadlineExceeded - 1 - int64(len(v.sentinels))
	if host := hostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]; host != nil && (!known || value.typ != nil) {
		for other, value := range v.sentinels {
			if hostSentinels[other.Pkg.Pkg.Path()+"."+other.Name()] == host { //nolint:errorlint // Interface equality needs the same sentinel.
				id = value
				break
			}
		}
	}
	v.sentinels[g] = id
	return id
}

// isSentinel reports whether the model can treat a global error as a fixed
// value.
func (a *analysis) isSentinel(g *ssa.Global) bool {
	if !types.Identical(g.Type().Underlying().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
		return false
	}
	if g.Pkg.Pkg.Path() == "context" && (g.Name() == "Canceled" || g.Name() == "DeadlineExceeded") {
		return true
	}
	if g.Pkg.Pkg.Path() == "os" && g.Name() == "ErrDeadlineExceeded" {
		return true
	}
	known := g.Pkg.Pkg.Path() == "io" && hostSentinels["io."+g.Name()] != nil
	init := g.Pkg.Func("init")
	if init == nil || len(init.Blocks) == 0 {
		return known
	}
	for _, ins := range a.scope(g.Pkg).uses[g][init] {
		if store, ok := ins.(*ssa.Store); ok && store.Addr == g {
			if call, ok := store.Val.(*ssa.Call); ok {
				fn := call.Call.StaticCallee()
				known = fn != nil && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "errors" && fn.Name() == "New"
			}
		}
	}
	return known
}

// builtin executes a Go built-in on the current frame's operands.
func (v *Executor) builtin(name string, args []ssa.Value) int64 {
	x := args[0]
	if _, ok := x.Type().Underlying().(*types.Map); ok {
		addr := v.eval(x)
		switch name {
		case "len":
			return int64(len(v.entries(addr)) / 2)
		case "clear":
			if addr != 0 {
				v.mapWrite(addr, 0, mapAll(addr))
				if dynamicKey(x.Type().Underlying().(*types.Map).Key()) {
					v.Store(addr+1, 0)
				}
				delete(v.mapEdits, addr)
			}
		case "delete":
			v.update(x, args[1], nil)
		default:
			panic(limitation("unsupported map builtin"))
		}
		return 0
	}
	switch name {
	case "StringData":
		// Strings are interned IDs, not memory. Each call copies the text
		// to a new allocation, so two calls never return the same pointer.
		text := v.text[v.eval(x)]
		if len(text) == 0 {
			return 0
		}
		return v.bytes(text, types.Typ[types.Byte])
	case "SliceData":
		base, _, _, _ := v.slice(x)
		return base
	case "Slice":
		return v.unsafeSlice(x, v.eval(args[1]))
	case "len", "cap":
		if _, ok := x.Type().Underlying().(*types.Chan); ok {
			a := v.eval(x)
			if v.timerChannel(a) {
				return 0
			}
			if a == 0 {
				return 0
			}
			if name == "len" {
				v.act()
				return v.Load(a + 2)
			}
			return v.Load(a)
		}
		if b, ok := x.Type().Underlying().(*types.Basic); ok && b.Info()&types.IsString != 0 {
			return int64(len(v.text[v.eval(x)]))
		}
		_, n, c, _ := v.slice(x)
		if name == "cap" {
			return c
		}
		return n
	case "clear":
		base, n, _, size := v.slice(x)
		for i := range n * size {
			v.Store(base+i, 0)
		}
		return 0
	case "append", "copy":
		dst, n, c, size := v.slice(x)
		var src, m int64
		var text string
		if isText(args[1].Type()) {
			text = v.text[v.eval(args[1])]
			m = int64(len(text))
		} else {
			src, m, _, _ = v.slice(args[1])
		}
		if name == "append" && m > math.MaxInt-n {
			panic(runtimeError("runtime error: growslice: len out of range"))
		}
		if size == 0 {
			if name == "copy" {
				return min(n, m)
			}
			if m == 0 {
				return v.eval(x)
			}
			if n+m <= c {
				return v.pack(dst, n+m, c)
			}
			return v.zeroSizeSlice(x.Type().Underlying().(*types.Slice).Elem(), n+m, n+m)
		}
		start := int64(0)
		if name == "copy" {
			m = min(n, m)
		} else {
			start = n
			if m > c-n {
				// Growth doubles, or takes the requested length if that
				// is larger, rather than following Go's size classes.
				// Docs tell users not to rely on the resulting capacity.
				// Doubling stops at the allocation limit, so an append
				// that fits is not refused because of spare capacity.
				c = max(n+m, min(2*c, maxWords/size))
				if c > maxWords/size {
					panic(limitation("append exceeds model allocation limit"))
				}
				a := v.allocateSlice(c*size, x.Type().Underlying().(*types.Slice).Elem())
				for i := range n * size {
					v.Store(a+i, v.Load(dst+i))
				}
				dst = a
			}
		}
		to, words := dst+start*size, m*size
		switch {
		case text != "":
			for i := range words {
				v.Store(to+i, int64(text[i]))
			}
		case (to+words <= src || src+words <= to) && len(v.scratchWords) == 0:
			for i := range words {
				v.Store(to+i, v.Load(src+i))
			}
		default:
			// Read first for overlapping ranges and so a failed Scratch
			// read cannot leave a partial copy.
			values := make([]int64, words)
			for i := range words {
				values[i] = v.Load(src + i)
			}
			for i := range words {
				v.Store(to+i, values[i])
			}
		}
		if name == "copy" {
			return m
		}
		if m == 0 {
			return v.eval(x)
		}
		return v.pack(dst, n+m, c)
	case "complex":
		return v.pairWord(v.eval(x), v.eval(args[1]))
	case "real", "imag":
		z := v.eval(x)
		if z == 0 {
			return 0
		}
		return v.values[z][boolWord(name == "imag")]
	case "min", "max":
		y := v.eval(x)
		for _, a := range args[1:] {
			z := v.eval(a)
			if floating(x.Type()) {
				k := x.Type().Underlying().(*types.Basic).Kind()
				a, b := floatValue(k, y), floatValue(k, z)
				if name == "min" {
					y = floatWord(k, min(a, b))
				} else {
					y = floatWord(k, max(a, b))
				}
				continue
			}
			if name == "min" && v.less(x.Type(), z, y) || name == "max" && v.less(x.Type(), y, z) {
				y = z
			}
		}
		return y
	case "ssa:wrapnilchk":
		// The SSA name may refer to an alias. Go names the wrapper
		// after the defined receiver type and hides its type arguments.
		p := v.eval(x)
		if p == 0 {
			ptr := types.Unalias(x.Type()).(*types.Pointer)
			recv := types.Unalias(ptr.Elem()).(*types.Named)
			short := recv.Obj().Name()
			if recv.TypeArgs().Len() > 0 {
				short += "[...]"
			}
			name := linkPrefix(recv.Obj().Pkg()) + "." + short
			panic(plainPanic(fmt.Sprintf("value method %s.%s called using nil *%s pointer", name, constant.StringVal(args[2].(*ssa.Const).Value), short)))
		}
		return p
	}
	panic(limitation("unsupported builtin " + name))
}

// lock reports whether the actor parked before acquiring the mutex.
func (v *Executor) lock(how behavior, addr int64) bool {
	if addr >= stackBase {
		panic(limitation("internal error: expected shared mutex"))
	}
	// Parking records only a local intent. The guard and the resumed
	// acquisition read the mutex, so they conflict with a release.
	switch how {
	case tries:
		if v.Load(addr) != 0 {
			return true
		}
	case parks:
		if v.park("lock", 1) {
			v.t.mutex = addr
			return true
		}
		// Only a failed attempt or a lock state in a contract shows the
		// acquisition to others, see holdTried.
		v.acted = false
	}
	if v.Load(addr) != 0 {
		panic("mutex already locked")
	}
	v.note("lock", addr)
	v.Store(addr, 1)
	v.hold(addr)
	return false
}

// notNil returns addr for an operation that does not load the word there,
// and panics like a load when addr is nil.
func notNil(addr int64) int64 {
	if addr == 0 {
		panic(nilDereference)
	}
	return addr
}

// unlock releases the mutex and fails the actor if it was already unlocked.
func (v *Executor) unlock(addr int64) {
	if v.Load(addr) == 0 {
		panic(fatalUnlock("sync: unlock of unlocked mutex"))
	}
	v.note("unlock", addr)
	v.Store(addr, 0)
	v.drop(addr)
}

// beginContract enters the read-only mode of a contract. It reports false in
// a contract, since the code that one calls does not check contracts of its
// own. An invariant is read-only already. keeps says that a value it reads
// is for a later check.
func (v *Executor) beginContract(keeps bool) bool {
	switch v.mode {
	case inContract:
		return false
	case inInvariant:
	default:
		v.outer, v.mode = v.mode, inContract
		v.contract, v.contractDepth, v.keeps = v.size, len(v.t.frames), keeps
		v.saveRestart()
		if v.log != nil {
			v.log.contract = len(v.log.event.Causes)
		}
	}
	return true
}

// endContract leaves the read-only mode of a contract. It does nothing in
// an invariant, which stays read-only. The reads of a contract that holds
// do not explain what the program does, so they leave no causes behind.
func (v *Executor) endContract(holds bool) {
	if v.mode == inContract {
		if v.log != nil && holds {
			v.log.event.Causes = v.log.event.Causes[:v.log.contract]
		}
		v.mode = v.outer
	}
}

// skipSnapshot continues after snapshot n of the function without computing
// its value. Only contracts can read the variable, and they are left out too.
func (f *frame) skipSnapshot(n int64) {
	for pc, ins := range f.code {
		if c, ok := ins.(*ssa.Call); ok && f.ops[pc].op.is("contract.snapshotEnd") && c.Call.Args[0].(*ssa.Const).Int64() == n {
			f.pc = pc + 1
			return
		}
	}
	panic(limitation("internal error: snapshot without an end"))
}

// park offers n choices on first entry and lets the instruction proceed on
// resume. The operation it guards then counts as an act. A caller that
// knows better clears acted, which holds nothing else yet.
func (v *Executor) park(label string, n int) bool {
	switch {
	case v.mode == inActor:
	case v.runsIn(inProbe):
		panic(limitation("unsupported scheduling point in Can: " + label))
	case v.mode == inContract:
		panic(misuse("scheduling point in contract: " + label))
	default:
		panic(misuse("scheduling point outside actor: " + label))
	}
	if v.resuming {
		if label != v.resumes {
			panic(limitation("internal error: " + label + " resumed from " + v.resumes))
		}
		v.resuming, v.acted = false, true
		return false
	}
	v.t.gate = label
	v.t.variants = n
	return true
}

// act records that the step did something another actor can observe, or
// observed something another actor can change. Checks and contracts leave no
// trace of their own. If another actor changes what one of them read later in
// the step, the schedule in which it does so before the step fails the same
// check. A snapshot and old carry what they read past the change, which no
// other schedule shows, so there it counts as in any other code.
func (v *Executor) act() {
	if v.mode != inInvariant && (v.mode != inContract || v.keeps) {
		v.acted = true
	}
}

// gap parks before an operation that other actors can observe, if the step
// has already acted. Go can preempt the actor between the two, so another
// actor can see the first act and miss the second, or change what the
// first one read. Without an earlier act, the schedule that delays the
// whole step covers the gap. The next step runs the instruction from the
// start, with nothing done before it.
func (v *Executor) gap(label string) bool {
	if !v.acted || v.mode != inActor {
		return false
	}
	v.t.gate, v.t.variants = label, delivered
	return true
}

// split reports whether the rule asks for a gap between an earlier act and an
// operation on the object at addr.
//
// An unlock only lets others run, so a gap before it shows nothing unless
// something tells a lock about to be released from a free one. TryLock,
// TryRLock and a contract on the lock state do. Held and a lock order see
// only the locks of the actor that asks, so there only the release of
// another actor's lock counts. An actor's own release needs no gap even if
// another actor could release the lock first. Without the gap that release
// comes second, finds the lock free and fails.
//
// Taking from the counter of a WaitGroup likewise shows only in a contract.
// Adding to it decides whether a Wait passes. delta is what Add adds.
func (v *Executor) split(gap gapRule, addr, delta int64) bool {
	switch gap {
	case gapBefore:
		return true
	case gapUnlock:
		return v.tryLocks || v.holders && !slices.Contains(v.heldBy(v.t), addr)
	case gapRUnlock:
		return v.tryLocks || v.holders && !slices.Contains(v.heldBy(v.t), -addr)
	case gapCount:
		return delta > 0 || v.syncState
	}
	return false
}

// condPark labels an actor parked in Cond.Wait on a Locker other than a
// *sync.Mutex.
const condPark = "Cond.Wait"

// A Cond has one word each for noCopy, L, notifyList and copyChecker.
// The latter two have model-specific layouts in specialKinds.
const (
	condLocker  = 1
	condSkipped = 2 // tickets left by a panic before parking
	condChecker = 3
)

// boxedLock reports whether the Cond at addr has a Locker other than a
// *sync.Mutex, which Wait must call through the interface.
func (v *Executor) boxedLock(addr int64) bool {
	return addr != 0 && kindOf(v.Load(addr+condLocker)) == wordBox
}

// changeWaiters checks the address of a Cond. Waiting and notifying both change
// its waiter set.
func (v *Executor) changeWaiters(addr int64) {
	notNil(addr)
	switch v.Load(addr + condChecker) {
	case 0:
		v.Store(addr+condChecker, addr)
	case addr:
	default:
		panic(libraryPanic("sync.Cond is copied"))
	}
	if v.tracking != nil {
		v.tracking.Write |= resourceBit(addr)
	}
}

// waitMutex runs Wait of a Cond whose Locker is a *sync.Mutex and reports
// whether the actor suspended.
func (v *Executor) waitMutex(how behavior, addr int64) bool {
	v.changeWaiters(addr)
	mu := v.Load(addr + condLocker)
	if mu == 0 {
		if !v.resuming {
			// Wait takes its ticket before calling L.Unlock. A panic
			// from L.Lock after a wakeup leaves no ticket behind.
			if v.waiters(addr) != 0 {
				panic(limitation("nil Cond.L while other actors wait"))
			}
			v.Store(addr+condSkipped, v.Load(addr+condSkipped)+1)
			v.act()
		}
		panic(nilDereference)
	}
	if v.resuming && v.Load(mu) != 0 {
		// The wakeup read L, see wake. Another actor gave it a held
		// lock after that, which races with this read in Go.
		panic(limitation("sync.Cond.L changed after the wakeup"))
	}
	if mu < 0 || mu >= v.size {
		panic(limitation("internal error: expected shared condition mutex"))
	}
	if how == blocks || v.park("reacquire", 1) {
		v.mustNotWait()
		v.unlock(mu)
		v.note("wait", addr)
		v.t.mutex, v.t.cond = mu, addr
		return true
	}
	v.acted = false
	v.note("lock", mu)
	v.Store(mu, 1)
	v.hold(mu)
	return false
}

// notify wakes one actor that waits on the Cond at addr, or all of them, and
// reports whether the actor suspended first.
func (v *Executor) notify(how behavior, addr int64, one bool) bool {
	if one && how == parks && v.park("signal", 1) {
		v.t.signal = addr
		return true
	}
	v.changeWaiters(addr)
	if one {
		v.note("signal", addr)
	} else {
		v.note("broadcast", addr)
	}
	// This counts without a waiter too. One can join right after it.
	v.act()
	// A notification reads and updates other continuations.
	if v.work != nil {
		v.work.record = nil
	}
	// Tickets from failed Unlock calls precede all live waiters.
	if skipped := v.Load(addr + condSkipped); skipped != 0 {
		if one {
			v.Store(addr+condSkipped, skipped-1)
			return false
		}
		v.Store(addr+condSkipped, 0)
	}
	// Visit waiters in the same actor order used by offer. A signal
	// selects one waiter by rank and a broadcast wakes them all.
	skip := v.variant
	for id := range v.actors {
		if v.actors[id].cond != addr {
			continue
		}
		if one && skip > 0 {
			skip--
			continue
		}
		if v.log != nil {
			v.log.wake(id)
		}
		v.wake(&v.actors[id], addr)
		if one {
			return false
		}
	}
	// Can runs a separate thread on a copy. Its Locker can notify
	// its own waiter during Unlock, after any earlier waiters.
	if v.probeWaiting(addr) {
		v.wake(v.t, addr)
	}
	return false
}

// waiting reports whether the actor is blocked until a notification. An
// actor that is still in the Unlock of its Locker is on the wait list too,
// but it can run, and what it waits for is up to Unlock.
func (t *thread) waiting() bool {
	// A gap before a nested Wait still has the outer ticket. Let the
	// nested call run so mustNotWait can reject it.
	if t.cond == 0 || t.variants == delivered {
		return false
	}
	f := t.top()
	op := f.ops[f.pc].op
	return op.is("sync.Cond.Wait") || op.is("libmodel.condPark")
}

// mustNotWait rejects a Cond.Wait of an actor that is on a wait list
// already. The Unlock of a Locker can call Wait itself, or panic and leave
// the actor on the list.
func (v *Executor) mustNotWait() {
	if v.t.cond != 0 {
		panic(limitation("Cond.Wait before the Locker.Unlock of an earlier Wait returned"))
	}
}

// wake removes t from the wait list of the Cond at addr. Go locks c.L
// after the wakeup, so a waiter that began with a *sync.Mutex now waits
// for the lock that L holds. A nil L or another Locker leaves it ready to
// panic or to call condLock.
func (v *Executor) wake(t *thread, addr int64) {
	waiting := t.waiting()
	t.cond = 0
	if !waiting || t.mutex == 0 {
		return
	}
	t.mutex = 0
	if mu := v.Load(addr + condLocker); mu > 0 && mu < v.size {
		t.mutex = mu
	}
}

// call keeps the caller at the call instruction until the result is ready. A
// condition wait releases the mutex once and reacquires it on resume.
func (v *Executor) call(i *ssa.Call) bool {
	c := &i.Call
	f := v.t.top()
	site := &f.ops[f.pc]
	op, gap := site.op, site.gap
	if op == nil {
		if b, ok := c.Value.(*ssa.Builtin); ok {
			x := int64(0)
			if b.Name() == "recover" {
				x = v.recover()
			} else {
				x = v.builtin(b.Name(), c.Args)
			}
			return v.finish(f, x, finished)
		}
		if c.IsInvoke() {
			switch c.Method.Name() {
			case "Error", "Unwrap", "Timeout", "Temporary", "Is":
				if x := v.eval(c.Value); v.builtinErrorMethod(x, c.Method) {
					if kindOf(x) == wordBox {
						op := intrinsics["syscall.Errno."+c.Method.Name()]
						a := words{v.values[-stackBase-x][1]}
						for n, arg := range c.Args {
							a[n+1] = v.eval(arg)
						}
						result, out := v.operate(op, op.gap, c, a)
						return v.finish(f, result, out)
					}
					if c.Method.Name() == "Error" && v.customJoin(x) {
						v.runCopy("errors.JoinText", x)
						return false
					}
					return v.finish(f, v.errorMethod(x, c.Method.Name()), finished)
				}
			}
			if x := v.lockerBox(c.Value.Type(), v.eval(c.Value)); kindOf(x) == wordContext {
				if c.Method.Name() == "Value" {
					return v.finish(f, v.contextValue(x, v.eval(c.Args[0])), finished)
				}
				return v.finish(f, v.contextMethod(x, c.Method.Name()), finished)
			}
			fn, args := v.method(c)
			v.invoke(fn, args...)
			return false
		}
		fn := v.eval(c.Value)
		if !v.stopFunc(fn) {
			var buf [6]int64
			v.invoke(fn, v.arguments(buf[:0], c.Args)...)
			return false
		}
		op = intrinsics["context.stop"]
		gap = op.gap
	}
	x, out := v.operate(op, gap, c, v.operands(op, c))
	return v.finish(f, x, out)
}

// finish takes the result of a call at the current instruction of f and
// reports whether the actor stopped.
func (v *Executor) finish(f *frame, x int64, out outcome) bool {
	switch out {
	case stopped:
		return true
	case entered:
		return false
	}
	f.regs[f.ops[f.pc].dst] = x
	f.pc++
	if out == spawned && v.mode != inSetup {
		v.t.gate, v.t.variants = "spawn", delivered
		return true
	}
	return false
}

// operands evaluates what a call passes to op.
func (v *Executor) operands(op *intrinsic, c *ssa.CallCommon) (a words) {
	n := 0
	if op.use&takesCallee != 0 {
		a[0], n = v.eval(c.Value), 1
	}
	// Only a function named in ModelConfig can have more arguments, and
	// nothing reads those. See function.
	for _, x := range c.Args[:min(len(c.Args), len(a)-n)] {
		a[n] = v.eval(x)
		n++
	}
	return a
}

// operate runs an operation of the model, after a gap if the rule asks for one.
func (v *Executor) operate(op *intrinsic, gap gapRule, c *ssa.CallCommon, a words) (int64, outcome) {
	if v.acted && v.split(gap, a[0], a[1]) && v.gap(op.label) {
		v.t.stopsTimer = op.has(stopsTimer)
		return 0, stopped
	}
	if op.use&needsContexts != 0 && kindOf(a[0]) == wordBox {
		panic(limitation("custom context parent is unsupported"))
	}
	how := op.in[v.mode]
	if how == asAround {
		how = op.in[v.outer]
	}
	if how == refuses {
		text := strings.Replace(op.refusal, "%s", v.readOnly(), 1)
		panic(misuse(text))
	}
	x, out := op.run(v, how, c, a)
	if op.use&invisible == 0 && (out == finished || out == spawned) {
		v.act()
	}
	return x, out
}

// gosched runs runtime.Gosched and the functions that ModelConfig.Yield names.
func (v *Executor) gosched(how behavior, _ words) bool {
	if how == parks && v.park("yield", 1) {
		return true
	}
	v.acted = false
	return false
}

// yieldNamed steps a sync replacement like an atomic operation, so it runs
// without yielding in setup and checks.
func (v *Executor) yieldNamed(how behavior, a words) bool {
	return how == parks && v.park(v.text[a[0]], 1)
}

func (v *Executor) goexit(behavior, *ssa.CallCommon, words) (int64, outcome) {
	// The run loop runs the deferred calls of every frame, and the
	// actor ends once the last one returns.
	v.t.top().unwind = exiting
	return 0, entered
}

func (v *Executor) sleep(_ behavior, a words) bool {
	if v.tracking != nil {
		v.tracking.Write |= clockBit
	}
	if a[0] > 0 {
		if v.park("wake", 1) {
			v.t.wake = v.deadline(a[0])
			return true
		}
		v.acted = false
	}
	return false
}

// actorIndex converts a scheduler handle to a registration number. Go
// statements in setup use scheduler slots without registering actors.
func (s *image) actorIndex(handle int64) int64 {
	// An ordinary address points to a zero Actor. Analysis refuses
	// copying through *Actor, so only registration can set the index.
	if notNil(handle) <= actorRef {
		return 0
	}
	slot := handle - actorRef - 1
	index := slot
	for child := range s.setupChildren {
		if int64(child) < slot {
			index--
		}
	}
	return index
}

// choose runs a step with n choices and returns the chosen one.
func (v *Executor) choose(handle, label, n int64) (int64, outcome) {
	if int(n) < 1 {
		panic(misuse("invalid choice count"))
	}
	slot := notNil(handle) - actorRef - 1
	if v.mode == inActor {
		if slot < 0 || slot >= int64(len(v.actors)) {
			panic(limitation("scheduling with an unregistered Actor"))
		}
		if v.t != &v.actors[slot] {
			panic(limitation("scheduling with another actor's handle"))
		}
	}
	if v.park(v.text[label], int(n)) {
		return 0, stopped
	}
	v.acted = false
	return v.variant, finished
}

// checkContract ends a contract with its verdict a[0]. The other operands are
// the text of the failure, whether it is a requires and whether it reads old
// values.
func (v *Executor) checkContract(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	v.endContract(a[0] != 0)
	if a[0] != 0 {
		return 0, finished
	}
	v.failure = v.text[a[1]]
	if a[2] != 0 {
		// A requires failed. The caller of a method value is below the
		// wrapper that calls the method.
		n := len(v.t.frames) - 2
		for n >= 0 && wrapper(v.t.frames[n].fn) {
			n--
		}
		if n >= 0 {
			v.failure += ", called from " + v.t.frames[n].site()
		}
	} else if v.log != nil && a[3] != 0 {
		v.log.explainOld(v.t)
	}
	v.violation = true
	return 0, stopped
}

// leaveContract ends a contract without a verdict.
func (v *Executor) leaveContract() {
	if v.log != nil && v.mode == inContract {
		v.log.saveOld(v.t)
	}
	v.endContract(true)
}

func (v *Executor) beginSnapshot(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	if !v.beginContract(true) {
		v.t.top().skipSnapshot(a[0])
		return 0, entered
	}
	return 0, finished
}

// unwinding reports whether the function that carries the running contract
// panics or exits. The deferred check runs in its own frame below it.
func (v *Executor) unwinding() bool {
	u := v.t.frames[len(v.t.frames)-2].unwind
	return u.panics() || u == exiting
}

func (v *Executor) putPool(how behavior, a words) bool {
	if v.reusePools && how == parks && v.park("sync.Pool.Put", 1) {
		return true
	}
	if v.reusePools && a[1] != 0 {
		v.Store(a[0], a[1])
	}
	return false
}

func (v *Executor) getPool(how behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	if v.reusePools && how == parks && v.park("sync.Pool.Get", 1) {
		return 0, stopped
	}
	if x := v.Load(a[0]); x != 0 {
		v.Store(a[0], 0)
		return x, finished
	}
	if f := v.pools[c.Args[0].(*ssa.Global)]; f != nil {
		v.invoke(v.pack(v.function(f).id))
		return 0, entered
	}
	return 0, finished
}

func (v *Executor) growSlice(_ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	base, n, capacity, size := v.slice(c.Args[0])
	if a[1] < 0 {
		panic(libraryPanic("cannot be negative"))
	}
	if a[1] <= capacity-n {
		return a[0], finished
	}
	elem := c.Args[0].Type().Underlying().(*types.Slice).Elem()
	if a[1] > math.MaxInt-n || makeOverflow(n+a[1], gcSizes.Sizeof(elem), 0) {
		// Instrumentation disables the compiler's append-of-make rewrite.
		// Grow then allocates the missing elements before the append.
		if gosource.Instrumented() {
			missing := a[1] - (capacity - n)
			checkMakeSlice(missing, missing, elem)
		}
		panic(runtimeError("runtime error: growslice: len out of range"))
	}
	if size == 0 {
		return v.zeroSizeSlice(elem, n, n+a[1]), finished
	}
	if n+a[1] > maxWords/size {
		panic(limitation("slices.Grow exceeds model allocation limit"))
	}
	grown := max(n+a[1], min(2*capacity, maxWords/size))
	addr := v.allocateSlice(grown*size, elem)
	for j := range capacity * size {
		v.Store(addr+j, v.Load(base+j))
	}
	return v.pack(addr, n, grown), finished
}

func (v *Executor) containsElement(_ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	base, n, _, _ := v.slice(c.Args[0])
	for j := range n {
		if v.Load(base+j) == a[1] {
			return 1, finished
		}
	}
	return 0, finished
}

// runCopy calls the Go copy of a library function that runs methods of the
// program.
func (v *Executor) runCopy(name string, args ...int64) {
	v.invoke(v.pack(v.function(v.errorModels[name]).id), args...)
}

func (v *Executor) isError(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	if a[0] == 0 || a[1] == 0 {
		return boolWord(a[0] == a[1]), finished
	}
	found, custom := v.walkErrors(a[0], func(x int64) bool { return v.sameError(x, a[1]) })
	if custom {
		v.runCopy("errors.Is", a[0], a[1])
		return 0, entered
	}
	return boolWord(found), finished
}

func (v *Executor) asError(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	found, custom := v.asBuiltin(a[0], a[1])
	if custom {
		v.runCopy("errors.As", a[0], a[1])
		return 0, entered
	}
	return boolWord(found), finished
}

func (v *Executor) unwrapError(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	if v.customError(a[0]) {
		v.runCopy("errors.Unwrap", a[0])
		return 0, entered
	}
	if kindOf(a[0]) == wordError && v.Load(errorTag-a[0]+1) == 1 {
		return v.Load(errorTag - a[0] + 2), finished
	}
	return 0, finished
}

// formatsOwn starts the copy of a formatting function if one of its operands
// has methods of the program.
func (v *Executor) formatsOwn(name string, c *ssa.CallCommon, a words, plan formatPlan) bool {
	if !v.customOperands(c.Args[1], plan.operands) {
		return false
	}
	v.runCopy(name, a[0], a[1], v.str(plan.verbs()))
	return true
}

// Can uses a detached thread, including while its Locker runs a contract.
func (v *Executor) probeWaiting(addr int64) bool {
	return v.runsIn(inProbe) && v.t.cond == addr
}

// waiters counts the actors on the wait list of the Cond at addr.
func (v *Executor) waiters(addr int64) int64 {
	n := boolWord(v.probeWaiting(addr))
	for i := range v.actors {
		if v.actors[i].cond == addr {
			n++
		}
	}
	return n
}

func (v *Executor) newCond(_ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	t := c.Signature().Results().At(0).Type().Underlying().(*types.Pointer).Elem()
	cond := v.allocate(width(t), t)
	v.Store(cond+condLocker, a[0])
	return cond, finished
}

func (v *Executor) waitCond(how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	if v.boxedLock(a[0]) {
		// Go runs Wait through the Locker. The call returns when
		// condWait does. A Wait that began with a *sync.Mutex locks
		// the Locker that L holds after the wakeup.
		wait := v.condWait
		if v.resuming {
			v.park("reacquire", 1)
			wait = wait.Pkg.Func("condLock")
		}
		v.invoke(v.pack(v.function(wait).id), a[0])
		return 0, entered
	}
	if v.waitMutex(how, a[0]) {
		return 0, stopped
	}
	return 0, finished
}

// condJoin puts the actor on the wait list of a Cond with another Locker.
func (v *Executor) condJoin(_ behavior, a words) bool {
	v.changeWaiters(a[0])
	v.mustNotWait()
	v.note("wait", a[0])
	v.t.cond = a[0]
	return false
}

// condPark waits until a notification clears cond.
func (v *Executor) condPark(how behavior, _ words) bool {
	if how == blocks {
		return v.t.cond != 0
	}
	return (v.t.cond != 0 || v.resuming) && v.park(condPark, 1)
}

// registerActors adds the actors of Go, or of Group, which numbers them.
func (v *Executor) registerActors(label, count, fn int64, numbered bool) {
	if v.mode != inSetup {
		panic(misuse("register actors during setup"))
	}
	if count <= 0 || count > 1024 {
		panic(misuse("invalid group size"))
	}
	if count > 1 {
		v.groups = append(v.groups, group{len(v.actors), len(v.actors) + int(count)})
	}
	if !numbered && v.text[label] == "" {
		label = v.str(fmt.Sprintf("actor%d", len(v.actors)-len(v.setupChildren)))
	}
	if fn == 0 {
		panic(misuse("nil actor"))
	}
	for index := range count {
		entry := v.text[label]
		if numbered {
			entry = fmt.Sprintf("%s[%d]", entry, index)
		}
		v.entryLabels = append(v.entryLabels, entry)
		child := Executor{image: v.image, t: &thread{gate: v.text[label], variants: 1}}
		child.invoke(fn, actorHandle(len(v.actors)))
		v.actors = append(v.actors, *child.t)
	}
}

// callSite returns the file and line of the current instruction.
func (v *Executor) callSite() string {
	pos := v.t.top().position()
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

func (v *Executor) registerTransition(a words) {
	if v.mode != inSetup || a[1] == 0 || a[2] == 0 {
		panic(misuse("register a transition check during setup"))
	}
	v.transitions = append(v.transitions, transitionCheck{a[1], a[2], v.callSite()})
}

func (v *Executor) registerInvariant(a words) {
	if v.mode != inSetup || a[1] == 0 {
		panic(misuse("register invariants during setup"))
	}
	v.checks = append(v.checks, a[1])
	v.checkSites = append(v.checkSites, v.callSite())
}

// registerPredicate adds a named predicate and returns its name.
func (v *Executor) registerPredicate(a words) string {
	label := v.text[a[1]]
	if v.mode != inSetup || label == "" || a[2] == 0 {
		panic(misuse("register a named predicate during setup"))
	}
	if v.predicates == nil {
		v.predicates = make(map[string]int64)
	}
	if _, ok := v.predicates[label]; ok {
		panic(misuse("duplicate predicate " + label))
	}
	v.predicates[label] = a[2]
	return label
}
