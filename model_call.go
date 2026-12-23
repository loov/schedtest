package schedtest

import (
	"cmp"
	"fmt"
	"go/constant"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/loov/schedtest/internal/contract"
	"golang.org/x/tools/go/ssa"
)

// intrinsicUse records what a modeled call needs from analysis.
type intrinsicUse uint32

const (
	needsBacking intrinsicUse = 1 << iota
	needsGuard
	needsTryLocks
	needsContexts
	needsClock
	needsWaiters
	needsProbes
	needsPool
	needsHolders
	needsSyncState
	deferrable
	// registers marks a call that changes the scenario, which only setup
	// can do.
	registers
	// invisible marks a call that no other actor can observe or influence
	// through synchronization, or that calls act itself when one can. See
	// gap for what depends on it.
	invisible
	// gapBefore marks a call that needs a gap before it, because running it
	// together with an earlier act hides an order Go allows. The next two
	// need one only at times, see split. Every other entry either parks by
	// itself or has a reason in TestIntrinsicGaps to stay in the step. The
	// start of a contract gets it from directiveParks.
	gapBefore
	gapUnlock
	gapCount
	// quiet marks a call that runs no code of the program and before which the
	// program has no switch point, so that a directive needs none for it. See
	// directiveParks, which follows those with a copy in errorModels.
	quiet
	// mayLock marks the start of a directive that may take a lock, see waitLock.
	mayLock
)

// intrinsics lists the library and schedtest calls that Executor.call
// runs itself, apart from the bits and atomic families, which have
// their own tables. intrinsic returns no other names, so analysis
// interprets or rejects every other call at load. TestIntrinsicTable
// checks that call handles each entry.
//
// The first three are not library functions: the close builtin, a call of
// a context's cancel function and a call of the function that
// context.AfterFunc returns.
var intrinsics = map[string]intrinsicUse{
	"close":          gapBefore | invisible,
	"context.cancel": gapBefore | invisible,
	"context.stop":   gapBefore,

	"runtime.Gosched":        invisible,
	"runtime.Goexit":         invisible,
	"contract.check":         invisible | quiet,
	"contract.unwinding":     invisible | quiet,
	"contract.begin":         invisible | quiet,
	"contract.end":           invisible | quiet,
	"contract.snapshotBegin": invisible | quiet,
	"contract.snapshotEnd":   invisible | quiet,
	"contract.Held":          needsHolders | invisible | quiet,
	"contract.RHeld":         needsHolders | invisible | quiet,
	"contract.MutexLocked":   invisible | needsTryLocks | quiet,
	"contract.RWMutexLocked": invisible | needsTryLocks | quiet,
	"contract.Readers":       invisible | needsTryLocks | quiet,
	"contract.Count":         invisible | needsSyncState | quiet,
	"contract.Done":          invisible | needsSyncState | quiet,
	"contract.Waiters":       needsWaiters | invisible | needsSyncState | quiet,
	"libmodel.yield":         0,
	"libmodel.condJoin":      0,
	"libmodel.condPark":      0,
	"testing.common.Helper":  invisible | quiet,
	"testing.common.Fatal":   invisible | quiet,
	"testing.common.Fatalf":  invisible | quiet,
	"testing.common.Error":   invisible | quiet,
	"testing.common.Errorf":  invisible | quiet,
	"schedtest.Actor.Fatal":  invisible,
	"schedtest.Actor.Fatalf": invisible,

	"sync.Pool.Put":              needsPool | needsBacking | invisible,
	"sync.Pool.Get":              needsPool | needsBacking | invisible,
	"schedtest.Scenario.Waiters": needsWaiters | quiet,
	"schedtest.Scenario.Can":     needsProbes,

	"sync.WaitGroup.Go":     needsGuard | gapBefore,
	"sync.WaitGroup.Add":    needsGuard | invisible | gapCount,
	"sync.WaitGroup.Done":   needsGuard | deferrable | invisible | gapCount,
	"sync.WaitGroup.Wait":   needsGuard | invisible,
	"sync.Once.Do":          needsGuard | invisible,
	"sync.RWMutex.RLock":    needsGuard | invisible,
	"sync.RWMutex.Lock":     needsGuard | invisible,
	"sync.RWMutex.RUnlock":  needsGuard | deferrable | gapUnlock,
	"sync.RWMutex.Unlock":   needsGuard | deferrable | gapUnlock,
	"sync.RWMutex.TryLock":  needsGuard | needsTryLocks,
	"sync.RWMutex.TryRLock": needsGuard | needsTryLocks,
	"sync.Mutex.TryLock":    needsTryLocks,
	"sync.Mutex.Lock":       deferrable | invisible,
	"sync.Mutex.Unlock":     deferrable | gapUnlock,
	"sync.NewCond":          invisible | quiet,
	"sync.Cond.Wait":        invisible | gapBefore,
	"sync.Cond.Broadcast":   gapBefore,
	"sync.Cond.Signal":      0,

	"syscall.Errno.Error":    needsBacking | invisible | quiet,
	"slices.Grow":            needsBacking | invisible | quiet,
	"slices.Contains":        invisible | quiet,
	"strconv.Itoa":           invisible | quiet,
	"strconv.FormatBool":     invisible | quiet,
	"trace.IsEnabled":        needsBacking | invisible | quiet,
	"trace.NewTask":          needsBacking | invisible | quiet,
	"trace.End":              needsBacking | deferrable | invisible | quiet,
	"errors.New":             needsBacking | invisible | quiet,
	"errors.Join":            needsBacking | invisible | quiet,
	"errors.Unwrap":          needsBacking | invisible,
	"errors.Is":              needsBacking | invisible,
	"errors.As":              needsBacking | invisible,
	"libmodel.errorChildren": invisible | quiet,
	"libmodel.assignError":   invisible | quiet,
	"libmodel.sameError":     invisible | quiet,
	"libmodel.hash":          invisible | quiet,
	"libmodel.errorf":        needsBacking | invisible | quiet,
	"fmt.Errorf":             needsBacking | invisible,
	"fmt.Sprintf":            invisible,
	"fmt.Sprint":             invisible | quiet,
	"fmt.Sprintln":           invisible,

	"context.Background":        needsBacking | needsGuard | needsContexts | invisible | quiet,
	"context.TODO":              needsBacking | needsGuard | needsContexts | invisible | quiet,
	"context.WithValue":         needsBacking | needsGuard | needsContexts | invisible | quiet,
	"context.WithoutCancel":     needsBacking | needsGuard | needsContexts | invisible | quiet,
	"context.AfterFunc":         needsBacking | needsGuard | needsContexts,
	"context.Cause":             needsBacking | needsGuard | needsContexts | invisible | quiet,
	"context.WithCancel":        needsBacking | needsGuard | needsContexts | invisible,
	"context.WithCancelCause":   needsBacking | needsGuard | needsContexts | invisible,
	"context.WithTimeout":       needsBacking | needsGuard | needsContexts | needsClock,
	"context.WithTimeoutCause":  needsBacking | needsGuard | needsContexts | needsClock,
	"context.WithDeadline":      needsBacking | needsGuard | needsContexts | needsClock,
	"context.WithDeadlineCause": needsBacking | needsGuard | needsContexts | needsClock,

	"time.NewTimer":     needsBacking | needsGuard | needsClock,
	"time.After":        needsBacking | needsGuard | needsClock,
	"time.NewTicker":    needsBacking | needsGuard | needsClock,
	"time.Tick":         needsBacking | needsGuard | needsClock,
	"time.Ticker.Reset": needsBacking | needsGuard | needsClock | gapBefore,
	"time.Ticker.Stop":  needsBacking | needsGuard | needsClock | deferrable | gapBefore,
	"time.Sleep":        needsClock | invisible,
	"time.AfterFunc":    needsClock,
	"time.Now":          quiet,
	"time.Since":        quiet,
	"time.Until":        quiet,
	"time.Time.Before":  invisible | quiet,
	"time.Time.After":   invisible | quiet,
	"time.Time.Equal":   invisible | quiet,
	"time.Time.Compare": invisible | quiet,
	"time.Time.Sub":     invisible | quiet,
	"time.Time.Add":     invisible | quiet,

	"time.Duration.Nanoseconds":  invisible | quiet,
	"time.Duration.Microseconds": invisible | quiet,
	"time.Duration.Milliseconds": invisible | quiet,
	"time.Time.IsZero":           invisible | quiet,
	"time.Timer.Reset":           gapBefore,
	"time.Timer.Stop":            deferrable | gapBefore,

	"schedtest.InferLanes":          registers,
	"schedtest.Scratch":             registers,
	"schedtest.Lanes":               registers,
	"schedtest.Transition":          registers,
	"schedtest.Scenario.Go":         registers,
	"schedtest.Scenario.Group":      registers,
	"schedtest.Scenario.Invariant":  registers,
	"schedtest.Scenario.Predicate":  registers,
	"schedtest.Scenario.Cover":      registers,
	"schedtest.Scenario.Eventually": registers,
	"schedtest.Scenario.LeadsTo":    registers,
	"schedtest.History.Begin":       gapBefore,
	"schedtest.History.End":         0,
	"schedtest.Actor.Index":         invisible | quiet,
	"schedtest.Actor.Step":          invisible,
	"schedtest.Actor.Choose":        invisible,
	"schedtest.Actor.ChooseNamed":   invisible,
}

// intrinsic returns the model's operation name for a function that the
// model executes itself, or an empty string.
func intrinsic(fn *ssa.Function) string {
	name := intrinsicName(fn)
	if _, ok := intrinsics[name]; ok || strings.HasPrefix(name, "bits.") || strings.HasPrefix(name, "atomic.") || stringFunctions[name] != nil {
		return name
	}
	return ""
}

// operationName is intrinsic for a call, and also names the operations that
// have no function of their own. The stop function of context.AfterFunc is
// known only when it runs, see stopFunc.
func operationName(c *ssa.CallCommon) string {
	if b, ok := c.Value.(*ssa.Builtin); ok && b.Name() == "close" {
		return "close"
	}
	if cancelFunc(c.Value.Type()) {
		return "context.cancel"
	}
	return intrinsic(c.StaticCallee())
}

// intrinsicUses returns the uses of an operation. The bits and strings
// families only compute a result.
func intrinsicUses(name string) intrinsicUse {
	if strings.HasPrefix(name, "bits.") || stringFunctions[name] != nil {
		return invisible | quiet
	}
	return intrinsics[name]
}

// intrinsicName spells a recognized Go function the way the model names
// its operations, whether or not the model implements it.
func intrinsicName(fn *ssa.Function) string {
	if fn != nil {
		base := fn
		if orig := fn.Origin(); orig != nil {
			base = orig
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "github.com/loov/schedtest" {
			if recv := base.Signature.Recv(); recv != nil {
				if ptr, ok := recv.Type().(*types.Pointer); ok && special(ptr.Elem()) == "github.com/loov/schedtest.History" {
					return "schedtest.History." + base.Name()
				}
			} else {
				switch base.Name() {
				case "Lanes", "Scratch", "InferLanes", "Transition":
					return "schedtest." + base.Name()
				}
			}
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "slices" && base.Name() == "Grow" {
			return "slices.Grow"
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "slices" && base.Name() == "Contains" {
			if t, ok := fn.Signature.Params().At(1).Type().Underlying().(*types.Basic); ok && t.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0 {
				return "slices.Contains"
			}
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "sync/atomic" {
			return atomicName(base)
		}
		if base.Pkg != nil && base.Pkg.Pkg.Path() == "sync" {
			if name := counterName(fn); name != "" {
				return name
			}
		}
	}
	// The lock state stubs are generic, and their instances have no
	// package.
	if fn != nil && fn.Signature.Recv() == nil {
		base := fn
		if orig := fn.Origin(); orig != nil {
			base = orig
		}
		if op := contract.Operations[base.Name()]; op != "" {
			return "contract." + op
		}
	}
	if fn == nil || fn.Pkg == nil {
		return ""
	}
	pkg := fn.Pkg.Pkg.Path()
	if pkg == libModelPath {
		switch fn.Name() {
		case "yield", "condJoin", "condPark", "errorChildren", "assignError", "sameError", "errorf", "hash":
			return "libmodel." + fn.Name()
		}
	}
	if pkg == "runtime/trace" {
		switch fn.Name() {
		case "IsEnabled", "NewTask":
			return "trace." + fn.Name()
		case "End":
			if fn.Signature.Recv() != nil && strings.HasSuffix(fn.Signature.Recv().Type().String(), ".Task") {
				return "trace.End"
			}
		}
	}
	if pkg == "syscall" && fn.Name() == "Error" && fn.Signature.Recv() != nil && special(fn.Signature.Recv().Type()) == "syscall.Errno" {
		return "syscall.Errno.Error"
	}
	if pkg == "strings" && fn.Signature.Recv() == nil && stringFunctions["strings."+fn.Name()] != nil {
		return pkg + "." + fn.Name()
	}
	if pkg == "errors" && (fn.Name() == "As" || fn.Name() == "New" || fn.Name() == "Join" || fn.Name() == "Is" || fn.Name() == "Unwrap") || pkg == "fmt" && (fn.Name() == "Errorf" || fn.Name() == "Sprintf" || fn.Name() == "Sprint" || fn.Name() == "Sprintln") {
		return pkg + "." + fn.Name()
	}
	if pkg == "strconv" && (fn.Name() == "Itoa" || fn.Name() == "FormatBool") {
		return pkg + "." + fn.Name()
	}
	if pkg == "math/bits" && bitFunctions["bits."+fn.Name()] != nil {
		return "bits." + fn.Name()
	}
	if pkg == "runtime" && (fn.Name() == "Gosched" || fn.Name() == "Goexit") {
		return "runtime." + fn.Name()
	}
	if pkg != "context" && pkg != "testing" && pkg != "sync" && pkg != "time" && pkg != "github.com/loov/schedtest" {
		return ""
	}
	if pkg == "github.com/loov/schedtest" {
		pkg = "schedtest"
	}
	if recv := fn.Signature.Recv(); recv != nil {
		t := recv.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		pkg += "." + t.(*types.Named).Obj().Name()
	}
	if strings.HasPrefix(pkg, "schedtest") && pkg != "schedtest.Scenario" && pkg != "schedtest.Actor" && pkg != "schedtest.History" {
		return ""
	}
	return pkg + "." + fn.Name()
}

// osDeadlineExceeded is os.ErrDeadlineExceeded. Like the context errors it
// has a fixed ID, so its Timeout methods and type need no lookup.
const osDeadlineExceeded int64 = -3

// sentinel gives a package error a stable identity across loads.
func (v *Executor) sentinel(g *ssa.Global) int64 {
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
	if id, ok := v.sentinels[g]; ok {
		return id
	}
	// Negative IDs below the deadline errors keep sentinels apart from
	// heap addresses in an interface word. See kindOf.
	id := osDeadlineExceeded - 1 - int64(len(v.sentinels))
	v.sentinels[g] = id
	return id
}

// isSentinel reports whether the model can treat a global error as a fixed
// value.
func isSentinel(g *ssa.Global) bool {
	if !types.Identical(g.Type().Underlying().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
		return false
	}
	if g.Pkg.Pkg.Path() == "context" && (g.Name() == "Canceled" || g.Name() == "DeadlineExceeded") {
		return true
	}
	if g.Pkg.Pkg.Path() == "os" && g.Name() == "ErrDeadlineExceeded" {
		return true
	}
	_, known := ioErrors[g.Name()]
	known = known && g.Pkg.Pkg.Path() == "io"
	if init := g.Pkg.Func("init"); init != nil {
		for _, block := range init.Blocks {
			for _, ins := range block.Instrs {
				if store, ok := ins.(*ssa.Store); ok && store.Addr == g {
					if call, ok := store.Val.(*ssa.Call); ok {
						fn := call.Call.StaticCallee()
						known = fn != nil && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "errors" && fn.Name() == "New"
					}
				}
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
		return v.bytes(text)
	case "SliceData":
		base, _, _, _ := v.slice(x)
		return base
	case "Slice":
		return v.unsafeSlice(x, v.eval(args[1]))
	case "close":
		v.closeChannel(v.eval(x))
		return 0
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
				a := v.allocate(c*size, x.Type().Underlying().(*types.Slice).Elem())
				for i := range n * size {
					v.Store(a+i, v.Load(dst+i))
				}
				dst = a
			}
		}
		values := make([]int64, m*size)
		for i := range values {
			if text != "" {
				values[i] = int64(text[i])
			} else {
				values[i] = v.Load(src + int64(i))
			}
		}
		for i, item := range values {
			v.Store(dst+start*size+int64(i), item)
		}
		if name == "copy" {
			return m
		}
		if m == 0 {
			return v.eval(x)
		}
		return v.pack(dst, n+m, c)
	case "min", "max":
		y := v.eval(x)
		for _, a := range args[1:] {
			z := v.eval(a)
			if name == "min" && v.less(x.Type(), z, y) || name == "max" && v.less(x.Type(), y, z) {
				y = z
			}
		}
		return y
	case "ssa:wrapnilchk":
		// A pointer wrapper for a value method checks its receiver. The
		// other arguments name the type and method for the panic.
		p := v.eval(x)
		if p == 0 {
			typ := constant.StringVal(args[1].(*ssa.Const).Value)
			// Go prints type arguments as three dots.
			name, _, generic := strings.Cut(typ, "[")
			short := name[strings.LastIndexByte(name, '.')+1:]
			if generic {
				name, short = name+"[...]", short+"[...]"
			}
			panic(runtimeError(fmt.Sprintf("value method %s.%s called using nil *%s pointer", name, constant.StringVal(args[2].(*ssa.Const).Value), short)))
		}
		return p
	}
	panic(limitation("unsupported builtin " + name))
}

// lock reports whether the actor parked before acquiring the mutex.
func (v *Executor) lock(addr int64) bool {
	if addr == 0 {
		panic(nilDereference)
	}
	if addr >= stackBase {
		panic(limitation("internal error: expected shared mutex"))
	}
	if v.contract != 0 {
		return v.waitLock(addr, directiveLock)
	}
	// Parking records only a local intent. The guard and the resumed
	// acquisition read the mutex, so they conflict with a release.
	if v.probe {
		if v.Load(addr) != 0 {
			return true
		}
	} else if !v.setup {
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
	notNil(addr)
	if v.contract != 0 {
		return
	}
	if v.Load(addr) == 0 {
		panic("sync: unlock of unlocked mutex")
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
	if v.contract != 0 {
		return false
	}
	if !v.check {
		v.check, v.contract, v.contractDepth, v.keeps = true, v.size, len(v.t.frames), keeps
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
	if v.contract != 0 {
		if v.log != nil && holds {
			v.log.event.Causes = v.log.event.Causes[:v.log.contract]
		}
		v.check, v.contract = false, 0
	}
}

// skipSnapshot continues after snapshot n of the function without computing
// its value. Only contracts can read the variable, and they are left out too.
func (f *frame) skipSnapshot(n int64) {
	for pc, ins := range f.code {
		if c, ok := ins.(*ssa.Call); ok && f.ops[pc].call == "contract.snapshotEnd" && c.Call.Args[0].(*ssa.Const).Int64() == n {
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
	if v.probe {
		panic(limitation("unsupported scheduling point in Can: " + label))
	}
	if v.contract != 0 {
		panic("scheduling point in contract: " + label)
	}
	if v.setup || v.check {
		panic("scheduling point outside actor: " + label)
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
	if !v.check || v.contract != 0 && v.keeps {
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
	if !v.acted || v.setup || v.check || v.probe {
		return false
	}
	v.t.gate, v.t.variants = label, delivered
	return true
}

// split is the gap before the operation name when its table entry, use, asks
// for one. Calls, deferred calls and the fast opcodes all decide here.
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
// Adding to it decides whether a Wait passes.
func (v *Executor) split(use intrinsicUse, name string, addr, delta int64) bool {
	if !v.acted {
		return false
	}
	switch {
	case use&gapUnlock != 0:
		if name == "sync.RWMutex.RUnlock" {
			addr = -addr
		}
		if !v.tryLocks && (!v.holders || slices.Contains(v.heldBy(v.t), addr)) {
			return false
		}
	case use&gapCount != 0:
		if delta <= 0 && !v.syncState {
			return false
		}
	case use&gapBefore == 0:
		return false
	}
	if strings.HasPrefix(name, "contract.") {
		name = "contract"
	}
	return v.gap(name[strings.IndexByte(name, '.')+1:])
}

// condPark labels an actor parked in Cond.Wait on a Locker other than a
// *sync.Mutex.
const condPark = "Cond.Wait"

// boxedLock reports whether the Cond at addr has a Locker other than a
// *sync.Mutex, which Wait must call through the interface.
func (v *Executor) boxedLock(addr int64) bool {
	return addr != 0 && !v.check && !v.probe && kindOf(v.Load(addr)) == wordBox
}

// conditionCode maps sync.Cond methods to opcodes and returns slow for other
// calls.
func conditionCode(name string) opcode {
	switch name {
	case "sync.Cond.Wait":
		return wait
	case "sync.Cond.Signal":
		return signal
	case "sync.Cond.Broadcast":
		return broadcast
	}
	return slow
}

// condition executes a wait or notification and reports whether the actor
// suspended.
func (v *Executor) condition(kind opcode, addr int64) bool {
	if v.check {
		panic("condition operation in read-only check")
	}
	if addr == 0 {
		panic(nilDereference)
	}
	if v.tracking != nil {
		// Waiting and notifying both change the waiter set.
		v.tracking.Write |= resourceBit(addr)
	}
	if kind == wait {
		if v.probe {
			return true
		}
		mu := v.Load(addr)
		if mu == 0 {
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
		if v.park("reacquire", 1) {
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
	if kind == signal {
		if !v.probe && !v.setup && v.park("signal", 1) {
			v.t.signal = addr
			return true
		}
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
	// Visit waiters in the same actor order used by offer. A signal
	// selects one waiter by rank and a broadcast wakes them all.
	skip := v.variant
	for id := range v.actors {
		if v.actors[id].cond != addr {
			continue
		}
		if kind == signal && skip > 0 {
			skip--
			continue
		}
		if v.log != nil {
			v.log.wake(id)
		}
		v.wake(&v.actors[id], addr)
		if kind == signal {
			break
		}
	}
	return false
}

// waiting reports whether the actor is blocked until a notification. An
// actor that is still in the Unlock of its Locker is on the wait list too,
// but it can run, and what it waits for is up to Unlock.
func (t *thread) waiting() bool {
	if t.cond == 0 {
		return false
	}
	f := t.top()
	call := f.ops[f.pc].call
	return call == "sync.Cond.Wait" || call == "libmodel.condPark"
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
	if mu := v.Load(addr); mu > 0 && mu < v.size {
		t.mutex = mu
	}
}

// call keeps the caller at the call instruction until the result is ready. A
// condition wait releases the mutex once and reacquires it on resume.
func (v *Executor) call(i *ssa.Call) bool {
	c := &i.Call
	f := v.t.top()
	invisibly := true
	done := func(x int64) bool {
		if !invisibly {
			v.act()
		}
		f.regs[f.ops[f.pc].dst] = x
		f.pc++
		return false
	}
	if b, ok := c.Value.(*ssa.Builtin); ok {
		if b.Name() == "recover" {
			return done(v.recover())
		}
		if b.Name() != "close" {
			return done(v.builtin(b.Name(), c.Args))
		}
	}
	if c.IsInvoke() {
		switch c.Method.Name() {
		case "Error", "Unwrap", "Timeout", "Temporary":
			if x := v.eval(c.Value); v.builtinError(x) {
				return done(v.errorMethod(x, c.Method.Name()))
			}
		}
		if special(c.Value.Type()) == "context.Context" && kindOf(v.eval(c.Value)) == wordContext {
			if c.Method.Name() == "Value" {
				return done(v.contextValue(v.eval(c.Value), v.eval(c.Args[0])))
			}
			return done(v.contextMethod(v.eval(c.Value), c.Method.Name()))
		}
		fn, args := v.method(c)
		v.invoke(fn, args...)
		return false
	}
	name := f.ops[f.pc].call
	if name == "reject" {
		v.failure = fmt.Sprintf("%s: unexpected call to %s", v.t.site(), v.reject[c.StaticCallee()])
		v.violation = true
		return true
	}
	if name == "testing.common.Helper" {
		return done(0)
	}
	if assertion(name) {
		// Error and Errorf stop the actor like Fatal. The path ends at
		// the first failure either way, so later output would not show.
		v.failure = fmt.Sprintf("%s: %s", v.t.site(), v.assertionMessage(name, c.Args))
		v.violation = true
		return true
	}
	use := f.ops[f.pc].use
	invisibly = use&invisible != 0
	if v.check && use&registers != 0 {
		panic("registration in " + v.readOnly())
	}
	var buf [6]int64
	a := v.arguments(buf[:0], c.Args)
	var fn int64
	if name == "" {
		if fn = v.eval(c.Value); v.stopFunc(fn) {
			name = "context.stop"
			use = intrinsics[name]
		}
	}
	if v.acted && use&(gapBefore|gapUnlock|gapCount) != 0 {
		var addr, delta int64
		if len(a) > 0 {
			addr = a[0]
		}
		if name == "sync.WaitGroup.Add" {
			delta = a[1]
		}
		if v.split(use, name, addr, delta) {
			return true
		}
	}
	switch name {
	case "close":
		v.closeChannel(a[0])
		return done(0)
	case "context.cancel":
		var cause int64
		if len(a) > 0 {
			cause = a[0]
		}
		v.cancel(v.eval(c.Value), cause)
		return done(0)
	case "context.stop":
		return done(v.stopContext(fn))
	case "contract.begin":
		return done(boolWord(v.beginContract(a[0] != 0)))
	case "contract.end", "contract.snapshotEnd":
		if v.log != nil && v.contract != 0 {
			v.log.saveOld(v.t)
		}
		v.endContract(true)
		return done(0)
	case "contract.snapshotBegin":
		if !v.beginContract(true) {
			f.skipSnapshot(a[0])
			return false
		}
		return done(0)
	case "contract.check":
		v.endContract(a[0] != 0)
		if a[0] != 0 {
			return done(0)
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
		return true
	case "contract.unwinding":
		// The deferred check runs in its own frame below the function
		// that carries the contract.
		n := len(v.t.frames)
		u := v.t.frames[n-2].unwind
		return done(boolWord(u.panics() || u == exiting))
	case "contract.Held", "contract.RHeld":
		v.act()
		if v.check && v.contract == 0 {
			// The invariant can get here through the contract of a helper.
			panic("an invariant has no current actor to ask " + strings.TrimPrefix(name, "contract.") + " about")
		}
		if name == "contract.RHeld" {
			return done(boolWord(slices.Contains(v.ownLocks(), -notNil(a[0]))))
		}
		return done(boolWord(slices.Contains(v.ownLocks(), notNil(a[0]))))
	case "contract.MutexLocked":
		v.act()
		return done(boolWord(v.Load(a[0]) != 0))
	case "contract.RWMutexLocked":
		v.act()
		return done(boolWord(v.Load(a[0]) < 0))
	case "contract.Readers":
		v.act()
		return done(max(v.Load(a[0]), 0))
	case "contract.Count":
		v.act()
		return done(v.Load(a[0]))
	case "contract.Done":
		v.act()
		return done(boolWord(v.Load(a[0]) == 2))
	case "contract.Waiters":
		v.act()
		cond := notNil(a[0])
		var n int64
		for i := range v.actors {
			if v.actors[i].cond == cond {
				n++
			}
		}
		return done(n)
	}
	if strings.HasPrefix(name, "bits.") {
		return done(v.bits(name, a))
	}
	if f := stringFunctions[name]; f != nil {
		var args [4]int64
		copy(args[:], a)
		return done(f(v, args))
	}
	if strings.HasPrefix(name, "atomic.") {
		x, parked := v.atomic(name, a)
		if parked {
			return true
		}
		return done(x)
	}
	if strings.HasPrefix(name, "context.") && len(a) > 0 && special(c.Args[0].Type()) == "context.Context" && kindOf(a[0]) == wordBox {
		panic(limitation("custom context parent is unsupported"))
	}
	if name == "sync.Pool.Get" || name == "sync.Pool.Put" {
		if v.check {
			panic("pool operation in " + v.readOnly())
		}
		if v.reusePools && !v.setup && !v.probe && v.park(name, 1) {
			return true
		}
	}
	switch name {
	case "sync.Pool.Put":
		if v.reusePools && a[1] != 0 {
			v.Store(a[0], a[1])
		}
		return done(0)
	case "sync.Pool.Get":
		if x := v.Load(a[0]); x != 0 {
			v.Store(a[0], 0)
			return done(x)
		}
		if f := v.pools[c.Args[0].(*ssa.Global)]; f != nil {
			v.invoke(v.pack(v.function(f).id))
			return false
		}
		return done(0)
	case "strconv.Itoa":
		return done(v.str(strconv.Itoa(int(a[0]))))
	case "strconv.FormatBool":
		return done(v.str(strconv.FormatBool(a[0] != 0)))
	case "":
		v.invoke(fn, a...)
		return false
	case "trace.IsEnabled", "trace.End":
		return done(0)
	case "trace.NewTask":
		return done(v.pack(a[0], v.allocate(1, types.Typ[types.Byte])))
	case "syscall.Errno.Error":
		return done(v.str(syscall.Errno(a[0]).Error()))
	case "errors.As":
		if a[0] == 0 {
			return done(0)
		}
		dst, t := v.asTarget(a[1])
		if v.customError(a[0]) {
			v.invoke(v.pack(v.function(v.errorModels[name]).id), a[0], a[1])
			return false
		}
		return done(boolWord(v.as(a[0], dst, t)))
	case "slices.Grow":
		base, n, capacity, size := v.slice(c.Args[0])
		if a[1] < 0 {
			panic(libraryPanic("cannot be negative"))
		}
		if a[1] > maxWords/size-n {
			panic(limitation("slices.Grow exceeds model allocation limit"))
		}
		if n+a[1] <= capacity {
			return done(a[0])
		}
		grown := max(n+a[1], min(2*capacity, maxWords/size))
		addr := v.allocate(grown*size, c.Args[0].Type().Underlying().(*types.Slice).Elem())
		for j := range capacity * size {
			v.Store(addr+j, v.Load(base+j))
		}
		return done(v.pack(addr, n, grown))
	case "slices.Contains":
		base, n, _, _ := v.slice(c.Args[0])
		for j := range n {
			if v.Load(base+j) == a[1] {
				return done(1)
			}
		}
		return done(0)
	case "errors.New":
		return done(v.newError(a[0], false, nil))
	case "errors.Is":
		if v.customError(a[0]) {
			v.invoke(v.pack(v.function(v.errorModels[name]).id), a[0], a[1])
			return false
		}
		return done(boolWord(v.errorIs(a[0], a[1])))
	case "libmodel.errorChildren":
		return done(v.errorChildren(a[0]))
	case "libmodel.sameError":
		return done(boolWord(v.sameError(a[0], a[1])))
	case "libmodel.hash":
		v.hash(a[0])
	case "libmodel.assignError":
		dst, t := v.asTarget(a[1])
		return done(boolWord(v.assignError(a[0], dst, t)))
	case "errors.Unwrap":
		if kindOf(a[0]) == wordBox && v.customError(a[0]) {
			v.invoke(v.pack(v.function(v.errorModels[name]).id), a[0])
			return false
		}
		if kindOf(a[0]) == wordError && v.Load(errorTag-a[0]+1) == 1 {
			return done(v.Load(errorTag - a[0] + 2))
		}
		return done(0)
	case "errors.Join":
		return done(v.joinErrors(c.Args))
	case "fmt.Errorf", "fmt.Sprintf":
		verbs, _ := operandVerbs(v.text[a[0]])
		if v.customOperands(c.Args[1], verbs) {
			v.invoke(v.pack(v.function(v.errorModels[name]).id), a[0], a[1])
			return false
		}
		if name == "fmt.Errorf" {
			return done(v.errorf(a[0], c.Args[1], c.Args[1]))
		}
		text, _ := v.sprintf(v.text[a[0]], c.Args[1], false)
		return done(v.str(text))
	case "libmodel.errorf":
		return done(v.errorf(a[0], c.Args[1], c.Args[2]))
	case "fmt.Sprint":
		return done(v.str(fmt.Sprint(v.formatArgs(c.Args[0])...)))
	case "fmt.Sprintln":
		if v.customOperands(c.Args[0], nil) {
			v.invoke(v.pack(v.function(v.errorModels[name]).id), a[0])
			return false
		}
		return done(v.str(fmt.Sprintln(v.formatArgs(c.Args[0])...)))
	case "context.Background":
		return done(backgroundContext)
	case "context.TODO":
		return done(todoContext)
	case "context.WithValue":
		return done(v.withValue(a[0], a[1], a[2]))
	case "context.WithoutCancel":
		return done(v.wrapContext(a[0], 0, 0))
	case "context.AfterFunc":
		return done(v.afterContext(a[0], a[1]))
	case "context.Cause":
		return done(v.contextMethod(a[0], "Cause"))
	case "context.WithCancel", "context.WithCancelCause":
		return done(v.newContext(a[0], 0, 0))
	case "context.WithTimeoutCause":
		return done(v.newContext(a[0], timeAt(v.deadline(a[1])), a[2]))
	case "context.WithDeadlineCause":
		return done(v.newContext(a[0], contextDeadline(a[1]), a[2]))
	case "context.WithTimeout":
		return done(v.newContext(a[0], timeAt(v.deadline(a[1])), 0))
	case "context.WithDeadline":
		return done(v.newContext(a[0], contextDeadline(a[1]), 0))
	case "time.Time.Before":
		return done(boolWord(a[0] < a[1]))
	case "time.Time.After":
		return done(boolWord(a[0] > a[1]))
	case "time.Time.Equal":
		return done(boolWord(a[0] == a[1]))
	case "time.Time.Compare":
		return done(int64(cmp.Compare(a[0], a[1])))
	case "time.Time.Sub":
		return done(subTime(a[0], a[1]))
	case "time.Duration.Nanoseconds":
		return done(a[0])
	case "time.Duration.Microseconds":
		return done(a[0] / 1e3)
	case "time.Duration.Milliseconds":
		return done(a[0] / 1e6)
	case "time.Time.Add":
		return done(addTime(a[0], a[1]))
	case "schedtest.Scratch":
		v.scratchSlice(c.Args[1])
	case "schedtest.InferLanes":
		v.inferLanes(int(a[1]), int(a[2]))
	case "schedtest.Lanes":
		v.lanes(c.Args)
	case "schedtest.Scenario.Go", "schedtest.Scenario.Group":
		if !v.setup {
			panic("register actors during setup")
		}
		count := int64(1)
		if len(a) == 4 {
			count = a[2]
		}
		if count <= 0 || count > 1024 {
			panic("invalid group size")
		}
		if count > 1 {
			v.groups = append(v.groups, group{len(v.actors), len(v.actors) + int(count)})
		}
		label := a[1]
		fn := a[len(a)-1]
		if name == "schedtest.Scenario.Go" && v.text[label] == "" {
			label = v.str(fmt.Sprintf("actor%d", len(v.actors)-len(v.setupChildren)))
		}
		if fn == 0 {
			panic("nil actor")
		}
		for index := range count {
			entry := v.text[label]
			if name == "schedtest.Scenario.Group" {
				entry = fmt.Sprintf("%s[%d]", entry, index)
			}
			v.entryLabels = append(v.entryLabels, entry)
			child := Executor{image: v.image, t: &thread{gate: v.text[label], variants: 1}}
			child.invoke(fn, int64(len(v.actors)+1))
			v.actors = append(v.actors, *child.t)
		}
	case "schedtest.History.Begin", "schedtest.History.End":
		return done(v.operation(a))
	case "schedtest.Scenario.Waiters":
		if a[1] == 0 {
			panic("nil condition variable")
		}
		var n int64
		for i := range v.actors {
			if v.actors[i].cond == a[1] {
				n++
			}
		}
		return done(n)
	case "schedtest.Scenario.Can":
		if v.setup || v.probe || a[1] == 0 {
			panic("invalid Can probe")
		}
		return done(boolWord(v.image.can(a[1])))
	case "schedtest.Transition":
		if !v.setup || a[1] == 0 || a[2] == 0 {
			panic("register a transition check during setup")
		}
		pos := v.t.top().position()
		v.transitions = append(v.transitions, transitionCheck{a[1], a[2], fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)})
	case "schedtest.Scenario.Predicate", "schedtest.Scenario.Cover":
		label := v.text[a[1]]
		if !v.setup || label == "" || a[2] == 0 {
			panic("register a named predicate during setup")
		}
		if v.predicates == nil {
			v.predicates = make(map[string]int64)
		}
		if _, ok := v.predicates[label]; ok {
			panic("duplicate predicate " + label)
		}
		v.predicates[label] = a[2]
		if name == "schedtest.Scenario.Cover" {
			v.goals = append(v.goals, label)
		}
	case "schedtest.Scenario.LeadsTo":
		if !v.setup || a[2] == 0 || a[3] == 0 {
			panic("register response conditions during setup")
		}
		v.responses = append(v.responses, responseCheck{v.text[a[1]], a[2], a[3]})
	case "schedtest.Scenario.Eventually":
		if !v.setup || v.eventually != 0 || a[1] == 0 {
			panic("register one eventual condition during setup")
		}
		v.eventually = a[1]
	case "schedtest.Scenario.Invariant":
		if !v.setup || a[1] == 0 {
			panic("register invariants during setup")
		}
		v.checks = append(v.checks, a[1])
		pos := v.t.top().position()
		v.checkSites = append(v.checkSites, fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line))
	case "schedtest.Actor.Index":
		return done(a[0] - 1)
	case "schedtest.Actor.Step", "schedtest.Actor.Choose", "schedtest.Actor.ChooseNamed":
		n := 1
		if len(a) == 3 {
			n = int(a[2])
			if name == "schedtest.Actor.ChooseNamed" {
				_, count, _, _ := v.slice(c.Args[2])
				n = int(count)
			}
		}
		if n < 1 {
			panic("invalid choice count")
		}
		if v.park(v.text[a[1]], n) {
			return true
		}
		v.acted = false
		if len(a) == 3 {
			return done(v.variant)
		}
		return done(1)
	case "runtime.Gosched":
		if !v.setup && v.park("yield", 1) {
			return true
		}
		v.acted = false
		return done(0)
	case "runtime.Goexit":
		if v.setup || v.check || v.probe {
			panic("runtime.Goexit outside an actor")
		}
		// The run loop runs the deferred calls of every frame, and the
		// actor ends once the last one returns.
		f.unwind = exiting
		return false
	case "libmodel.yield":
		// A sync replacement steps like an atomic operation, so it runs
		// without yielding in setup and checks.
		if !v.setup && !v.check && !v.probe && v.park(v.text[a[0]], 1) {
			return true
		}
		return done(0)
	case "time.Sleep":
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
	case "sync.WaitGroup.Go":
		v.add(a[0], 1)
		if a[1] == 0 {
			v.goBuiltin(a[0])
		} else {
			v.spawn(a[1], nil, a[0])
		}
		done(0)
		if !v.setup {
			v.t.gate, v.t.variants = "spawn", delivered
			return true
		}
		return false
	case "sync.WaitGroup.Add":
		v.add(a[0], a[1])
	case "sync.WaitGroup.Done":
		v.release(name, a[0])
	case "sync.RWMutex.Unlock", "sync.RWMutex.RUnlock":
		v.release(name, a[0])
		invisibly = true // see drop
	case "sync.WaitGroup.Wait":
		if v.guard(a[0], "WaitGroup.Wait", groupWait) {
			return true
		}
	case "sync.RWMutex.Lock":
		if notNil(a[0]); v.contract != 0 {
			return v.waitLock(a[0], directiveLock) || done(0)
		}
		if v.guard(a[0], "RWMutex.Lock", writeLock) {
			return true
		}
		v.Store(a[0], -1)
		v.hold(a[0])
	case "sync.RWMutex.RLock":
		if notNil(a[0]); v.contract != 0 {
			return v.waitLock(a[0], directiveRLock) || done(0)
		}
		if v.guard(a[0], "RWMutex.RLock", readLock) {
			return true
		}
		v.Store(a[0], v.Load(a[0])+1)
		v.hold(-a[0])
	case "sync.Once.Do":
		if v.contract != 0 && v.Load(a[0]) == 2 {
			return done(0)
		}
		if v.guard(a[0], "Once.Do", onceDo) {
			return true
		}
		if v.Load(a[0]) == 0 {
			if a[1] == 0 {
				// Do counts the call of a nil function as done.
				v.act()
				v.Store(a[0], 2)
				panic(nilDereference)
			}
			v.Store(a[0], 1)
			v.invoke(a[1])
			return false
		}
	case "sync.RWMutex.TryLock", "sync.RWMutex.TryRLock":
		if !v.setup && !v.probe && v.contract == 0 && v.park("try lock", 1) {
			return true
		}
		return done(boolWord(v.tryRWMutex(a[0], name == "sync.RWMutex.TryLock")))
	case "sync.Mutex.TryLock":
		if !v.setup && !v.probe && v.contract == 0 && v.park("try lock", 1) {
			return true
		}
		if v.Load(a[0]) != 0 {
			return done(0)
		}
		if v.contract != 0 {
			return done(1)
		}
		v.Store(a[0], 1)
		v.note("lock", a[0])
		v.holdTried(a[0])
		return done(1)
	case "sync.Mutex.Lock":
		if v.lock(a[0]) {
			return true
		}
	case "sync.Mutex.Unlock":
		v.unlock(a[0])
		invisibly = true // see drop
	case "sync.NewCond":
		cond := v.allocate(1, i.Type().Underlying().(*types.Pointer).Elem())
		v.Store(cond, a[0])
		return done(cond)
	case "sync.Cond.Wait", "sync.Cond.Signal", "sync.Cond.Broadcast":
		if name == "sync.Cond.Wait" && v.boxedLock(a[0]) {
			// Go runs Wait through the Locker. The call returns when
			// condWait does. A Wait that began with a *sync.Mutex locks
			// the Locker that L holds after the wakeup.
			wait := v.condWait
			if v.resuming {
				v.park("reacquire", 1)
				wait = wait.Pkg.Func("condLock")
			}
			v.invoke(v.pack(v.function(wait).id), a[0])
			return false
		}
		if v.condition(conditionCode(name), a[0]) {
			return true
		}
	case "libmodel.condJoin":
		if v.check {
			panic("condition operation in read-only check")
		}
		if v.probe {
			return true
		}
		if v.tracking != nil {
			v.tracking.Write |= resourceBit(a[0])
		}
		v.mustNotWait()
		v.note("wait", a[0])
		v.t.cond = a[0]
	case "libmodel.condPark":
		// A notification clears cond before the actor resumes here.
		if (v.t.cond != 0 || v.resuming) && v.park(condPark, 1) {
			return true
		}
	default:
		if strings.HasPrefix(name, "time.") {
			return done(v.clock(name, a))
		}
		panic(limitation("unsupported call " + name))
	}
	return done(0)
}
