package schedtest

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// dispatch pairs a concrete receiver type with the methods the scenario can
// invoke.
type dispatch struct {
	typ     types.Type
	methods map[string]*ssa.Function
}

// table returns the dispatch table shared by all boxes of the Go type t.
func (a *analysis) table(t types.Type) int64 {
	id, _ := a.tableIDs.At(t).(int64)
	if id == 0 {
		a.tables = append(a.tables, dispatch{t, map[string]*ssa.Function{}})
		id = int64(len(a.tables))
		a.tableIDs.Set(t, id)
	}
	return id
}

// resolveMethods follows methods invoked through reachable interfaces. A type
// assertion alone needs no method bodies. Each round pairs new call sites
// with every table and earlier sites with new tables only, so every pair
// is checked once.
func (a *analysis) resolveMethods(root *ssa.Function, visit func(*ssa.Function, []string), replace func(*ssa.Function) (*ssa.Function, string)) []string {
	var issues []string
	var sites []ssa.CallInstruction
	scanned, tables := 0, 0
	for scanned < len(a.functions) || tables < len(a.tables) {
		old := len(sites)
		for _, fn := range a.functions[scanned:] {
			live := reachable(fn)
			for _, block := range fn.Blocks {
				if !live[block] {
					continue
				}
				for _, ins := range block.Instrs {
					if call, ok := ins.(ssa.CallInstruction); ok && call.Common().IsInvoke() {
						sites = append(sites, call)
					}
				}
			}
		}
		scanned = len(a.functions)
		known := tables
		tables = len(a.tables)
		for k, site := range sites {
			from := known
			if k >= old {
				from = 0
			}
			for j := from; j < tables; j++ {
				if issue := a.resolve(root, site, j, visit, replace); issue != "" {
					issues = append(issues, position(site)+": "+issue)
				}
			}
		}
	}
	return issues
}

// resolve binds the method a call site needs on one dispatch table and
// visits its body.
func (a *analysis) resolve(root *ssa.Function, site ssa.CallInstruction, table int, visit func(*ssa.Function, []string), replace func(*ssa.Function) (*ssa.Function, string)) string {
	c := site.Common()
	d := a.tables[table]
	iface := c.Value.Type().Underlying().(*types.Interface)
	if _, done := d.methods[c.Method.Id()]; done || !types.Implements(d.typ, iface) {
		return ""
	}
	sel := types.NewMethodSet(d.typ).Lookup(c.Method.Pkg(), c.Method.Name())
	method := root.Prog.MethodValue(sel)
	target, issue := replace(method)
	if issue != "" {
		return issue
	}
	// Only interface calls go through the wrapper. Direct calls to the
	// same method stay intrinsics.
	if impl := lockerMethod(target); impl != nil {
		target = impl
	} else if impl := libModel(target); impl != nil {
		target = impl
	}
	buildPackage(target)
	// The interpreter runs the value methods of Errno as intrinsics.
	// Keep pointer wrappers for their nil check and any replacement.
	if target == method && isSpecial(d.typ, "syscall", "Errno") && intrinsicOf(method) != nil {
		d.methods[c.Method.Id()] = nil
		return ""
	}
	d.methods[c.Method.Id()] = target
	if len(target.Blocks) == 0 {
		return "unsupported external method " + target.String()
	}
	visit(target, []string{site.Parent().String()})
	return ""
}

// An interface word encodes its dynamic value by range, so the word alone
// tells which representation holds it:
//
//	x < errorTag              error node from errors.New, fmt.Errorf or errors.Join
//	errorTag < x < -stackBase box: values[-stackBase-x] holds {table, payload[, storage]}
//	-stackBase <= x < 0       package error variable such as io.EOF, or the
//	                          Background and TODO contexts
//	x == 0                    nil
//	x > 0                     heap address of a built-in context
//
// A sync.Locker holds a *sync.Mutex address itself, which sync.Cond
// stores as its lock, and boxes any other Locker. lockerBox gives the
// address a box as soon as it moves to another interface type or has a
// method invoked, so the address never reaches kindOf.
type wordKind uint8

const (
	wordNil wordKind = iota
	wordBox
	wordError
	wordSentinel
	wordContext
)

// Root contexts sit outside the sentinel range used by package errors.
const (
	backgroundContext int64 = -stackBase / 2
	todoContext       int64 = backgroundContext + 1
)

// kindOf classifies an interface word. Every reader of an interface word
// goes through it instead of testing ranges itself.
func kindOf(x int64) wordKind {
	switch {
	case x == 0:
		return wordNil
	case x < errorTag:
		return wordError
	case x < -stackBase:
		return wordBox
	case x > 0 || x == backgroundContext || x == todoContext:
		return wordContext
	}
	return wordSentinel
}

// Built-in errors and contexts have no box. Their unexported concrete types
// are not reliably in export data, so each stands in as an interface with
// the same method set.
var (
	errorType   = types.Universe.Lookup("error").Type()
	stringError = errorType.Underlying()
	wrapError   = methodSet("Error", types.Typ[types.String], "Unwrap", errorType)
	joinError   = methodSet("Error", types.Typ[types.String], "Unwrap", types.NewSlice(errorType))
	timeoutErr  = methodSet("Error", types.Typ[types.String], "Timeout", types.Typ[types.Bool], "Temporary", types.Typ[types.Bool])

	// The deadline errors of context and os have different Go types, so
	// atomic.Value rejects mixing them. Named types keep them apart.
	contextDeadlineErr = types.NewNamed(types.NewTypeName(0, nil, "context.deadlineExceededError", nil), timeoutErr, nil)
	osDeadlineErr      = types.NewNamed(types.NewTypeName(0, nil, "poll.DeadlineExceededError", nil), timeoutErr, nil)
)

// methodSet builds an interface of methods without parameters from name and
// result type pairs.
func methodSet(pairs ...any) *types.Interface {
	var methods []*types.Func
	for i := 0; i < len(pairs); i += 2 {
		result := types.NewTuple(types.NewVar(0, nil, "", pairs[i+1].(types.Type)))
		methods = append(methods, types.NewFunc(0, nil, pairs[i].(string), types.NewSignatureType(nil, nil, nil, nil, result, false)))
	}
	return types.NewInterfaceType(methods, nil).Complete()
}

// dynamicType returns the concrete type behind a non-nil interface word, or
// for a built-in error or context an interface with its method set.
func (v *Executor) dynamicType(x int64) types.Type {
	switch kindOf(x) {
	case wordBox:
		t := v.tables[v.values[-stackBase-x][0]-1].typ
		// A task with a custom parent uses a box to run the parent's
		// methods. Its public type is still the result of WithValue.
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok && isSpecial(ptr.Elem(), libModelPath, "taskContext") {
			return v.contextTypes[valueKind]
		}
		return t
	case wordError:
		switch n := v.Load(errorTag - x + 1); {
		case n > 0:
			return wrapError
		case n < 0:
			return joinError
		}
		return stringError
	case wordSentinel:
		switch x {
		case deadlineExceeded:
			return contextDeadlineErr
		case osDeadlineExceeded:
			return osDeadlineErr
		}
		if g, _ := v.opaque(x); g != nil {
			panic(limitation(needsValue("a type", g)))
		}
		return stringError
	case wordContext:
		return v.contextTypes[v.contextKind(x)]
	}
	panic(limitation("internal error: missing dynamic type"))
}

// lockerBox boxes a sync.Locker word that holds a *sync.Mutex address.
func (v *Executor) lockerBox(from types.Type, x int64) int64 {
	if x <= 0 || special(from) != "sync.Locker" {
		return x
	}
	return -stackBase - v.pack(v.locker, x)
}

// interfaceBox preserves the data pointer of a new interface when
// atomic.Value.CompareAndSwap can observe it. Runtime-created values
// need the same storage policy as explicit interface conversions.
func (v *Executor) interfaceBox(table, value int64, storage boxStorage) int64 {
	if v.boxStorage != nil && storage != sharedBox && (v.mode == inSetup || v.mode == inActor) {
		// Zero denotes the runtime cache, distinct from a literal.
		var addr int64
		if !storage.cached(value) {
			addr = v.allocate(1, types.Typ[types.Int])
		}
		return -stackBase - v.pack(table, value, addr)
	}
	return -stackBase - v.pack(table, value)
}

// equalWords compares interface words like Go's ==, which panics when both
// hold the same uncomparable type. Boxes of one type share a table.
// Compare their payloads independently of the storage identity used by
// atomic.Value. An inner interface comparison can itself panic.
func (v *Executor) equalWords(x, y int64) bool {
	return v.compareInterface(x, y, uncomparable)
}

type comparisonMode uint8

const (
	uncomparable comparisonMode = iota
	hashKey
	emptyMapKey
)

func (m comparisonMode) prefix() string {
	switch m {
	case hashKey:
		return "runtime error: hash of unhashable type "
	case emptyMapKey:
		return "hash of unhashable type: "
	}
	return "runtime error: comparing uncomparable type "
}

// compareInterface also checks map keys. The runtime reports different
// errors for comparison, hashing and a lookup in a nil map.
func (v *Executor) compareInterface(x, y int64, mode comparisonMode) bool {
	// A detached context is a value struct containing its parent.
	// All other built-in contexts compare by identity.
	for x != y && x > 0 && y > 0 && v.contextKind(x) == detachedKind && v.contextKind(y) == detachedKind {
		x, y = v.Load(x+ctxParent), v.Load(y+ctxParent)
	}
	if kindOf(x) == wordBox && kindOf(y) == wordBox {
		a, b := v.values[-stackBase-x], v.values[-stackBase-y]
		if a[0] == b[0] {
			t := v.tables[a[0]-1].typ
			if !types.Comparable(t) {
				if mode == emptyMapKey {
					panic(unhashablePanic{mode.prefix() + v.runtimeTypeName(t), a[0]})
				}
				panic(runtimeError(mode.prefix() + v.runtimeTypeName(t)))
			}
			if needsGoEquality(t) {
				n := width(t)
				return v.equalParts(t, v.words(a[1], n), v.words(b[1], n), mode)
			}
			return a[1] == b[1]
		}
	}
	if x != 0 && y != 0 && (kindOf(x) == wordSentinel || kindOf(y) == wordSentinel) {
		if x != y {
			return v.equalSentinels(x, y)
		}
		if g, value := v.opaque(x); g != nil && value.typ != nil && !types.Comparable(value.typ) {
			panic(limitation("the sentinel " + g.String() + " has the type " + value.typ.String() + ", which Go cannot compare"))
		}
	}
	return x == y
}

// hash panics like Go when a map hashes an interface key that holds an
// uncomparable type. Comparing the key with itself finds the same type.
func (v *Executor) hash(x int64) {
	v.compareInterface(x, x, hashKey)
}

// Interfaces can panic during comparison. Floating-point equality must
// account for signed zero and NaN, including inside composite values.
func needsGoEquality(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return floating(t)
	case *types.Interface:
		return true
	case *types.Struct:
		if kind, ok := specialKind(t); ok {
			return kind == traceBox
		}
		for f := range u.Fields() {
			if needsGoEquality(f.Type()) {
				return true
			}
		}
	case *types.Array:
		return needsGoEquality(u.Elem())
	}
	return false
}

// words returns the n words of a value in a register.
func (v *Executor) words(x, n int64) []int64 {
	switch {
	case n == 1:
		return []int64{x}
	case x == 0:
		return make([]int64, n)
	}
	return v.values[x]
}

// equalParts compares the words of two values of type t like Go's ==.
// Fields and elements compare in order and stop at the first
// difference, so an interface holding an uncomparable type panics only
// when the comparison reaches it.
func (v *Executor) equalParts(t types.Type, x, y []int64, mode comparisonMode) bool {
	if !needsGoEquality(t) {
		return slices.Equal(x, y)
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		// Hashing must keep checking later fields even after a NaN.
		return mode != uncomparable || v.numberBinary(u.Kind(), token.EQL, x[0], y[0]) != 0
	case *types.Interface:
		return v.compareInterface(v.lockerBox(t, x[0]), v.lockerBox(t, y[0]), mode)
	case *types.Struct:
		// An atomic.Value stores its interface in one word.
		if kind, ok := specialKind(t); ok && kind == traceBox {
			return v.compareInterface(x[0], y[0], mode)
		}
		for i := range u.NumFields() {
			f := u.Field(i)
			at, n := offset(u, i), width(f.Type())
			if f.Name() != "_" && !v.equalParts(f.Type(), x[at:at+n], y[at:at+n], mode) {
				return false
			}
		}
	case *types.Array:
		n := width(u.Elem())
		for at := int64(0); at < u.Len()*n; at += n {
			if !v.equalParts(u.Elem(), x[at:at+n], y[at:at+n], mode) {
				return false
			}
		}
	}
	return true
}

// nilConst reports whether an operand is the nil constant, which never makes
// an interface comparison panic.
func nilConst(x ssa.Value) bool {
	c, ok := x.(*ssa.Const)
	return ok && c.IsNil()
}

// timeoutSentinel reports whether x is context.DeadlineExceeded or
// os.ErrDeadlineExceeded, whose Go types have Timeout and Temporary methods.
func timeoutSentinel(x int64) bool {
	return x == deadlineExceeded || x == osDeadlineExceeded
}

// builtinError reports whether the word holds an error whose text the model
// computes itself.
func (v *Executor) builtinError(x int64) bool {
	switch kindOf(x) {
	case wordError, wordSentinel:
		return true
	}
	return v.isErrno(x)
}

// builtinErrorMethod reports whether this call uses the built-in error
// implementation. A boxed Errno can have a replacement in its table.
func (v *Executor) builtinErrorMethod(x int64, method *types.Func) bool {
	if !v.builtinError(x) {
		return false
	}
	return kindOf(x) != wordBox || v.tables[v.values[-stackBase-x][0]-1].methods[method.Id()] == nil
}

// method resolves an interface call and prepares its receiver and arguments.
func (v *Executor) method(c *ssa.CallCommon) (int64, []int64) {
	x := v.lockerBox(c.Value.Type(), v.eval(c.Value))
	if x == 0 {
		panic(nilDereference)
	}
	if kindOf(x) != wordBox {
		if v.builtinError(x) {
			panic(limitation("method " + c.Method.Name() + " of a built-in error is supported only in a direct call"))
		}
		panic(limitation("unsupported method " + c.Method.Name() + " on a built-in value"))
	}
	box := v.values[-stackBase-x]
	fn := v.tables[box[0]-1].methods[c.Method.Id()]
	if fn == nil {
		panic(limitation("unsupported method " + c.Method.Name() + " on " + v.runtimeTypeName(v.dynamicType(x))))
	}
	return v.pack(v.compiledFunction(fn).id), v.arguments([]int64{box[1]}, c.Args)
}

// dynamicBox identifies values that need a concrete type tag. Only a value
// passed straight to panic keeps its raw payload.
func dynamicBox(i *ssa.MakeInterface) bool {
	for _, use := range *i.Referrers() {
		switch use.(type) {
		case *ssa.Panic, *ssa.DebugRef:
		default:
			return true
		}
	}
	return false
}

// boxed relocates an interface payload or error node and preserves its tag.
func (g *collector) boxed(x int64) int64 {
	switch kindOf(x) {
	case wordError:
		return errorTag - g.address(errorTag-x)
	case wordBox:
		box := g.values[-stackBase-x]
		value := g.value(g.tables[box[0]-1].typ, box[1])
		if len(box) == 3 {
			addr := box[2]
			if addr != 0 {
				addr = g.address(addr)
			}
			return -stackBase - g.pack(box[0], value, addr)
		}
		return -stackBase - g.pack(box[0], value)
	case wordContext:
		if x > 0 {
			return g.address(x)
		}
	}
	return x
}

// changeInterface preserves the dynamic type across both SSA forms of
// interface conversion, including conversions to named interfaces.
func (v *Executor) changeInterface(from, to types.Type, x int64) int64 {
	if special(to) == "sync.Locker" {
		return v.lockerWord(x)
	}
	return v.lockerBox(from, x)
}

// lockerWord unboxes a non-nil *sync.Mutex that becomes a sync.Locker and keeps
// the box of any other Locker.
func (v *Executor) lockerWord(x int64) int64 {
	if kindOf(x) == wordBox && v.values[-stackBase-x][0] == v.locker && v.values[-stackBase-x][1] != 0 {
		return v.values[-stackBase-x][1]
	}
	return x
}
