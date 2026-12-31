package schedtest

import (
	"cmp"
	"go/types"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// testCode returns the functions that test, benchmark, fuzz and example
// functions in scope, or main in a program, can run outside a scenario:
// everything they name, the methods of the values they convert to
// interfaces, and the methods they can call on values boxed by initialization.
func (s *initScope) testCode() []*ssa.Function {
	var roots []*ssa.Function
	for _, fn := range s.other {
		if testEntry(fn) {
			roots = append(roots, fn)
		}
	}
	direct, indirect, _ := s.reach(roots, true)
	return slices.Concat(direct, indirect)
}

// testEntry reports whether the go test runner can call a top-level
// function. It applies the rule of go test, which accepts TestFill and
// Test_fill in a test file, but not Testdata. In a binary that go test did
// not build, only main runs.
func testEntry(fn *ssa.Function) bool {
	if fn.Parent() != nil || fn.Signature.Recv() != nil {
		return false
	}
	if !testing.Testing() {
		return fn.Name() == "main" && fn.Pkg.Pkg.Name() == "main"
	}
	file := fn.Prog.Fset.File(fn.Pos())
	if file == nil || !strings.HasSuffix(file.Name(), "_test.go") {
		return false
	}
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if rest, ok := strings.CutPrefix(fn.Name(), prefix); ok {
			r, _ := utf8.DecodeRuneInString(rest)
			return !unicode.IsLower(r)
		}
	}
	return false
}

// takesScenario reports whether sig has a *Scenario parameter, as the
// scenario functions passed to Compile and Check do.
func takesScenario(sig *types.Signature) bool {
	for param := range sig.Params().Variables() {
		if scenarioPointer(param.Type()) {
			return true
		}
	}
	return false
}

// initScope lists the code that can name the globals of one package: the
// package itself and every loaded package importing it, directly or not.
type initScope struct {
	// imports marks the packages that can name the globals.
	imports map[*types.Package]bool
	// init holds the functions package initialization names, and indirect
	// those it can only reach by calling a method through an interface.
	// Methods that library code calls on such a value are not followed.
	init, indirect []*ssa.Function
	// boxed lists the methods of the values that init and indirect convert
	// to interfaces. Other code can call them through a package variable.
	boxed []boxedMethod
	// stored holds the functions that initialization only assigns to a
	// package variable. They run outside a scenario only if code there
	// reads the variable.
	stored map[*ssa.Global][]*ssa.Function
	// owners holds callbacks registered by package initialization.
	owners []*ssa.Function
	// other holds every remaining function of those packages.
	other []*ssa.Function
	// tests holds the code test functions run, see testCode.
	tests []*ssa.Function
	// handleRefs includes indirect uses of functions taking testing handles.
	handleRefs map[*ssa.Function][]ssa.Instruction
	// uses lists the instructions that name each global, in block order.
	uses map[*ssa.Global]map[*ssa.Function][]ssa.Instruction
	// Keep each list in scan order for initializer checks and diagnostics.
	initUsers, preRunUsers, otherUsers map[*ssa.Global][]*ssa.Function
	// ok is false when an initializer has no body to check.
	ok bool
}

// scopes holds the initScopes of one program. They depend only on its
// source, so every analysis of the program can share them.
type scopes struct {
	frames     sync.Map // frameKey → frameTemplate
	layouts    sync.Map // *ssa.Function → functionLayout
	operands   sync.Map // *ssa.Function → *flow.Order, including nil
	mu         sync.Mutex
	packages   map[*ssa.Package]*initScope
	order      func() (lockOrder, error)
	invariants func() map[types.Type]*ssa.Function
}

func newScopes(prog *ssa.Program) *scopes {
	return &scopes{
		order:      sync.OnceValues(func() (lockOrder, error) { return readLockOrder(prog) }),
		invariants: sync.OnceValue(func() map[types.Type]*ssa.Function { return typeInvariants(prog) }),
	}
}

// programScopes shares analysis between scenarios in the same loaded
// program. A transient build removes its entry when generation ends.
var programScopes sync.Map // *ssa.Program → *scopes

func (a *analysis) programScopes(prog *ssa.Program) *scopes {
	if a.scopes == nil {
		if shared, ok := programScopes.Load(prog); ok {
			a.scopes = shared.(*scopes)
		} else {
			a.scopes = newScopes(prog)
		}
	}
	return a.scopes
}

// scope returns the initScope of pkg, computing it once per shared
// program and once per analysis of any other program.
func (a *analysis) scope(pkg *ssa.Package) *initScope {
	a.programScopes(pkg.Prog)
	a.scopes.mu.Lock()
	defer a.scopes.mu.Unlock()
	s := a.scopes.packages[pkg]
	if s == nil {
		s = newScope(pkg)
		if a.scopes.packages == nil {
			a.scopes.packages = map[*ssa.Package]*initScope{}
		}
		a.scopes.packages[pkg] = s
	}
	return s
}

// newScope finds the code that can name the globals of pkg.
func newScope(pkg *ssa.Package) *initScope {
	s := &initScope{ok: true, stored: map[*ssa.Global][]*ssa.Function{}}
	imports := map[*types.Package]bool{pkg.Pkg: true}
	var importer func(*types.Package) bool
	importer = func(p *types.Package) bool {
		if v, ok := imports[p]; ok {
			return v
		}
		imports[p] = false
		imports[p] = slices.ContainsFunc(p.Imports(), importer)
		return imports[p]
	}
	pkgs := map[*ssa.Package]bool{}
	for _, p := range pkg.Prog.AllPackages() {
		if importer(p.Pkg) {
			pkgs[p] = true
		}
	}

	s.imports = imports
	// Build each importing package before examining its initializer.
	var roots []*ssa.Function
	for p := range pkgs {
		p.Build()
		init := p.Func("init")
		if init == nil || len(init.Blocks) == 0 {
			s.ok = false
			delete(pkgs, p)
			delete(imports, p.Pkg)
			continue
		}
		roots = append(roots, init)
	}
	s.init, s.indirect, s.boxed = s.reach(roots, false)
	seen := map[*ssa.Function]bool{}
	for _, fn := range s.init {
		seen[fn] = true
	}

	var add func(*ssa.Function)
	add = func(fn *ssa.Function) {
		if fn == nil || seen[fn] {
			return
		}
		seen[fn] = true
		s.other = append(s.other, fn)
		for _, anon := range fn.AnonFuncs {
			add(anon)
		}
	}
	for _, fn := range s.init {
		for _, anon := range fn.AnonFuncs {
			add(anon)
		}
	}
	for p := range pkgs {
		for _, member := range p.Members {
			switch m := member.(type) {
			case *ssa.Function:
				add(m)
			case *ssa.Type:
				if named, ok := m.Type().(*types.Named); ok {
					for method := range named.Methods() {
						add(p.Prog.FuncValue(method))
					}
				}
			}
		}
	}
	s.tests = s.testCode()
	s.indexUses()
	return s
}

// indexUses scans each body once, including functions that occur in
// several lists. Keep a separate index for each question. A test can
// also be an initializer helper or a user outside initialization.
func (s *initScope) indexUses() {
	var args []*ssa.Value
	s.handleRefs = map[*ssa.Function][]ssa.Instruction{}
	s.uses = map[*ssa.Global]map[*ssa.Function][]ssa.Instruction{}
	globals := map[*ssa.Function][]*ssa.Global{}
	for _, fn := range slices.Concat(s.init, s.indirect, s.other, s.tests) {
		if _, seen := globals[fn]; seen {
			continue
		}
		globals[fn] = nil
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				args = ins.Operands(args[:0])
				for _, arg := range args {
					if arg == nil {
						continue
					}
					if callee, ok := (*arg).(*ssa.Function); ok {
						if _, debug := ins.(*ssa.DebugRef); debug || callee.Pkg == nil || !s.imports[callee.Pkg.Pkg] {
							continue
						}
						if slices.ContainsFunc(callee.Params, func(p *ssa.Parameter) bool { return testHandle(p.Type()) }) {
							s.handleRefs[callee] = append(s.handleRefs[callee], ins)
						}
					}
					if g, ok := (*arg).(*ssa.Global); ok {
						if s.uses[g] == nil {
							s.uses[g] = map[*ssa.Function][]ssa.Instruction{}
						}
						if len(s.uses[g][fn]) == 0 {
							globals[fn] = append(globals[fn], g)
						}
						s.uses[g][fn] = append(s.uses[g][fn], ins)
					}
				}
			}
		}
	}
	index := func(lists ...[]*ssa.Function) map[*ssa.Global][]*ssa.Function {
		users := map[*ssa.Global][]*ssa.Function{}
		for _, list := range lists {
			for _, fn := range list {
				for _, g := range globals[fn] {
					users[g] = append(users[g], fn)
				}
			}
		}
		return users
	}
	s.initUsers = index(s.init)
	s.preRunUsers = index(s.indirect, s.tests)
	s.otherUsers = index(s.other)
}

// boxedMethod is a method of a value that code converts to an interface.
type boxedMethod struct {
	prog   *ssa.Program
	sel    *types.Selection
	stored *ssa.Global
	// contained marks a value that boxUsage classifies as printed, so that no hidden
	// call can reach the method.
	contained bool
}

// reach returns the functions that roots name, directly or through other
// functions, and those they reach through interfaces. The second list holds
// methods that the code can call on the values it converts to interfaces
// and on those in s.boxed, and what those methods name in turn. The last
// result lists all methods of the values the code converts. It leaves out
// setups only passed to the compiler and functions that initialization
// only assigns to a package variable, which it records in s.stored.
//
// A method counts when an interface call in the code uses its name. Test
// code can also hand a value to a library such as net/http, whose calls are
// not visible. So with test set, every method of a value that the code
// converts counts, unless boxUsage follows the value to its end. So does
// every method of an interface value that the code reads or gets from a
// call, and the methods that fmt looks for.
func (s *initScope) reach(roots []*ssa.Function, test bool) (direct, indirect []*ssa.Function, boxed []boxedMethod) {
	var args []*ssa.Value
	var list []*ssa.Function
	seen := map[*ssa.Function]bool{}
	add := func(fn *ssa.Function) {
		if fn == nil || seen[fn] {
			return
		}
		// Only importers can name the global during their own init.
		if packageInit(fn) && fn.Pkg != nil && !s.imports[fn.Pkg.Pkg] {
			return
		}
		// A helper need not import the global's package to call back
		// into it through an interface or a type parameter. Follow all
		// available bodies, as boxUsage assumes for helper arguments.
		buildPackage(fn)
		if len(fn.Blocks) == 0 {
			return
		}
		seen[fn] = true
		list = append(list, fn)
	}
	// A test can store a setup in a table without running it. Follow
	// direct calls unconditionally. For indirect calls remember only
	// functions matching a signature the host actually invokes.
	var setups []*ssa.Function
	var invokes []*types.Signature
	// TestVariant.Owner identifies a setup. A host that also reads
	// the field can turn the stored function back into a callback.
	var owners []ssa.Value
	var readsOwner bool
	var inspected = make(map[types.Type]bool)
	var initialOwners []*ssa.Function
	if test {
		initialOwners = s.owners
	}
	// Reflection and libraries without SSA bodies can call a callback
	// without leaving a matching Call instruction in the host code.
	expose := func(v ssa.Value) {
		sig, ok := v.Type().Underlying().(*types.Signature)
		if !ok || !takesScenario(sig) {
			return
		}
		if fn := (&ssa.CallCommon{Value: v}).StaticCallee(); fn != nil {
			add(fn)
		} else {
			invokes = append(invokes, sig)
		}
	}
	api := func(fn *ssa.Function) bool {
		if fn == nil {
			return false
		}
		// Generic instances such as CompileCase have no SSA package.
		obj := fn.Object()
		return obj != nil && obj.Pkg() != nil && gosource.IsRunner(obj.Pkg().Path())
	}
	tables := setupTables{}
	mention := func(fn, callee *ssa.Function, use ssa.Instruction) {
		if seen[fn] {
			return
		}
		if !takesScenario(fn.Signature) {
			add(fn)
			return
		}
		// Passing a setup directly to the schedtest API does not
		// expose it to indirect calls in test helpers.
		if api(callee) {
			return
		}
		if !tables.unread(use) {
			setups = append(setups, fn)
		}
	}
	// Both initializer and test roots come from maps. Visit them in
	// source order within each package so the first reported writer
	// of a global does not depend on map iteration.
	slices.SortFunc(roots, func(a, b *ssa.Function) int {
		if order := cmp.Compare(a.Pkg.Pkg.Path(), b.Pkg.Pkg.Path()); order != 0 {
			return order
		}
		return cmp.Compare(a.Pos(), b.Pos())
	})
	for _, fn := range roots {
		add(fn)
	}
	reads := map[*ssa.Global]bool{}
	escapes := map[*ssa.Global]bool{}
	called := map[string]bool{}
	if test {
		for _, name := range []string{"Error", "Format", "GoString", "String"} {
			called[name] = true
		}
	}
	type conversion struct {
		t           types.Type
		stored      *ssa.Global
		contained   bool
		addressable bool
		reflective  bool // reflect.New can construct values of nested types
	}
	converted := map[conversion]bool{}
	// Formatting a struct or container can invoke methods of its
	// elements even when the value itself has no methods.
	var record func(*ssa.Program, conversion)
	record = func(prog *ssa.Program, c conversion) {
		if converted[c] {
			return
		}
		converted[c] = true
		// Reflection can take the address of a slice element or a
		// field of an addressable struct. A pointer's method set
		// also includes the value methods. Formatting alone does
		// not take addresses.
		receiver := c.t
		if c.addressable && !c.contained {
			switch c.t.Underlying().(type) {
			case *types.Pointer, *types.Interface:
			default:
				receiver = types.NewPointer(c.t)
			}
		}
		for sel := range types.NewMethodSet(receiver).Methods() {
			// A method in another package can be the helper that
			// invokes the callback. Keep every method with source.
			if fn := prog.FuncValue(sel.Obj().(*types.Func).Origin()); fn != nil && fn.Syntax() != nil {
				boxed = append(boxed, boxedMethod{prog, sel, c.stored, c.contained})
			}
		}
		visit := func(t types.Type, addressable bool) {
			child := c
			child.t, child.addressable = t, addressable
			record(prog, child)
		}
		switch t := c.t.Underlying().(type) {
		case *types.Pointer:
			visit(t.Elem(), true)
		case *types.Array:
			visit(t.Elem(), c.addressable)
		case *types.Slice:
			visit(t.Elem(), true)
		case *types.Map:
			// A decoder filling an addressable map can call pointer
			// methods on temporary keys and values before insertion.
			visit(t.Key(), c.addressable)
			visit(t.Elem(), c.addressable)
		case *types.Chan:
			if c.reflective {
				visit(t.Elem(), true)
			}
		case *types.Signature:
			if c.reflective {
				for v := range t.Params().Variables() {
					visit(v.Type(), true)
				}
				for v := range t.Results().Variables() {
					visit(v.Type(), true)
				}
			}
		case *types.Struct:
			if c.reflective && testVariant(c.t) {
				readsOwner = true
			}
			for field := range t.Fields() {
				// Encoders and fmt can reach exported fields through
				// an unexported embedded struct or pointer to one.
				if c.reflective || field.Exported() || field.Embedded() {
					visit(field.Type(), c.addressable)
				}
			}
		}
	}
	named := 0
	for next := 0; next < len(list); {
		for ; next < len(list); next++ {
			// A debug reference also precedes the store of a function, and
			// is the only trace of one that the code discards.
			var mentioned, stored []*ssa.Function
			for _, block := range list[next].Blocks {
				for _, ins := range block.Instrs {
					var callee *ssa.Function
					if !readsOwner {
						switch op := ins.(type) {
						case *ssa.ChangeType:
							if _, slice := op.Type().Underlying().(*types.Slice); !slice {
								readsOwner = containsVariant(op.X.Type(), inspected)
							}
						case *ssa.Convert:
							readsOwner = containsVariant(op.X.Type(), inspected)
						case *ssa.Field:
							readsOwner = ownerField(op.X.Type(), op.Field)
						case *ssa.FieldAddr:
							readsOwner = ownerField(op.X.Type(), op.Field) && !storeOnly(op)
						}
					}
					if call, ok := ins.(ssa.CallInstruction); ok {
						c := call.Common()
						callee = c.StaticCallee()
						switch {
						case c.IsInvoke():
							called[c.Method.Name()] = true
						case callee != nil:
							add(callee)
						case takesScenario(c.Signature()):
							invokes = append(invokes, c.Signature())
						}
						if _, builtin := c.Value.(*ssa.Builtin); !builtin && !api(callee) && (callee == nil || len(callee.Blocks) == 0) {
							for _, arg := range c.Args {
								readsOwner = readsOwner || containsVariant(arg.Type(), inspected)
								expose(arg)
							}
						}
					}
					if box, ok := ins.(*ssa.MakeInterface); ok {
						c := conversion{t: box.X.Type()}
						usage := boxUsage(box, c.t, map[ssa.Value]bool{})
						c.reflective = usage == boxEscapes
						c.addressable = c.reflective
						if c.reflective {
							expose(box.X)
						} else if usage == boxOwner {
							owners = append(owners, box.X)
						}
						if test {
							c.contained = usage == boxPrinted
						} else {
							c.stored = boxedGlobal(box)
						}
						record(box.Parent().Prog, c)
					} else if x, ok := ins.(ssa.Value); ok && test {
						if t, ok := x.Type().Underlying().(*types.Interface); ok {
							for method := range t.Methods() {
								called[method.Name()] = true
							}
						}
					}
					if g, fn := storedFunction(ins); fn != nil && !test && !reads[g] {
						s.stored[g] = append(s.stored[g], fn)
						stored = append(stored, fn)
						continue
					}
					if ref, ok := ins.(*ssa.DebugRef); ok {
						if fn, ok := ref.X.(*ssa.Function); ok && !takesScenario(fn.Signature) {
							mentioned = append(mentioned, fn)
						}
						continue
					}
					store, _ := ins.(*ssa.Store)
					args = ins.Operands(args[:0])
					for _, arg := range args {
						if arg == nil {
							continue
						}
						switch x := (*arg).(type) {
						case *ssa.Function:
							// TypeFor exposes a type to reflect.New without a box.
							if obj := x.Object(); obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == "reflect" && obj.Name() == "TypeFor" && len(x.TypeArgs()) == 1 {
								record(x.Prog, conversion{t: x.TypeArgs()[0], addressable: true, reflective: true})
							}
							mention(x, callee, ins)
						case *ssa.Global:
							if store == nil || store.Addr != x {
								reads[x] = true
								if test && !escapes[x] && types.IsInterface(x.Type().Underlying().(*types.Pointer).Elem()) {
									load, ok := ins.(*ssa.UnOp)
									escapes[x] = !ok || boxUsage(load, load.Type(), map[ssa.Value]bool{}) != boxPrinted
								}
								for _, fn := range s.stored[x] {
									mention(fn, nil, ins)
								}
							}
						}
					}
				}
			}
			for _, fn := range mentioned {
				if !slices.Contains(stored, fn) {
					add(fn)
				}
			}
		}
		if readsOwner {
			for _, fn := range initialOwners {
				add(fn)
			}
			initialOwners = nil
			for _, owner := range owners {
				expose(owner)
			}
			owners = nil
		}
		for _, fn := range setups {
			if slices.ContainsFunc(invokes, func(sig *types.Signature) bool { return types.Identical(fn.Signature, sig) }) {
				add(fn)
			}
		}
		if named == 0 {
			named = len(list)
		}
		for _, m := range boxed {
			if test && !m.contained || called[m.sel.Obj().Name()] {
				add(m.prog.MethodValue(m.sel))
			}
		}
		for _, m := range s.boxed {
			// Libraries can call exported methods through interfaces the
			// test did not construct. Ignore boxes that stay in loaded code.
			if called[m.sel.Obj().Name()] || test && m.sel.Obj().Exported() && (m.stored == nil || escapes[m.stored]) {
				add(m.prog.MethodValue(m.sel))
			}
		}
	}
	if !test {
		for _, owner := range owners {
			if fn := (&ssa.CallCommon{Value: owner}).StaticCallee(); fn != nil {
				s.owners = append(s.owners, fn)
			} else {
				for _, fn := range setups {
					if types.Identical(fn.Signature, owner.Type().Underlying()) {
						s.owners = append(s.owners, fn)
					}
				}
			}
		}
	}
	// An initializer can copy the interface to another global, pass it
	// to a helper or take its address. Only a box left untouched after
	// the store can be tracked by its destination alone.
	for i, m := range boxed {
		if reads[m.stored] {
			boxed[i].stored = nil
		}
	}
	return list[:named:named], list[named:], boxed
}

// setupTables records the slots read from each local callback table.
// A nil set means the table escapes or an index is unknown.
type setupTables map[*ssa.Alloc]map[int64]bool

// unread reports whether this use only stores a setup in unread slots.
// Include closures and conversions to named function types in the proof.
func (tables setupTables) unread(use ssa.Instruction) bool {
	switch op := use.(type) {
	case *ssa.DebugRef:
		return true
	case *ssa.MakeInterface:
		return boxUsage(op, op.X.Type(), map[ssa.Value]bool{}) == boxPrinted
	case *ssa.MakeClosure, *ssa.ChangeType:
		for _, ref := range *op.(ssa.Value).Referrers() {
			if !tables.unread(ref) {
				return false
			}
		}
		return true
	case *ssa.Store:
		addr, ok := op.Addr.(*ssa.IndexAddr)
		if !ok {
			return false
		}
		array, ok := addr.X.(*ssa.Alloc)
		index, constant := addr.Index.(*ssa.Const)
		if !ok || !constant {
			return false
		}
		read, seen := tables[array]
		if !seen {
			read = tableReads(array)
			tables[array] = read
		}
		return read != nil && !read[index.Int64()]
	}
	return false
}

func tableReads(array *ssa.Alloc) map[int64]bool {
	read := map[int64]bool{}
	seen := map[ssa.Value]bool{}
	work := []ssa.Value{array}
	for i := 0; i < len(work); i++ {
		x := work[i]
		if seen[x] {
			continue
		}
		seen[x] = true
		for _, ref := range *x.Referrers() {
			switch op := ref.(type) {
			case *ssa.DebugRef:
			case *ssa.UnOp:
				// An array literal can be copied into a local variable.
				if _, ok := op.Type().Underlying().(*types.Array); !ok {
					return nil
				}
				work = append(work, op)
			case *ssa.Store:
				if op.Val == x {
					dst, ok := op.Addr.(*ssa.Alloc)
					if !ok {
						return nil
					}
					work = append(work, dst)
				}
			case *ssa.Slice:
				if op.Low != nil {
					return nil
				}
				work = append(work, op)
			case *ssa.IndexAddr:
				index, ok := op.Index.(*ssa.Const)
				if !ok {
					return nil
				}
				for _, use := range *op.Referrers() {
					if store, ok := use.(*ssa.Store); !ok || store.Addr != op {
						read[index.Int64()] = true
						break
					}
				}
			default:
				return nil
			}
		}
	}
	return read
}

// boxedGlobal returns the sole destination of a box stored directly
// in a package variable. For other flows assume the box can escape.
func boxedGlobal(box *ssa.MakeInterface) *ssa.Global {
	var g *ssa.Global
	for _, ref := range *box.Referrers() {
		switch op := ref.(type) {
		case *ssa.DebugRef:
		case *ssa.Store:
			if g != nil {
				return nil
			}
			g, _ = op.Addr.(*ssa.Global)
			if g == nil {
				return nil
			}
		default:
			return nil
		}
	}
	return g
}

func testVariant(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == "github.com/loov/schedtest" && obj.Name() == "TestVariant"
}

// A conversion or a call without an SSA body can expose the owner
// even when no field access appears in the host.
func containsVariant(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if testVariant(t) {
			return true
		}
		for field := range u.Fields() {
			if containsVariant(field.Type(), seen) {
				return true
			}
		}
	case *types.Map:
		return containsVariant(u.Key(), seen) || containsVariant(u.Elem(), seen)
	case interface{ Elem() types.Type }:
		return containsVariant(u.Elem(), seen)
	}
	return false
}

func ownerField(t types.Type, index int) bool {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	return testVariant(t) && t.Underlying().(*types.Struct).Field(index).Name() == "Owner"
}

func storeOnly(addr *ssa.FieldAddr) bool {
	for _, ref := range *addr.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug {
			continue
		}
		if store, ok := ref.(*ssa.Store); !ok || store.Addr != addr {
			return false
		}
	}
	return true
}

type boxUse uint8

const (
	boxPrinted boxUse = iota // only the methods used by formatters
	boxEncoded               // may also call methods on addressable elements
	boxOwner                 // passed to TestVariant.Owner
	boxEscapes               // can construct pointers with reflect.New
)

// boxUsage follows a boxed value, including through a variadic argument
// list. A store or return can expose the type to reflection outside this
// function. Rule out pointer methods only if every use is known.
func boxUsage(x ssa.Value, t types.Type, seen map[ssa.Value]bool) boxUse {
	if seen[x] {
		return boxPrinted
	}
	seen[x] = true
	refs := x.Referrers()
	if refs == nil {
		return boxEscapes
	}
	usage := boxPrinted
	follow := func(v ssa.Value) { usage = max(usage, boxUsage(v, t, seen)) }
	for _, ref := range *refs {
		switch use := ref.(type) {
		case *ssa.DebugRef, *ssa.BinOp:
		case *ssa.ChangeInterface:
			follow(use)
		case *ssa.Phi:
			follow(use)
		case *ssa.Slice:
			follow(use)
		case *ssa.TypeAssert:
			if types.IsInterface(use.AssertedType) {
				return boxEscapes
			}
		case *ssa.IndexAddr:
			// Building the list stores to its elements.
			for _, ref := range *use.Referrers() {
				if store, ok := ref.(*ssa.Store); !ok || store.Addr != use {
					return boxEscapes
				}
			}
		case *ssa.Store:
			if addr, ok := use.Addr.(*ssa.FieldAddr); ok && ownerField(addr.X.Type(), addr.Field) {
				usage = max(usage, boxOwner)
				continue
			}
			elem, ok := use.Addr.(*ssa.IndexAddr)
			if !ok {
				return boxEscapes
			}
			list, ok := elem.X.(*ssa.Alloc)
			if !ok {
				return boxEscapes
			}
			follow(list)
		case ssa.CallInstruction:
			call := use.Common()
			if prints(call, x, t) || call.IsInvoke() && call.Value == x && !slices.Contains(call.Args, x) {
				continue
			}
			fn := call.StaticCallee()
			if fn != nil && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "reflect" && fn.Name() == "ValueOf" {
				if value, ok := use.(*ssa.Call); ok && pointerOnly(value) {
					continue
				}
			}
			if fn != nil && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "encoding/json" && fn.Name() == "Marshal" {
				usage = max(usage, boxEncoded)
				continue
			}
			buildPackage(fn)
			if fn == nil || len(fn.Blocks) == 0 {
				return boxEscapes
			}
			for i, arg := range call.Args {
				if arg == x {
					follow(fn.Params[i])
				}
			}
		default:
			return boxEscapes
		}
		if usage == boxEscapes {
			break
		}
	}
	return usage
}

// A test can use reflect.ValueOf(setup).Pointer() as a key without
// calling the setup. Every use must stop at the code address.
func pointerOnly(value *ssa.Call) bool {
	for _, ref := range *value.Referrers() {
		if _, ok := ref.(*ssa.DebugRef); ok {
			continue
		}
		call, ok := ref.(ssa.CallInstruction)
		if !ok {
			return false
		}
		fn := call.Common().StaticCallee()
		if fn == nil || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "reflect" || fn.Name() != "Pointer" {
			return false
		}
	}
	return true
}

// prints reports whether call only formats the argument list x, which holds
// a value of type t, or compares x without calling its methods.
func prints(call *ssa.CallCommon, x ssa.Value, t types.Type) bool {
	pkg, name := "", ""
	if call.IsInvoke() {
		if p := call.Method.Pkg(); p != nil { // error.Error has none
			pkg, name = p.Path(), call.Method.Name()
		}
	} else if fn := call.StaticCallee(); fn != nil && fn.Pkg != nil {
		pkg, name = fn.Pkg.Pkg.Path(), fn.Name()
	}
	if pkg == "reflect" {
		return name == "DeepEqual"
	}
	if _, list := x.Type().Underlying().(*types.Slice); !list {
		return false
	}
	switch pkg {
	case "fmt":
		if name == "Errorf" {
			// The result can wrap an error, whose methods others then call.
			// Even an interface with no methods can hold an error.
			return !types.IsInterface(t) && !types.Implements(t, errorType.Underlying().(*types.Interface))
		}
		return slices.Contains([]string{
			"Append", "Appendf", "Appendln", "Fprint", "Fprintf", "Fprintln",
			"Print", "Printf", "Println", "Sprint", "Sprintf", "Sprintln",
		}, name)
	case "log":
		return slices.Contains([]string{
			"Print", "Printf", "Println", "Fatal", "Fatalf", "Fatalln", "Panic", "Panicf", "Panicln",
		}, name)
	case "testing":
		return slices.Contains([]string{"Error", "Errorf", "Fatal", "Fatalf", "Log", "Logf", "Skip", "Skipf"}, name)
	}
	return false
}

// storedFunction returns the package variable and the function that ins
// stores in it, directly or through a function that only does that with its
// parameter.
func storedFunction(ins ssa.Instruction) (*ssa.Global, *ssa.Function) {
	switch op := ins.(type) {
	case *ssa.Store:
		g, _ := op.Addr.(*ssa.Global)
		fn, _ := op.Val.(*ssa.Function)
		if g != nil {
			return g, fn
		}
	case *ssa.Call:
		callee := op.Call.StaticCallee()
		if callee == nil || len(callee.Params) != 1 {
			break
		}
		fn, _ := op.Call.Args[0].(*ssa.Function)
		var g *ssa.Global
		for _, ref := range *callee.Params[0].Referrers() {
			if _, debug := ref.(*ssa.DebugRef); debug {
				continue
			}
			store, ok := ref.(*ssa.Store)
			if !ok || g != nil {
				return nil, nil
			}
			if g, ok = store.Addr.(*ssa.Global); !ok {
				return nil, nil
			}
		}
		if g != nil {
			return g, fn
		}
	}
	return nil, nil
}

// writtenOutsideInit reports whether a function outside package
// initialization stores to g, takes its address, or calls a helper that
// initialization also uses to write g. The model starts every run from the
// initialized value, so such a write, for example by a test before it runs
// the scenario, would go unseen.
func (a *analysis) writtenOutsideInit(s *initScope, g *ssa.Global, cfg ModelConfig) bool {
	writers := map[*ssa.Function]bool{}
	for changed := true; changed; {
		changed = false
		for _, fn := range s.init {
			if writers[fn] || packageInit(fn) || initFunction(fn) {
				continue
			}
			if len(s.uses[g][fn]) > 0 && !a.onlyReads(s.uses[g][fn], g, ModelConfig{}) || references(fn, writers) {
				writers[fn] = true
				changed = true
			}
		}
	}
	// A caller can invoke a writer without ever naming g.
	if len(writers) != 0 {
		for _, fn := range s.other {
			if references(fn, writers) {
				return true
			}
		}
	}
	for _, fn := range s.otherUsers[g] {
		config := cfg
		if slices.Contains(s.tests, fn) {
			config = ModelConfig{}
		}
		if !a.onlyReads(s.uses[g][fn], g, config) {
			return true
		}
	}
	return false
}

// references reports whether fn names a function in set.
func references(fn *ssa.Function, set map[*ssa.Function]bool) bool {
	if len(set) == 0 {
		return false
	}
	for f := range functionRefs(fn) {
		if set[f] {
			return true
		}
	}
	return false
}

// functionRefs includes indirect uses such as a function passed as an argument.
func functionRefs(fn *ssa.Function) iter.Seq2[*ssa.Function, ssa.Instruction] {
	return func(yield func(*ssa.Function, ssa.Instruction) bool) {
		var args []*ssa.Value
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if _, debug := ins.(*ssa.DebugRef); debug {
					continue
				}
				args = ins.Operands(args[:0])
				for _, arg := range args {
					if arg == nil {
						continue
					}
					if f, ok := (*arg).(*ssa.Function); ok && !yield(f, ins) {
						return
					}
				}
			}
		}
	}
}

// packageInit reports whether fn is the synthesized initializer of a
// package, which assigns its variables. A method can also be named init.
func packageInit(fn *ssa.Function) bool {
	return fn.Name() == "init" && fn.Signature.Recv() == nil
}

// initFunction reports whether fn is an init function that the source
// declares. A function literal inside one extends its name.
func initFunction(fn *ssa.Function) bool {
	return strings.HasPrefix(fn.Name(), "init#") && fn.Parent() == nil
}
