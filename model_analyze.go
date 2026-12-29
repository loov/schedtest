package schedtest

import (
	"cmp"
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/types/typeutil"
)

// analysis records the functions, globals and call targets reachable from a
// scenario.
type analysis struct {
	compiledBlocks        *compiledBlocks
	depthLimit, stepLimit int
	heapLimit             int64
	preinitialized        map[ssa.Instruction]bool
	unusedClosures        map[*ssa.MakeClosure]bool

	root         *types.Package
	overlay      map[string][]string
	pools        map[*ssa.Global]*ssa.Function
	reusePools   bool
	resliced     [types.UnsafePointer + 1]bool
	globalFuncs  map[*ssa.Global]*ssa.Function
	globals      []initializer
	pkgInit      *ssa.Function
	fixedErrors  map[*ssa.Global]bool          // error variables checked by reassigned
	errorValues  map[*ssa.Global]sentinelValue // what the declaration of each error variable tells
	scopes       *scopes
	functions    []*ssa.Function
	usesSentinel bool // analysis consulted a configured error identity
	probes       bool
	waiters      bool
	sharedMemory bool
	uncached     bool
	contexts     bool
	box          map[*ssa.MakeInterface]int64
	boxStorage   map[*ssa.MakeInterface]boxStorage // only for atomic.Value.CompareAndSwap
	locker       int64                             // table of *sync.Mutex for Locker words, see lockerBox
	condWait     *ssa.Function                     // Cond.Wait for a Locker other than *sync.Mutex
	// errorModels holds the libmodel copies of errors and fmt operations
	// that may need to call methods of the program.
	errorModels map[string]*ssa.Function
	// cancelClosures holds the libmodel closures that wrap a cancel
	// function converted to a plain function type, by special type name.
	cancelClosures map[string]*ssa.Function
	contextTypes   [len(contextNames)]types.Type
	tables         []dispatch
	tableIDs       typeutil.Map // types.Type → index in tables + 1
	hasBacking     bool
	guarded        bool
	input          reflect.Value
	historyTypes   []reflect.Type
	invariant      *ssa.Function
	timed          bool
	dispatchTimers bool // Stop or Reset can observe a pending AfterFunc callback
	spawns         bool
	children       int
	controls       []*ssa.Call // direct calls that reject or yield, before replacement
	yields         map[*ssa.Function]bool
	reject         map[*ssa.Function]string
	replacements   map[*ssa.Function]*ssa.Function
	recovers       bool // recover or Goexit can stop a panic
	unwinds        bool // a deferred call may block or replace a panic even without recover
	tryWriter      bool // TryLock can observe the internal writer mutex
	tryLocks       bool // TryLock, TryRLock or a contract can see a held lock
	syncState      bool // a contract reads a WaitGroup, Once or Cond
	holders        bool // a contract or lock order needs to know who holds a lock, see thread.held. initialize sets it for a directive that locks
	// typeInvariants maps a type with //schedtest:invariant directives to
	// the method that checks them.
	typeInvariants  map[types.Type]*ssa.Function
	lockOrder       lockOrder // declared with //schedtest:lockorder
	assertionPanic  int64     // dispatch table of *runtime.TypeAssertionError
	panicNil        int64     // dispatch table of *runtime.PanicNilError
	boundsError     int64
	plainError      int64
	unhashableError int64
	runtimeError    int64 // dispatch table of libmodel.RuntimeError when unwinding
	panicString     int64 // dispatch table of string when unwinding
}

// A configuration key names the setup package by name and other
// packages by import path. They can coincide, as with a local package
// called strings that also uses the standard library's strings.
type configUses map[string]*types.Package

func (used configUses) bind(key string, pkg *types.Package) string {
	if prev := used[key]; prev != nil && prev != pkg {
		return fmt.Sprintf("ambiguous configuration key %q for packages %q and %q", key, prev.Path(), pkg.Path())
	}
	used[key] = pkg
	return ""
}

func (cfg ModelConfig) validateLimits() error {
	if cfg.Goroutines < 0 || cfg.Goroutines > 1024 {
		return fmt.Errorf("model: Goroutines must be between 0 and 1024, got %d", cfg.Goroutines)
	}
	if cfg.MaxCallDepth < 0 || cfg.MaxInstructions < 0 || cfg.MaxHeapWords < 0 || cfg.MaxHeapWords > 1<<27 {
		return fmt.Errorf("model: limits must be nonnegative and MaxHeapWords cannot exceed %d", 1<<27)
	}
	return nil
}

// Runtime policy belongs to one machine, including when its graph was
// first bound by a different invocation with a different budget.
func (a *analysis) configure(cfg ModelConfig) {
	a.depthLimit = cmp.Or(cfg.MaxCallDepth, maxCallDepth)
	a.stepLimit = cmp.Or(cfg.MaxInstructions, instructionLimit)
	a.heapLimit = cmp.Or(cfg.MaxHeapWords, int64(maxWords))
	a.reusePools = cfg.ReusePools
	if a.spawns {
		a.children = cmp.Or(cfg.Goroutines, 8)
	}
}

func analyze(root *ssa.Function, cfg ModelConfig) (analysis, error) {
	if err := cfg.validateLimits(); err != nil {
		return analysis{}, err
	}
	a, err := analyzeSource(root, cfg)
	if err == nil {
		a.configure(cfg)
	}
	return a, err
}

// analyzeSource follows function operands as well as direct calls to
// find actors, invariants, timer callbacks and bound methods.
func analyzeSource(root *ssa.Function, cfg ModelConfig) (analysis, error) {
	// Direct and interface calls share the set of used keys. A replacement
	// reached only by interface dispatch cannot satisfy another directive.
	for key := range cfg.Replace {
		if slices.Contains(cfg.Reject, key) || slices.Contains(cfg.Yield, key) {
			return analysis{}, fmt.Errorf("model: cannot reject or yield a replaced function: %s", key)
		}
	}
	a := analysis{sharedMemory: cfg.SharedMemory, guarded: cfg.SharedMemory, uncached: len(cfg.Overlay) != 0 || cfg.SharedMemory, box: map[*ssa.MakeInterface]int64{}, replacements: map[*ssa.Function]*ssa.Function{}}
	a.root = root.Pkg.Pkg
	var fresh map[*ssa.Global]bool
	if cfg.FreshGlobals {
		a.pkgInit = root.Pkg.Func("init")
		a.uncached = true
		fresh = make(map[*ssa.Global]bool)
	}
	a.pools = map[*ssa.Global]*ssa.Function{}
	a.reject = map[*ssa.Function]string{}
	a.yields = map[*ssa.Function]bool{}
	seen := map[*ssa.Function]bool{}
	used, globals := configUses{}, configUses{}
	replace := func(target *ssa.Function) (*ssa.Function, string) {
		if target.Pkg == nil || len(cfg.Replace) == 0 {
			return target, ""
		}
		key, sig := boundary(root.Pkg.Pkg, target)
		name, ok := cfg.Replace[key]
		if !ok {
			return target, ""
		}
		if issue := used.bind(key, target.Pkg.Pkg); issue != "" {
			return nil, issue
		}
		impl := root.Pkg.Func(name)
		if impl == nil || !types.Identical(impl.Signature, sig) {
			return nil, fmt.Sprintf("replacement %s for %s must have signature %s", name, key, sig)
		}
		a.replacements[target] = impl
		return impl, ""
	}
	var issues []string
	generic := map[types.Type]bool{}
	hasTypeParam := func(t types.Type) bool {
		found, ok := generic[t]
		if !ok {
			found = mentionsTypeParam(t)
			generic[t] = found
		}
		return found
	}
	var pointer types.Type
	var callbacks, timerControl, valueCAS bool
	var visit func(*ssa.Function, []string)
	loadErrorModel := func(name string, path []string) {
		if a.errorModels[name] == nil {
			if a.errorModels == nil {
				a.errorModels = map[string]*ssa.Function{}
			}
			fn := root.Prog.ImportedPackage(libModelPath).Func(name[strings.IndexByte(name, '.')+1:])
			a.errorModels[name] = fn
			visit(fn, path)
		}
	}
	visit = func(fn *ssa.Function, path []string) {
		if seen[fn] {
			return
		}
		seen[fn] = true
		buildPackage(fn)
		a.functions = append(a.functions, fn)
		path = append(path, fn.RelString(root.Pkg.Pkg))
		live := reachable(fn)
		var operands []*ssa.Value
		for _, block := range fn.Blocks {
			if !live[block] {
				continue
			}
			for _, ins := range block.Instrs {
				if _, ok := ins.(*ssa.DebugRef); ok || a.importInit(fn, ins) {
					continue
				}
				report := func(msg string) {
					pos := fn.Prog.Fset.Position(ins.Pos())
					if !pos.IsValid() {
						pos = fn.Prog.Fset.Position(fn.Pos())
					}
					issues = append(issues, fmt.Sprintf("%s:%d: %s\n    %s", filepath.Base(pos.Filename), pos.Line, msg, strings.Join(path, " → ")))
				}
				var static *ssa.Function
				var operation *intrinsic
				if call, ok := ins.(ssa.CallInstruction); ok {
					_, spawn := ins.(*ssa.Go)
					static = call.Common().StaticCallee()
					operation = intrinsicOf(static)
					name := operation.String()
					if b, ok := call.Common().Value.(*ssa.Builtin); ok && b.Name() == "recover" || name == "runtime.Goexit" {
						a.recovers = true
					}
					_, deferred := ins.(*ssa.Defer)
					a.unwinds = a.unwinds || deferred || a.recovers
					switch name {
					case "schedtest.Transition":
						result := static.Signature.Params().At(1).Type().Underlying().(*types.Signature).Results().At(0).Type()
						if !transitionValue(result, map[types.Type]bool{}) {
							report("Transition must observe self-contained values without references")
						}
					case "errors.Join":
						if _, ok := cfg.Replace["syscall.Errno.Error"]; ok {
							loadErrorModel("errors.JoinText", path)
						}
					case "errors.Is", "errors.As", "errors.Unwrap", "fmt.Errorf", "fmt.Sprintf", "fmt.Sprint", "fmt.Sprintln":
						loadErrorModel(name, path)
					}
					if spawn || name == "sync.WaitGroup.Go" || name == "context.AfterFunc" {
						a.guarded = true
						a.spawns = true
					}
				}
				if _, ok := ins.(*ssa.Range); ok {
					a.hasBacking = true
				}
				if _, ok := ins.(*ssa.MakeChan); ok || channelOp(ins) {
					a.hasBacking = true
					a.guarded = true
				}
				if m, ok := ins.(*ssa.MakeMap); ok {
					a.hasBacking = true
					if !validMapKey(m.Type().Underlying().(*types.Map).Key()) {
						report("map keys must fit the model allocation limit and be pointers, channels, interfaces, booleans, numbers, strings or structs and arrays of booleans, integers and strings")
					}
				}
				if box, ok := ins.(*ssa.MakeInterface); ok && !mutexLocker(box) && (types.NewMethodSet(box.Type()).Len() > 0 || dynamicBox(box)) {
					a.hasBacking = true
					a.box[box] = a.table(box.X.Type())
				}
				if x, ok := ins.(ssa.Value); ok {
					switch special(x.Type()) {
					case "context.Context":
						a.initContextTypes(x.Type())
					case "sync.Locker":
						if a.locker == 0 {
							mutex := types.Unalias(x.Type()).(*types.Named).Obj().Pkg().Scope().Lookup("Mutex").Type()
							a.hasBacking = true
							a.locker = a.table(types.NewPointer(mutex))
						}
						// Even a *sync.Mutex needs a box when it is nil.
						if a.condWait == nil {
							a.condWait = root.Prog.ImportedPackage(libModelPath).Func("condWait")
							visit(a.condWait, path)
						}
					}
				}
				if sub, ok := ins.(*ssa.Slice); ok {
					a.noteReslice(sub)
				}
				if conv, ok := ins.(*ssa.ChangeType); ok && cancelFunc(conv.X.Type()) && !cancelFunc(conv.Type()) {
					kind := special(conv.X.Type())
					if a.cancelClosures[kind] == nil {
						if a.cancelClosures == nil {
							a.cancelClosures = map[string]*ssa.Function{}
						}
						name := "cancelClosure"
						if kind == "context.CancelCauseFunc" {
							name = "causeClosure"
						}
						outer := root.Prog.ImportedPackage(libModelPath).Func(name)
						buildPackage(outer)
						a.cancelClosures[kind] = outer.AnonFuncs[0]
						visit(outer.AnonFuncs[0], path)
					}
				}
				if call, ok := ins.(*ssa.Call); ok {
					if b, ok := call.Call.Value.(*ssa.Builtin); ok && (b.Name() == "Slice" || b.Name() == "SliceData" || b.Name() == "StringData") {
						a.hasBacking = true
						for i := range a.resliced {
							a.resliced[i] = true
						}
					}
					if operation.is("slices.Grow") {
						for i := range a.resliced {
							a.resliced[i] = true
						}
					}
				}
				if conv, ok := ins.(*ssa.Convert); ok {
					if textSliceConversion(conv) {
						a.hasBacking = true
					}
					if t := pointerCast(conv); t != nil {
						if pointer != nil && !types.Identical(pointer, t) {
							report("unsafe.Pointer conversions require a single pointer type")
						}
						pointer = t
						for i := range a.resliced {
							a.resliced[i] = true
						}
					}
				}
				operands = ins.Operands(operands[:0])
				if t := findType(ins, operands, hasTypeParam); t != nil {
					report("unsupported type " + t.String() + ", which has type parameters without type arguments")
					continue
				}
				if reason := unsupported(ins); reason != "" {
					report(reason)
				}
				for _, op := range operands {
					if op == nil {
						continue
					}
					target, _ := (*op).(*ssa.Function)
					if global, ok := (*op).(*ssa.Global); ok {
						key := configName(a.root, global.Pkg.Pkg, global.Name())
						factory, pool := cfg.Pools[key]
						pool = pool && special(global.Type().(*types.Pointer).Elem()) == "sync.Pool"
						if pool || slices.Contains(cfg.Sentinels, key) && types.Identical(global.Type().(*types.Pointer).Elem(), errorType) {
							if issue := globals.bind(key, global.Pkg.Pkg); issue != "" {
								report(issue)
								continue
							}
						}
						if pool {
							if _, registered := a.pools[global]; !registered {
								var f *ssa.Function
								if factory != "" {
									f = root.Pkg.Func(factory)
									if f == nil || f.TypeParams().Len() != 0 || f.Signature.Params().Len() != 0 || f.Signature.Results().Len() != 1 || !types.Identical(f.Signature.Results().At(0).Type(), types.Universe.Lookup("any").Type()) {
										report("pool factory must be func() any: " + factory)
										continue
									}
								}
								a.pools[global] = f
								a.globals = append(a.globals, initializer{global: global})
								if f != nil {
									visit(f, path)
								}
							}
							if c, ok := ins.(*ssa.Call); !ok || len(c.Call.Args) == 0 || c.Call.Args[0] != global || !operation.has(needsPool) {
								report("unsupported pool alias " + global.String())
							}
							continue
						}
						if reason := preset(global); reason != "" {
							report("unsupported global " + global.String() + ", " + reason)
							continue
						}
						if fresh != nil && global.Pkg == root.Pkg {
							if !fresh[global] {
								fresh[global] = true
								a.globals = append(a.globals, initializer{global: global, mutable: true})
							}
							continue
						}
						load, ok := ins.(*ssa.UnOp)
						if (!ok || load.Op != token.MUL) && !a.replacedReceiver(ins, global, cfg) || !a.global(global, cfg) {
							if known, writer := a.mutable(global); !known {
								hint := ""
								if writer != nil {
									hint = " (" + writer.RelString(root.Pkg.Pkg) + " can change it before the scenario starts)"
								}
								if ok && load.Op == token.MUL && types.Identical(global.Type().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
									hint += fmt.Sprintf(" (if only its identity matters, list %q in ModelConfig.Sentinels)", configName(root.Pkg.Pkg, global.Pkg.Pkg, global.Name()))
								}
								report("unsupported mutable global " + global.String() + hint)
							}
							continue
						}
						// A function loaded from a global needs the same
						// replacement and call checks as a function operand.
						target = a.globalFuncs[global]
					}
					if target == nil {
						continue
					}
					if closure, ok := ins.(*ssa.MakeClosure); ok && closure.Fn == target && unusedCallback(closure, root.Pkg, cfg) {
						if a.unusedClosures == nil {
							a.unusedClosures = make(map[*ssa.MakeClosure]bool)
						}
						a.unusedClosures[closure] = true
						continue
					}
					if target.Pkg != nil && (len(cfg.Yield) > 0 || len(cfg.Reject) > 0) {
						key, sig := boundary(root.Pkg.Pkg, target)
						reject, yield := slices.Contains(cfg.Reject, key), slices.Contains(cfg.Yield, key)
						if reject || yield {
							call, ok := ins.(*ssa.Call)
							direct := ok && call.Call.StaticCallee() == target
							switch {
							case reject && (!direct || yield):
								report("reject requires a direct call without a replacement: " + key)
							case reject:
								a.reject[target] = key
								a.controls = append(a.controls, call)
							case !direct || sig.Results().Len() != 0:
								report("yield requires a direct call with no results: " + key)
							default:
								a.yields[target] = true
								a.controls = append(a.controls, call)
							}
							if issue := used.bind(key, target.Pkg.Pkg); issue != "" {
								report(issue)
							}
							continue
						}
					}
					target, issue := replace(target)
					if issue != "" {
						report(issue)
						continue
					}
					if impl := libModel(target); impl != nil {
						a.replacements[target] = impl
						target = impl
					}
					op := operation
					if target != static {
						op = intrinsicOf(target)
					}
					if op == nil {
						buildPackage(target)
						if len(target.Blocks) == 0 {
							report("unsupported external call " + target.String())
							continue
						}
						visit(target, path)
						continue
					}
					// The model dispatches intrinsics by the static
					// callee, so a function value would reach no handler.
					if call, ok := ins.(ssa.CallInstruction); !ok || call.Common().StaticCallee() != target {
						report("unsupported function value " + op.name)
						continue
					}
					if call, ok := ins.(*ssa.Call); ok && op.is("runtime.Gosched") {
						a.controls = append(a.controls, call)
					}
					if _, ok := ins.(*ssa.Go); ok && !op.has(spawnable) {
						report("unsupported go call " + op.name + " (use a closure)")
					}
					if _, ok := ins.(*ssa.Defer); ok && !op.has(deferrable) {
						report("unsupported deferred call " + op.name)
					}
					use := op.use
					if use&needsPool != 0 {
						c, ok := ins.(*ssa.Call)
						if !ok || len(c.Call.Args) == 0 {
							report("pool requires a direct call")
						} else if g, ok := c.Call.Args[0].(*ssa.Global); !ok || cfg.Pools == nil {
							report("pool requires ModelConfig.Pools")
						} else if name := configName(root.Pkg.Pkg, g.Pkg.Pkg, g.Name()); !configured(cfg.Pools, name) {
							report("unconfigured pool " + name)
						}
					}
					a.hasBacking = a.hasBacking || use&needsBacking != 0
					a.guarded = a.guarded || use&needsGuard != 0
					valueCAS = valueCAS || op.is("atomic.CompareAndSwapValue")
					a.tryWriter = a.tryWriter || op.is("sync.RWMutex.TryLock")
					a.tryLocks = a.tryLocks || use&needsTryLocks != 0
					a.syncState = a.syncState || use&needsSyncState != 0
					a.contexts = a.contexts || use&needsContexts != 0
					a.timed = a.timed || use&needsClock != 0
					callbacks = callbacks || op.is("time.AfterFunc")
					timerControl = timerControl || op.is("time.Timer.Stop") || op.is("time.Timer.Reset")
					a.waiters = a.waiters || use&needsWaiters != 0
					a.probes = a.probes || use&needsProbes != 0
					a.holders = a.holders || use&needsHolders != 0
				}
			}
		}
	}
	if a.pkgInit != nil {
		visit(a.pkgInit, nil)
	}
	visit(root, nil)
	a.invariant = invariant(root)
	if a.invariant != nil {
		visit(a.invariant, nil)
	}
	shared := a.programScopes(root.Prog)
	if order, err := shared.order(); err != nil {
		issues = append(issues, err.Error())
	} else if len(order.before)+len(order.by) > 0 {
		a.lockOrder = order
		a.holders = true
	}
	declared := shared.invariants()
	a.typeInvariants = map[types.Type]*ssa.Function{}
	// A method can be the first to call recover, and recovered values need
	// tables that bring in more methods. Methods and invariants can also
	// allocate more types with invariants. Repeat until nothing is new.
	for functions, tables := 0, 0; functions < len(a.functions) || tables < len(a.tables); {
		functions, tables = len(a.functions), len(a.tables)
		if a.unwinds {
			a.recoverTables(root.Prog)
		}
		issues = append(issues, a.resolveMethods(root, visit, replace)...)
		if len(declared) > len(a.typeInvariants) {
			held := a.heldTypes(root)
			for t, fn := range declared {
				if held[types.Unalias(t)] {
					a.typeInvariants[t] = fn
					visit(fn, nil)
				}
			}
		}
	}
	a.dispatchTimers = callbacks && timerControl
	for _, key := range cfg.Yield {
		if used[key] == nil {
			issues = append(issues, "unused yield for "+key)
		}
	}
	for _, key := range cfg.Reject {
		if used[key] == nil {
			issues = append(issues, "unused rejection for "+key)
		}
	}
	for key := range cfg.Replace {
		if used[key] == nil {
			issues = append(issues, "unused replacement for "+key)
		}
	}
	if len(issues) > 0 {
		slices.Sort(issues)
		return a, fmt.Errorf("model: %s", strings.Join(slices.Compact(issues), "\n"))
	}
	if valueCAS {
		a.boxStorage = make(map[*ssa.MakeInterface]boxStorage)
		for box := range a.box {
			a.boxStorage[box] = storageFor(box.X)
		}
	}
	// Eager block binding and lazy execution must omit exactly the
	// same folded stores before either compiles the package initializer.
	if a.pkgInit != nil {
		for i := range a.globals {
			init := &a.globals[i]
			if init.mutable && sparseGlobal(init.global.Type().(*types.Pointer).Elem()) != nil {
				a.planArray(init)
			}
		}
	}
	return a, nil
}

// findType returns the first type of the result or an operand of ins that
// match accepts, or nil.
func findType(ins ssa.Instruction, operands []*ssa.Value, match func(types.Type) bool) types.Type {
	if x, ok := ins.(ssa.Value); ok && x.Type() != nil && match(x.Type()) {
		return x.Type()
	}
	for _, op := range operands {
		if op != nil && *op != nil && (*op).Type() != nil && match((*op).Type()) {
			return (*op).Type()
		}
	}
	return nil
}

// mentionsTypeParam reports whether t depends on a type parameter. The
// model would give such a value the size and arithmetic of the
// constraint.
func mentionsTypeParam(t types.Type) bool {
	return typeMentions(t, func(t types.Type) bool {
		_, ok := t.(*types.TypeParam)
		return ok
	})
}

// typeMentions reports whether match accepts t or a type that t is written
// with, including type arguments. It does not look into the declaration of a
// named type, except for one declared in a function.
func typeMentions(t types.Type, match func(types.Type) bool) bool {
	seen := map[types.Type]bool{}
	var mentions func(types.Type) bool
	mentions = func(t types.Type) bool {
		t = types.Unalias(t)
		if seen[t] {
			return false
		}
		seen[t] = true
		if match(t) {
			return true
		}
		switch t := t.(type) {
		case *types.Named:
			for arg := range t.TypeArgs().Types() {
				if mentions(arg) {
					return true
				}
			}
			// A type declared in a generic function can use its parameters
			// without type arguments of its own.
			obj := t.Obj()
			return obj.Pkg() != nil && obj.Parent() != obj.Pkg().Scope() && mentions(t.Underlying())
		case *types.Map:
			return mentions(t.Key()) || mentions(t.Elem())
		case interface{ Elem() types.Type }: // pointer, slice, array or channel
			return mentions(t.Elem())
		case *types.Struct:
			for f := range t.Fields() {
				if mentions(f.Type()) {
					return true
				}
			}
		case *types.Tuple:
			for x := range t.Variables() {
				if mentions(x.Type()) {
					return true
				}
			}
		case *types.Signature:
			return mentions(t.Params()) || mentions(t.Results())
		case *types.Interface:
			for m := range t.Methods() {
				if mentions(m.Type()) {
					return true
				}
			}
		}
		return false
	}
	return mentions(t)
}

// heldTypes returns the types of the objects that the analyzed functions,
// the globals they use and the input of root can hold, including fields and
// elements stored by value. Only instructions that allocate create objects.
// Types that are named, or pointed to by a value the code only reads, are
// left out, because no such object exists. A map, a channel or an
// interface holds copies of its values, not objects, and findTypeChecks
// does not look into them, so MakeMap, MakeChan and MakeInterface add
// nothing.
func (a *analysis) heldTypes(root *ssa.Function) map[types.Type]bool {
	held := map[types.Type]bool{}
	var add func(types.Type)
	add = func(t types.Type) {
		t = types.Unalias(t)
		if held[t] {
			return
		}
		held[t] = true
		switch u := t.Underlying().(type) {
		case *types.Struct:
			for f := range u.Fields() {
				add(f.Type())
			}
		case *types.Array:
			add(u.Elem())
		}
	}
	object := func(t types.Type) {
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			add(u.Elem())
		case *types.Slice:
			add(u.Elem())
		}
	}
	for _, param := range root.Params {
		add(param.Type())
		object(param.Type())
	}
	for _, init := range a.globals {
		object(init.global.Type())
	}
	for _, fn := range a.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				switch x := ins.(type) {
				case *ssa.Convert:
					if textSliceConversion(x) {
						object(x.Type())
					}
				case *ssa.Alloc, *ssa.MakeSlice:
					object(ins.(ssa.Value).Type())
				case *ssa.Call:
					// Both allocate elements of the slice they return.
					if b, ok := x.Call.Value.(*ssa.Builtin); ok && b.Name() == "append" || intrinsicOf(x.Call.StaticCallee()).is("slices.Grow") {
						object(x.Type())
					}
				}
			}
		}
	}
	return held
}

// recoverTables creates the dispatch tables of the values recover can
// return: runtime errors and the panic values of the functions found so
// far. Other uses of a boxed value already have a table.
func (a *analysis) recoverTables(prog *ssa.Program) {
	model := prog.ImportedPackage(libModelPath)
	model.Build()
	a.assertionPanic = a.table(model.Func("TypeAssertionError").Signature.Params().At(0).Type())
	a.boundsError = a.table(model.Type("BoundsError").Type())
	a.plainError = a.table(model.Type("PlainError").Type())
	a.unhashableError = a.table(model.Type("UnhashableError").Type())
	a.runtimeError = a.table(model.Type("RuntimeError").Type())
	a.panicString = a.table(types.Typ[types.String])
	for _, fn := range a.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if x, ok := ins.(*ssa.TypeAssert); ok && !x.CommaOk {
					a.hasBacking = true
				}
				if p, ok := ins.(*ssa.Panic); ok {
					if box, ok := p.X.(*ssa.MakeInterface); !ok {
						a.hasBacking = true
						a.panicNil = a.table(model.Func("PanicNilError").Signature.Params().At(0).Type())
					} else if a.box[box] == 0 {
						a.hasBacking = true
						a.box[box] = a.table(box.X.Type())
					}
				}
			}
		}
	}
}

// noteReslice records element types whose slices may expose spare capacity.
// A slice without an upper bound, or one ending at the constant zero, cannot.
// Any other upper bound may do so through an alias. That includes
// s[:len(s)], which this check does not recognize as safe.
func (a *analysis) noteReslice(sub *ssa.Slice) {
	sl, ok := sub.X.Type().Underlying().(*types.Slice)
	if !ok || sub.High == nil {
		return
	}
	if limit, ok := sub.High.(*ssa.Const); ok && constant.Sign(limit.Value) == 0 {
		return
	}
	if elem, ok := sl.Elem().Underlying().(*types.Basic); ok {
		a.resliced[elem.Kind()] = true
	}
}

// pointerCast flags conversions that would reinterpret the model's word
// offsets as byte offsets or a different object layout.
func pointerCast(i *ssa.Convert) types.Type {
	from, to := i.X.Type().Underlying(), i.Type().Underlying()
	if to == types.Typ[types.UnsafePointer] {
		from, to = to, from
	}
	if from == types.Typ[types.UnsafePointer] {
		if ptr, ok := to.(*types.Pointer); ok {
			return ptr
		}
	}
	return nil
}

// unsupported describes why the model cannot execute ins, or returns an
// empty string.
func unsupported(ins ssa.Instruction) string {
	// Registered actors and the embedded Scheduler have identities but their
	// native scheduler fields have no model layout. Keep the pointers.
	var addr ssa.Value
	switch i := ins.(type) {
	case *ssa.FieldAddr:
		addr = i.X
	case *ssa.Store:
		addr = i.Addr
	case *ssa.UnOp:
		if i.Op == token.MUL {
			addr = i.X
		}
	}
	if addr != nil {
		if ptr, ok := addr.Type().Underlying().(*types.Pointer); ok {
			switch {
			case isSpecial(ptr.Elem(), "github.com/loov/schedtest", "Scheduler"):
				return "unsupported access to Scheduler fields"
			case isSpecial(ptr.Elem(), "github.com/loov/schedtest", "Actor"):
				return "unsupported copy of Actor (use the pointer passed to the actor function)"
			}
		}
	}

	switch i := ins.(type) {
	case *ssa.ChangeType:
		if !compatibleLayout(i.X.Type(), i.Type()) {
			return fmt.Sprintf("unsupported conversion from %s to %s (different model layouts)", i.X.Type(), i.Type())
		}
		// The model represents a cancel function by its context rather
		// than as a closure. Analysis wraps one that becomes a plain
		// function, but a plain function cannot become a cancel function.
		from, to := cancelFunc(i.X.Type()), cancelFunc(i.Type())
		if to && !from {
			return fmt.Sprintf("unsupported conversion from %s to %s (call the cancel function from a closure)", i.X.Type(), i.Type())
		}
		return ""
	case *ssa.Range, *ssa.Next, *ssa.MakeMap, *ssa.MapUpdate, *ssa.Lookup, *ssa.ChangeInterface, *ssa.MakeChan, *ssa.Send, *ssa.Select, *ssa.Alloc, *ssa.MakeClosure, *ssa.BinOp, *ssa.Extract, *ssa.FieldAddr, *ssa.Field, *ssa.IndexAddr, *ssa.Index, *ssa.MakeSlice, *ssa.Slice,
		*ssa.Jump, *ssa.If, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.Store, *ssa.RunDefers:
		return ""
	case *ssa.MakeInterface:
		return interfaceIssue(i)
	case *ssa.TypeAssert:
		return ""
	case *ssa.UnOp:
		return ""
	case *ssa.Convert:
		if pointerCast(i) != nil || textSliceConversion(i) || isText(i.Type()) && hasInfo(i.X.Type(), types.IsInteger) {
			return ""
		}
		from, ok := i.X.Type().Underlying().(*types.Basic)
		to, ok2 := i.Type().Underlying().(*types.Basic)
		if ok && ok2 && from.Info()&types.IsNumeric != 0 && to.Info()&types.IsNumeric != 0 {
			return ""
		}
	case *ssa.Go:
		c := &i.Call
		if b, ok := c.Value.(*ssa.Builtin); ok && b.Name() != "close" {
			return "unsupported instruction " + ins.String()
		}
		return ""
	case *ssa.Call, *ssa.Defer:
		c := ins.(ssa.CallInstruction).Common()
		if c.IsInvoke() {
			if special(c.Value.Type()) == "context.Context" {
				switch c.Method.Name() {
				case "Done", "Err", "Deadline", "Value":
				default:
					return "unsupported context method " + c.Method.Name()
				}
				if _, ok := ins.(*ssa.Defer); ok {
					return "unsupported deferred context method"
				}
			}
			return ""
		}
		if b, ok := c.Value.(*ssa.Builtin); ok {
			if _, deferred := ins.(*ssa.Defer); deferred && b.Name() != "close" {
				return "unsupported deferred builtin " + b.Name()
			}
			switch b.Name() {
			case "Slice", "SliceData", "StringData", "delete", "close", "len", "cap", "clear", "append", "copy", "min", "max", "complex", "real", "imag", "ssa:wrapnilchk", "recover":
			default:
				return "unsupported builtin " + b.Name()
			}
		}
		return ""
	}
	return "unsupported instruction " + ins.String()
}

// compatibleLayout checks the SSA conversions that reuse a value without
// repacking it. A defined type with the fields of time.Time, for example,
// uses ordinary struct storage rather than a logical clock word.
func compatibleLayout(from, to types.Type) bool {
	if types.IsInterface(from) || cancelFunc(from) || cancelFunc(to) {
		return true
	}
	if p, ok := from.Underlying().(*types.Pointer); ok {
		q, ok := to.Underlying().(*types.Pointer)
		if !ok {
			return false
		}
		from, to = p.Elem(), q.Elem()
		// The RLocker copy uses a distinct method set on the same RWMutex.
		if isSpecial(from, libModelPath, "rlocker") && isSpecial(to, "sync", "RWMutex") ||
			isSpecial(to, libModelPath, "rlocker") && isSpecial(from, "sync", "RWMutex") {
			return true
		}
	}
	if types.Identical(from, to) {
		return true
	}
	_, a := specialKind(from)
	_, b := specialKind(to)
	return !a && !b
}

// floating reports whether t is a floating-point or complex type.
func floating(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&(types.IsFloat|types.IsComplex) != 0
}

// cancelFunc reports whether t is context.CancelFunc or
// context.CancelCauseFunc.
func cancelFunc(t types.Type) bool {
	name := special(t)
	return name == "context.CancelFunc" || name == "context.CancelCauseFunc"
}

// mutexLocker reports whether i makes a Locker from a *sync.Mutex, which
// the model keeps as the mutex address instead of a box.
func mutexLocker(i *ssa.MakeInterface) bool {
	ptr, ok := i.X.Type().Underlying().(*types.Pointer)
	return ok && special(ptr.Elem()) == "sync.Mutex" && special(i.Type()) == "sync.Locker"
}

// interfaceIssue reports uses of a boxed value that the model cannot
// represent.
func interfaceIssue(i *ssa.MakeInterface) string {
	if mutexLocker(i) {
		return ""
	}
	// Boxes stored in assertion arguments carry their dynamic type.
	// assertionMessage can report that type even for composite values.
	if types.NewMethodSet(i.Type()).Len() > 0 || dynamicBox(i) || len(uses(i)) <= 1 {
		return ""
	}
	return "unsupported interface conversion " + i.String()
}

// configured reports whether names holds name, including with an empty value.
func configured(names map[string]string, name string) bool {
	_, ok := names[name]
	return ok
}

// transitionValue checks that an observation still means the same thing
// in the next heap, where addresses can move or be reused.
func transitionValue(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true
	if kind, ok := specialKind(t); ok {
		return kind == traceScalar
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Array:
		return transitionValue(u.Elem(), seen)
	case *types.Struct:
		for f := range u.Fields() {
			if !transitionValue(f.Type(), seen) {
				return false
			}
		}
		return true
	}
	return false
}
