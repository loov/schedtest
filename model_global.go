package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// initializer records the package initialization steps the model can reproduce
// for one global.
type initializer struct {
	array    []arrayElement
	global   *ssa.Global
	value    *ssa.Const
	box      *ssa.MakeInterface
	channel  *ssa.MakeChan
	table    *ssa.MakeMap // an empty map literal
	closed   bool
	receiver bool
	// mutable keeps the global in a heap cell that the scenario may write.
	mutable bool
}

// hasValue reports whether the initializer supplies a value that the
// model can store in a heap cell.
func (init *initializer) hasValue() bool {
	return init.value != nil || init.box != nil || init.channel != nil || init.table != nil
}

// preset explains why the value that g starts with is not in the source, or
// returns an empty string.
func preset(g *ssa.Global) string {
	if g.Pkg.Members[presetMember+g.Name()] != nil {
		return "a go:embed or go:linkname directive sets it"
	}
	if types.Identical(g.Type().(*types.Pointer).Elem(), types.Typ[types.String]) && gosource.LinkerSets(g.Pkg.Pkg.Path()+"."+g.Name()) {
		return "-ldflags=-X sets it"
	}
	// go test compiles a main package under its import path.
	if g.Pkg.Pkg.Name() == "main" && !testing.Testing() && gosource.LinkerSets("main."+g.Name()) {
		return "-ldflags=-X sets it"
	}
	return ""
}

// global reports whether g has a known identity or a reproducible initial
// value.
func (a *analysis) global(g *ssa.Global, cfg ModelConfig) bool {
	g.Pkg.Build()
	if slices.Contains(cfg.Sentinels, configName(a.root, g.Pkg.Pkg, g.Name())) && types.Identical(g.Type().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type()) {
		a.usesSentinel = true
		a.sentinelValue(g)
		return true
	}
	if fixed, known := a.fixedErrors[g]; known {
		return fixed
	}
	if a.isSentinel(g) {
		fixed := !a.reassigned(g)
		if a.fixedErrors == nil {
			a.fixedErrors = map[*ssa.Global]bool{}
		}
		a.fixedErrors[g] = fixed
		a.sentinelValue(g)
		return fixed
	}
	for _, init := range a.globals {
		if init.global == g {
			return true
		}
	}
	scope := a.scope(g.Pkg)
	// Like io.EOF, io.Discard is also imported by packages without
	// source. Check its declaration and reject writes in loaded code.
	discard := g.Pkg.Pkg.Path() == "io" && g.Name() == "Discard"
	if !scope.ok && !discard || a.writtenOutsideInit(scope, g, cfg) {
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
	for _, fn := range scope.initUsers[g] {
		uses := scope.uses[g][fn]
		if !init.scan(fn, uses) {
			return false
		}
	}
	if discard && init.box == nil {
		return false
	}
	if !init.hasValue() {
		// No initializer writes g, so it keeps its zero value.
		basic, ok := g.Type().(*types.Pointer).Elem().Underlying().(*types.Basic)
		if !ok || basic.Info()&(types.IsBoolean|types.IsNumeric|types.IsString) == 0 {
			return false
		}
		init.value = ssa.NewConst(zeroConstant(basic), g.Type().(*types.Pointer).Elem())
	}
	if a.changedBy(init, scope) != nil {
		return false
	}
	a.recordGlobal(init)
	return true
}

// reassigned reports whether initialization or test code can change an error
// variable after its declaration sets it. Even without source for the
// declaration, loaded importers can assign the variable.
func (a *analysis) reassigned(g *ssa.Global) bool {
	declared := g.Pkg.Func("init")
	scope := a.scope(g.Pkg)
	for _, fn := range scope.initUsers[g] {
		uses := scope.uses[g][fn]
		if fn != declared && !a.onlyReads(uses, g, ModelConfig{}) {
			return true
		}
	}
	for _, ins := range scope.uses[g][declared] {
		switch op := ins.(type) {
		case *ssa.DebugRef, *ssa.UnOp:
			continue
		case *ssa.Store:
			if op.Addr == g {
				continue
			}
		}
		return true
	}
	return a.changedBy(initializer{global: g}, scope) != nil
}

// mutable reports whether the model can keep g in a heap cell that starts
// each run from its initial value. The initial value must come from a
// constant, an empty map or channel, or the zero value. Like global, it
// rejects g when initialization helpers write it, and when a test
// function writes it, directly or through a helper, since the scenario
// would then expect a value the model does not reproduce.
//
// If a function changes g before the scenario, mutable returns it as well.
func (a *analysis) mutable(g *ssa.Global) (ok bool, writer *ssa.Function) {
	for i := range a.globals {
		init := &a.globals[i]
		if init.global == g {
			// A direct load may have validated the initial value before
			// we saw a use of the address. Give both uses the same cell.
			if init.hasValue() {
				init.mutable = true
			}
			return init.mutable, nil
		}
	}
	scope := a.scope(g.Pkg)
	if !scope.ok {
		return false, nil
	}
	init := initializer{global: g, mutable: true}
	known := true
	var helpers []*ssa.Function
	for _, fn := range scope.initUsers[g] {
		uses := scope.uses[g][fn]
		if !packageInit(fn) && !initFunction(fn) {
			helpers = append(helpers, fn)
		} else {
			known = init.scan(fn, uses) && known
		}
	}
	for _, fn := range helpers {
		if !a.onlyReads(scope.uses[g][fn], g, ModelConfig{}) || !init.keepsContent(scope.uses[g][fn]) {
			return false, fn
		}
	}
	if writer := a.changedBy(init, scope); writer != nil || !known {
		return false, writer
	}
	a.recordGlobal(init)
	return true, nil
}

func (a *analysis) recordGlobal(init initializer) {
	if init.box != nil {
		a.box[init.box] = a.table(init.box.X.Type())
	}
	if init.channel != nil || init.table != nil || init.box != nil {
		a.hasBacking = true
	}
	a.globals = append(a.globals, init)
}

// changedBy returns a function that can change the initial value of a global
// before a scenario starts, or nil. It is test code or a method that
// initialization calls through an interface, and it writes the variable, or
// fills the map or channel that the variable starts with.
func (a *analysis) changedBy(init initializer, s *initScope) *ssa.Function {
	for _, fn := range s.preRunUsers[init.global] {
		uses := s.uses[init.global][fn]
		if !a.onlyReads(uses, init.global, ModelConfig{}) || !init.keepsContent(uses) {
			return fn
		}
	}
	return nil
}

// keepsContent reports whether a function leaves the initial map or
// channel as it is. Other initial values refer to no memory.
func (init *initializer) keepsContent(uses []ssa.Instruction) bool {
	if init.channel == nil && init.table == nil {
		return true
	}
	seen := map[ssa.Value]bool{}
	for _, ins := range uses {
		if load, ok := ins.(*ssa.UnOp); ok && load.X == init.global && !readsContent(load, seen) {
			return false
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

// scan checks the uses of the global in one function that package
// initialization can run.
func (init *initializer) scan(fn *ssa.Function, uses []ssa.Instruction) bool {
	for _, ins := range uses {
		if _, debug := ins.(*ssa.DebugRef); !debug && !init.accept(fn, ins) {
			return false
		}
	}
	return true
}

// onlyReads reports whether a function uses g only to load its value, or passes its
// address to functions that only load through it. A method that cfg replaces
// counts as well, so pass an empty cfg for code that runs outside the
// model, where the original method runs.
func (a *analysis) onlyReads(uses []ssa.Instruction, g *ssa.Global, cfg ModelConfig) bool {
	for _, ins := range uses {
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		if load, ok := ins.(*ssa.UnOp); ok && load.Op == token.MUL || a.replacedCall(ins, g, cfg) {
			continue
		}
		if call, ok := ins.(*ssa.Call); ok && callReads(&call.Call, g, map[ssa.Value]bool{}) {
			continue
		}
		return false
	}
	return true
}

// callReads reports whether a call only loads through the address ptr that
// it gets as an argument.
func callReads(call *ssa.CallCommon, ptr ssa.Value, seen map[ssa.Value]bool) bool {
	fn := call.StaticCallee()
	buildPackage(fn)
	if fn == nil || len(fn.Blocks) == 0 || call.Value == ptr {
		return false
	}
	for i, arg := range call.Args {
		if arg == ptr && !onlyLoads(fn.Params[i], seen) {
			return false
		}
	}
	return true
}

// onlyLoads reports whether every use of the address ptr loads through it.
// A map or channel that it loads must keep its content.
func onlyLoads(ptr ssa.Value, seen map[ssa.Value]bool) bool {
	if seen[ptr] {
		return true
	}
	seen[ptr] = true
	for _, ref := range *ptr.Referrers() {
		switch use := ref.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			switch use.Type().Underlying().(type) {
			case *types.Map, *types.Chan:
				if !readsContent(use, seen) {
					return false
				}
			}
		case *ssa.FieldAddr:
			if !onlyLoads(use, seen) {
				return false
			}
		case *ssa.IndexAddr:
			if !onlyLoads(use, seen) {
				return false
			}
		case *ssa.Call:
			if !callReads(&use.Call, ptr, seen) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// zeroConstant returns the zero value of a boolean, numeric or string type.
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
		if !packageInit(fn) || op.Addr != init.global || init.hasValue() {
			return false
		}
		switch x := op.Val.(type) {
		case *ssa.Const:
			basic, ok := x.Type().Underlying().(*types.Basic)
			if !ok || basic.Info()&(types.IsBoolean|types.IsNumeric|types.IsString) == 0 {
				return false
			}
			init.value = x
		case *ssa.MakeInterface:
			// io.Discard has no state behind its Writer interface.
			xv, ok := x.X.(*ssa.Const)
			if !ok || !isSpecial(xv.Type(), "io", "discard") {
				return false
			}
			if st, ok := xv.Type().Underlying().(*types.Struct); !ok || st.NumFields() != 0 {
				return false
			}
			init.box = x
		case *ssa.MakeChan:
			if _, ok := x.Size.(*ssa.Const); !ok {
				return false
			}
			init.channel = x
		case *ssa.MakeMap:
			// Entries of a map literal are stored after the make.
			if !validMapKey(x.Type().Underlying().(*types.Map).Key()) || slices.ContainsFunc(*x.Referrers(), func(ref ssa.Instruction) bool {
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

// unconditionalInit reports whether the block runs whenever initialization
// succeeds. In a synthetic package initializer the entry guard jumps straight
// to the return when the package has already run. Every other edge to that
// return must pass through the assignment, even after short-circuiting.
func unconditionalInit(block *ssa.BasicBlock) bool {
	fn := block.Parent()
	if initFunction(fn) {
		return len(fn.Blocks) == 1
	}
	if !packageInit(fn) {
		return false
	}
	entry := fn.Blocks[0]
	if len(entry.Succs) != 2 {
		return false
	}
	branch, ok := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	if !ok {
		return false
	}
	guard, ok := branch.Cond.(*ssa.UnOp)
	if !ok || guard.Op != token.MUL || guard.X != fn.Pkg.Var("init$guard") {
		return false
	}
	done := entry.Succs[0]
	if _, ok := done.Instrs[len(done.Instrs)-1].(*ssa.Return); !ok {
		return false
	}
	for _, pred := range done.Preds {
		if pred != entry && !block.Dominates(pred) {
			return false
		}
	}
	return len(done.Preds) > 1
}

// functionInitializer resolves a function assigned directly or registered by
// an unconditional one-argument setter call during package initialization.
// Any other use of g in initialization code, apart from calling it, makes
// the initial value unknown.
func functionInitializer(g *ssa.Global, fns []*ssa.Function) *ssa.Function {
	var args []*ssa.Value
	setters := map[*ssa.Function]bool{}
	for _, fn := range fns {
		if setter(fn, g) {
			setters[fn] = true
		}
	}
	var result *ssa.Function
	assign := func(block *ssa.BasicBlock, value ssa.Value) bool {
		target, ok := value.(*ssa.Function)
		if !ok || result != nil || !unconditionalInit(block) {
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
						if !assign(block, op.Val) {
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
						if !assign(block, op.Call.Args[0]) {
							return nil
						}
						continue
					}
				}
				args = ins.Operands(args[:0])
				for _, arg := range args {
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
		switch op := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.Store:
			if found || op.Addr != g || op.Val != fn.Params[0] {
				return false
			}
			found = true
		default:
			// A call can overwrite g without taking its address here.
			return false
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
	// Match analyzeSource. Instantiated receivers can have no SSA
	// package, and the replacement map only names declared methods.
	if fn == nil || fn.Pkg == nil || fn.Signature.Recv() == nil || len(cfg.Replace) == 0 {
		return false
	}
	key, _ := boundary(a.root, fn)
	return cfg.Replace[key] != ""
}
