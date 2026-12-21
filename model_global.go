package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/ssa"
)

// initializer records the package initialization steps the model can reproduce
// for one global.
type initializer struct {
	global   *ssa.Global
	value    *ssa.Const
	channel  *ssa.MakeChan
	table    *ssa.MakeMap // an empty map literal
	closed   bool
	receiver bool
	// mutable keeps the global in a heap cell that the scenario may write.
	mutable bool
}

// global reports whether g has a known identity or a reproducible initial
// value.
func (a *analysis) global(g *ssa.Global, cfg ModelConfig) bool {
	g.Pkg.Build()
	if slices.Contains(cfg.Sentinels, configName(a.root, g.Pkg.Pkg, g.Name())) && types.Identical(g.Type().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
		return true
	}
	if isSentinel(g) {
		fixed, known := a.fixedErrors[g]
		if !known {
			fixed = !a.reassigned(g, cfg)
			if a.fixedErrors == nil {
				a.fixedErrors = map[*ssa.Global]bool{}
			}
			a.fixedErrors[g] = fixed
		}
		return fixed
	}
	for _, init := range a.globals {
		if init.global == g {
			return true
		}
	}
	scope := a.scope(g.Pkg)
	if !scope.ok || a.writtenOutsideInit(scope, g, cfg) {
		return false
	}
	if _, ok := g.Type().(*types.Pointer).Elem().Underlying().(*types.Signature); ok {
		target := functionInitializer(g, scope.init)
		if target == nil {
			return false
		}
		if a.globalFuncs == nil {
			a.globalFuncs = map[*ssa.Global]*ssa.Function{}
		}
		a.globalFuncs[g] = target
		a.globals = append(a.globals, initializer{global: g})
		return true
	}
	init := initializer{global: g}
	for _, fn := range scope.using(g, scope.init) {
		if !init.scan(fn) {
			return false
		}
	}
	if init.channel == nil && init.value == nil && init.table == nil {
		// No initializer writes g, so it keeps its zero value.
		basic, ok := g.Type().(*types.Pointer).Elem().Underlying().(*types.Basic)
		if !ok || basic.Info()&(types.IsBoolean|types.IsInteger|types.IsString) == 0 {
			return false
		}
		init.value = ssa.NewConst(zeroConstant(basic), g.Type().(*types.Pointer).Elem())
	}
	if !a.untouched(init, scope, cfg) {
		return false
	}
	if init.channel != nil || init.table != nil {
		a.hasBacking = true
	}
	a.globals = append(a.globals, init)
	return true
}

// reassigned reports whether initialization or test code can change an error
// variable after its declaration sets it. It reports false for a package
// without source, or with an importer without source, because their code is
// not loaded.
func (a *analysis) reassigned(g *ssa.Global, cfg ModelConfig) bool {
	declared := g.Pkg.Func("init")
	if declared == nil || len(declared.Blocks) == 0 {
		return false
	}
	scope := a.scope(g.Pkg)
	if !scope.ok {
		return false
	}
	for _, fn := range scope.using(g, scope.init) {
		if fn != declared && !a.onlyReads(fn, g, cfg) {
			return true
		}
	}
	for _, block := range declared.Blocks {
		for _, ins := range block.Instrs {
			switch op := ins.(type) {
			case *ssa.DebugRef, *ssa.UnOp:
				continue
			case *ssa.Store:
				if op.Addr == g {
					continue
				}
			}
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg != nil && *arg == g {
					return true
				}
			}
		}
	}
	return !a.untouched(initializer{global: g}, scope, cfg)
}

// mutable reports whether the model can keep g in a heap cell that starts
// each run from its initial value. The initial value must come from a
// constant, an empty map or channel, or the zero value. Like global, it
// rejects g when initialization helpers write it, and when a test
// function writes it, directly or through a helper, since the scenario
// would then expect a value the model does not reproduce.
func (a *analysis) mutable(g *ssa.Global, cfg ModelConfig) bool {
	for _, init := range a.globals {
		if init.global == g {
			return init.mutable
		}
	}
	scope := a.scope(g.Pkg)
	if !scope.ok {
		return false
	}
	init := initializer{global: g, mutable: true}
	var helpers []*ssa.Function
	for _, fn := range scope.using(g, scope.init) {
		if !packageInit(fn) && !initFunction(fn) {
			helpers = append(helpers, fn)
		} else if !init.scan(fn) {
			return false
		}
	}
	for _, fn := range helpers {
		if !a.onlyReads(fn, g, cfg) || !init.keepsContent(fn) {
			return false
		}
	}
	if !a.untouched(init, scope, cfg) {
		return false
	}
	if init.channel != nil || init.table != nil {
		a.hasBacking = true
	}
	a.globals = append(a.globals, init)
	return true
}

// untouched reports whether the initial value of a global survives until a
// scenario starts: neither test code nor a method that initialization calls
// through an interface writes the variable, or fills the map or channel it
// starts with.
func (a *analysis) untouched(init initializer, s *initScope, cfg ModelConfig) bool {
	for _, fn := range s.using(init.global, slices.Concat(s.indirect, s.tests)) {
		if !a.onlyReads(fn, init.global, cfg) || !init.keepsContent(fn) {
			return false
		}
	}
	return true
}

// keepsContent reports whether fn leaves the map or channel that the global
// starts with as it is. Other initial values refer to no memory.
func (init *initializer) keepsContent(fn *ssa.Function) bool {
	if init.channel == nil && init.table == nil {
		return true
	}
	seen := map[ssa.Value]bool{}
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if load, ok := ins.(*ssa.UnOp); ok && load.X == init.global && !readsContent(load, seen) {
				return false
			}
		}
	}
	return true
}

// readsContent reports whether every use of a map or channel x only reads
// it. Passing x to a function counts when the function only reads it. A
// use that lets x escape does not count.
func readsContent(x ssa.Value, seen map[ssa.Value]bool) bool {
	if seen[x] {
		return true
	}
	seen[x] = true
	for _, ref := range *x.Referrers() {
		switch use := ref.(type) {
		case *ssa.DebugRef, *ssa.Lookup, *ssa.Range, *ssa.BinOp, *ssa.UnOp:
			// A receive leaves a channel that starts empty as it is.
		case *ssa.Phi:
			if !readsContent(use, seen) {
				return false
			}
		case *ssa.ChangeType:
			if !readsContent(use, seen) {
				return false
			}
		case *ssa.Select:
			for _, state := range use.States {
				if state.Send == x || state.Chan == x && state.Dir == types.SendOnly {
					return false
				}
			}
		case ssa.CallInstruction:
			call := use.Common()
			if b, ok := call.Value.(*ssa.Builtin); ok {
				if b.Name() != "len" && b.Name() != "cap" {
					return false
				}
				continue
			}
			fn := call.StaticCallee()
			buildPackage(fn)
			if fn == nil || len(fn.Blocks) == 0 {
				return false
			}
			for i, arg := range call.Args {
				if arg == x && !readsContent(fn.Params[i], seen) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// testCode returns the functions that test, benchmark, fuzz and example
// functions in scope, or main in a program, can run outside a scenario:
// everything they name, the methods of the values they convert to
// interfaces, and those methods of values boxed by initialization that they
// can call, except functions that take a *Scenario and what only those name.
func (s *initScope) testCode() []*ssa.Function {
	var roots []*ssa.Function
	for _, fn := range s.other {
		if fn.Parent() == nil && fn.Signature.Recv() == nil && testEntry(fn) {
			roots = append(roots, fn)
		}
	}
	direct, indirect, _ := s.reach(roots, takesScenario, true)
	return slices.Concat(direct, indirect)
}

// testEntry reports whether the go test runner can call a top-level
// function. It applies the rule of go test, which accepts TestFill and
// Test_fill in a test file, but not Testdata. In a binary that go test did
// not build, only main runs.
func testEntry(fn *ssa.Function) bool {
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

// takesScenario reports whether fn has a *Scenario parameter, as the
// scenario functions passed to Compile and Check do.
func takesScenario(fn *ssa.Function) bool {
	for param := range fn.Signature.Params().Variables() {
		if ptr, ok := param.Type().(*types.Pointer); ok && special(ptr.Elem()) == "github.com/loov/schedtest.Scenario" {
			return true
		}
	}
	return false
}

// scan checks the uses of the global in one function that package
// initialization can run.
func (init *initializer) scan(fn *ssa.Function) bool {
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg != nil && *arg == init.global && !init.accept(fn, ins) {
					return false
				}
			}
		}
	}
	return true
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
	// other holds every remaining function of those packages.
	other []*ssa.Function
	// tests holds the code test functions run, see testCode.
	tests []*ssa.Function
	// uses holds the functions above that name each global, so that a check
	// of one global does not read the others.
	uses map[*ssa.Global]map[*ssa.Function]bool
	// ok is false when an initializer has no body to check.
	ok bool
}

// scopes holds the initScopes of one program. They depend only on its
// source, so every analysis of the program can share them.
type scopes struct {
	mu       sync.Mutex
	packages map[*ssa.Package]*initScope
}

// programScopes keeps the scopes of the programs that stay in the packages
// cache for the life of the process.
var programScopes sync.Map // *ssa.Program → *scopes

// scope returns the initScope of pkg, computing it once per program in the
// packages cache and once per analysis of any other program.
func (a *analysis) scope(pkg *ssa.Package) *initScope {
	if a.scopes == nil {
		if shared, ok := programScopes.Load(pkg.Prog); ok {
			a.scopes = shared.(*scopes)
		} else {
			a.scopes = &scopes{}
		}
	}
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
	s := &initScope{ok: true}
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
	// The walk crosses packages, so it needs every body up front.
	var roots []*ssa.Function
	for p := range pkgs {
		p.Build()
		init := p.Func("init")
		if init == nil || len(init.Blocks) == 0 {
			s.ok = false
			return s
		}
		roots = append(roots, init)
	}
	s.init, s.indirect, s.boxed = s.reach(roots, func(*ssa.Function) bool { return false }, false)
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

	s.uses = map[*ssa.Global]map[*ssa.Function]bool{}
	for _, fn := range slices.Concat(s.init, s.indirect, s.other, s.tests) {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				var args [4]*ssa.Value
				for _, arg := range ins.Operands(args[:0]) {
					if arg == nil {
						continue
					}
					if g, ok := (*arg).(*ssa.Global); ok {
						if s.uses[g] == nil {
							s.uses[g] = map[*ssa.Function]bool{}
						}
						s.uses[g][fn] = true
					}
				}
			}
		}
	}
	return s
}

// using returns the functions in fns that name g.
func (s *initScope) using(g *ssa.Global, fns []*ssa.Function) []*ssa.Function {
	var found []*ssa.Function
	for _, fn := range fns {
		if s.uses[g][fn] {
			found = append(found, fn)
		}
	}
	return found
}

// boxedMethod is a method of a value that code converts to an interface.
type boxedMethod struct {
	prog *ssa.Program
	sel  *types.Selection
}

// reach returns the functions that roots name, directly or through other
// functions, and those they reach through interfaces. The second list holds
// methods that the code can call on the values it converts to interfaces
// and on those in s.boxed, and what those methods name in turn. The last
// result lists all methods of the values the code converts. It leaves out
// functions for which skip returns true.
//
// A method counts when an interface call in the code uses its name. Test
// code can also hand a value to a library such as net/http, whose calls are
// not visible. So with test set, every method of a value that the code
// converts counts. So does every method of an interface value that the code
// reads or gets from a call, and the methods that fmt looks for.
func (s *initScope) reach(roots []*ssa.Function, skip func(*ssa.Function) bool, test bool) (direct, indirect []*ssa.Function, boxed []boxedMethod) {
	var list []*ssa.Function
	seen := map[*ssa.Function]bool{}
	add := func(fn *ssa.Function) {
		if fn == nil || seen[fn] || skip(fn) {
			return
		}
		owner := fn.Pkg
		if fn.Origin() != nil {
			owner = fn.Origin().Pkg
		}
		// Generic instances, wrappers and thunks have no package; follow
		// them to the functions they call.
		if owner != nil && !s.imports[owner.Pkg] {
			return
		}
		seen[fn] = true
		list = append(list, fn)
	}
	for _, fn := range roots {
		add(fn)
	}
	called := map[string]bool{}
	if test {
		for _, name := range []string{"Error", "Format", "GoString", "String"} {
			called[name] = true
		}
	}
	converted := map[types.Type]bool{}
	named := 0
	for next := 0; next < len(list); {
		for ; next < len(list); next++ {
			for _, block := range list[next].Blocks {
				for _, ins := range block.Instrs {
					if call, ok := ins.(ssa.CallInstruction); ok && call.Common().IsInvoke() {
						called[call.Common().Method.Name()] = true
					}
					if box, ok := ins.(*ssa.MakeInterface); ok {
						if t := box.X.Type(); !converted[t] {
							converted[t] = true
							for sel := range types.NewMethodSet(t).Methods() {
								if s.imports[sel.Obj().Pkg()] {
									boxed = append(boxed, boxedMethod{box.Parent().Prog, sel})
								}
							}
						}
					} else if x, ok := ins.(ssa.Value); ok && test {
						if t, ok := x.Type().Underlying().(*types.Interface); ok {
							for method := range t.Methods() {
								called[method.Name()] = true
							}
						}
					}
					var args [4]*ssa.Value
					for _, arg := range ins.Operands(args[:0]) {
						if arg == nil {
							continue
						}
						if fn, ok := (*arg).(*ssa.Function); ok {
							add(fn)
						}
					}
				}
			}
		}
		if named == 0 {
			named = len(list)
		}
		for _, m := range boxed {
			if test || called[m.sel.Obj().Name()] {
				add(m.prog.MethodValue(m.sel))
			}
		}
		for _, m := range s.boxed {
			if called[m.sel.Obj().Name()] {
				add(m.prog.MethodValue(m.sel))
			}
		}
	}
	return list[:named:named], list[named:], boxed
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
			if s.uses[g][fn] && !a.onlyReads(fn, g, cfg) || references(fn, writers) {
				writers[fn] = true
				changed = true
			}
		}
	}
	for _, fn := range s.other {
		if s.uses[g][fn] && !a.onlyReads(fn, g, cfg) || references(fn, writers) {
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
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg == nil {
					continue
				}
				if f, ok := (*arg).(*ssa.Function); ok && set[f] {
					return true
				}
			}
		}
	}
	return false
}

// onlyReads reports whether fn uses g only to load its value or as the
// receiver of a replaced method.
func (a *analysis) onlyReads(fn *ssa.Function, g *ssa.Global, cfg ModelConfig) bool {
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			if load, ok := ins.(*ssa.UnOp); ok && load.Op == token.MUL || a.replacedCall(ins, g, cfg) {
				continue
			}
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg != nil && *arg == g {
					return false
				}
			}
		}
	}
	return true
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

// zeroConstant returns the zero value of a boolean, integer or string type.
func zeroConstant(t *types.Basic) constant.Value {
	switch {
	case t.Info()&types.IsBoolean != 0:
		return constant.MakeBool(false)
	case t.Info()&types.IsString != 0:
		return constant.MakeString("")
	}
	return constant.MakeInt64(0)
}

// accept checks one use of the global and records any store or close it
// permits.
func (init *initializer) accept(fn *ssa.Function, ins ssa.Instruction) bool {
	switch op := ins.(type) {
	case *ssa.Store:
		if !packageInit(fn) || op.Addr != init.global || init.channel != nil || init.value != nil || init.table != nil {
			return false
		}
		switch x := op.Val.(type) {
		case *ssa.Const:
			basic, ok := x.Type().Underlying().(*types.Basic)
			if !ok || basic.Info()&(types.IsBoolean|types.IsInteger|types.IsString) == 0 {
				return false
			}
			init.value = x
		case *ssa.MakeChan:
			if _, ok := x.Size.(*ssa.Const); !ok {
				return false
			}
			init.channel = x
		case *ssa.MakeMap:
			// Entries of a map literal are stored after the make.
			if keyKinds(x.Type().Underlying().(*types.Map).Key()) == nil || slices.ContainsFunc(*x.Referrers(), func(ref ssa.Instruction) bool {
				_, debug := ref.(*ssa.DebugRef)
				return !debug && ref != op
			}) {
				return false
			}
			init.table = x
		default:
			return false
		}
		return true
	case *ssa.UnOp:
		if op.Op != token.MUL || !initFunction(fn) || len(fn.Blocks) != 1 || init.closed {
			return false
		}
		for _, ref := range *op.Referrers() {
			if _, debug := ref.(*ssa.DebugRef); debug {
				continue
			}
			call, ok := ref.(*ssa.Call)
			if !ok {
				return false
			}
			b, ok := call.Call.Value.(*ssa.Builtin)
			if !ok || b.Name() != "close" || init.closed {
				return false
			}
			init.closed = true
		}
		return init.closed
	}
	return false
}

// initGlobals recreates accepted package initializers in the scenario's own
// memory.
func (v *Executor) initGlobals() {
	if len(v.globals) == 0 {
		return
	}
	v.globalValues = map[*ssa.Global]int64{}
	for _, init := range v.globals {
		if _, ok := v.pools[init.global]; ok {
			v.globalValues[init.global] = v.allocate(1, types.Universe.Lookup("any").Type())
		} else if fn := v.globalFuncs[init.global]; fn != nil {
			v.globalValues[init.global] = v.pack(v.function(fn).id)
		} else if init.mutable {
			elem := init.global.Type().(*types.Pointer).Elem()
			addr := v.allocate(width(elem), elem)
			v.labels[addr] = init.global.Name()
			if init.value != nil || init.channel != nil || init.table != nil {
				v.Store(addr, v.initialValue(init))
			}
			if v.receivers == nil {
				v.receivers = map[*ssa.Global]int64{}
			}
			v.receivers[init.global] = addr
		} else if init.channel != nil || init.table != nil {
			v.globalValues[init.global] = v.initialValue(init)
		} else {
			v.globalValues[init.global] = v.constant(init.value)
			if init.receiver {
				if v.receivers == nil {
					v.receivers = map[*ssa.Global]int64{}
				}
				addr := v.allocate(1, init.value.Type())
				v.Store(addr, v.globalValues[init.global])
				v.receivers[init.global] = addr
				if v.receiverWords == nil {
					v.receiverWords = map[int64]bool{}
				}
				v.receiverWords[addr] = true
			}
		}
	}
}

// initialValue creates the value a constant, channel or map initializer
// assigns.
func (v *Executor) initialValue(init initializer) int64 {
	switch {
	case init.channel != nil:
		ch := init.channel
		addr := v.channel(v.constant(ch.Size.(*ssa.Const)), ch.Type().Underlying().(*types.Chan).Elem())
		if init.closed {
			v.closeChannel(addr)
		}
		return addr
	case init.table != nil:
		return v.mapStore(init.table.Type().Underlying().(*types.Map))
	}
	return v.constant(init.value)
}

// functionInitializer resolves a function assigned directly or registered by
// an unconditional one-argument setter call during package initialization.
// Any other use of g in initialization code, apart from calling it, makes
// the initial value unknown.
func functionInitializer(g *ssa.Global, fns []*ssa.Function) *ssa.Function {
	setters := map[*ssa.Function]bool{}
	for _, fn := range fns {
		if setter(fn, g) {
			setters[fn] = true
		}
	}
	var result *ssa.Function
	assign := func(fn *ssa.Function, value ssa.Value) bool {
		target, ok := value.(*ssa.Function)
		unconditional := packageInit(fn) || initFunction(fn) && len(fn.Blocks) == 1
		if !ok || result != nil || !unconditional {
			return false
		}
		result = target
		return true
	}
	for _, fn := range fns {
		if setters[fn] {
			continue
		}
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				switch op := ins.(type) {
				case *ssa.DebugRef:
					continue
				case *ssa.Store:
					if op.Addr == g {
						if !assign(fn, op.Val) {
							return nil
						}
						continue
					}
				case *ssa.UnOp:
					if op.X == g && op.Op == token.MUL {
						continue
					}
				case *ssa.Call:
					if callee := op.Call.StaticCallee(); setters[callee] && op.Call.Value == callee {
						if !assign(fn, op.Call.Args[0]) {
							return nil
						}
						continue
					}
				}
				var args [4]*ssa.Value
				for _, arg := range ins.Operands(args[:0]) {
					if arg == nil {
						continue
					}
					if f, ok := (*arg).(*ssa.Function); *arg == g || ok && setters[f] {
						return nil
					}
				}
			}
		}
	}
	return result
}

// setter reports whether fn only stores its single parameter in g.
func setter(fn *ssa.Function, g *ssa.Global) bool {
	if len(fn.Blocks) != 1 || len(fn.Params) != 1 {
		return false
	}
	found := false
	for _, ins := range fn.Blocks[0].Instrs {
		if store, ok := ins.(*ssa.Store); ok && store.Addr == g {
			if store.Val != fn.Params[0] {
				return false
			}
			found = true
			continue
		}
		var args [4]*ssa.Value
		for _, arg := range ins.Operands(args[:0]) {
			if arg != nil && *arg == g {
				return false
			}
		}
	}
	return found
}

// replacedReceiver checks whether a replacement can use the stable address of
// a constant-initialized receiver. Writes through aliases make this unsafe.
func (a *analysis) replacedReceiver(ins ssa.Instruction, g *ssa.Global, cfg ModelConfig) bool {
	if !a.replacedCall(ins, g, cfg) || !a.global(g, cfg) {
		return false
	}
	for i, init := range a.globals {
		if init.global == g && init.value != nil {
			a.globals[i].receiver = true
			return true
		}
	}
	return false
}

// replacedCall reports whether ins calls a replaced method with g as its
// receiver.
func (a *analysis) replacedCall(ins ssa.Instruction, g *ssa.Global, cfg ModelConfig) bool {
	c, ok := ins.(*ssa.Call)
	if !ok || len(c.Call.Args) == 0 || c.Call.Args[0] != g {
		return false
	}
	fn := c.Call.StaticCallee()
	if fn == nil || fn.Signature.Recv() == nil {
		return false
	}
	key, _ := boundary(a.root, fn)
	return cfg.Replace[key] != ""
}
