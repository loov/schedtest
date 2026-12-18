package schedtest

import (
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// initializer records the package initialization steps the model can reproduce
// for one global.
type initializer struct {
	global   *ssa.Global
	value    *ssa.Const
	channel  *ssa.MakeChan
	closed   bool
	receiver bool
}

// global reports whether g has a known identity or a reproducible initial
// value.
func (a *analysis) global(g *ssa.Global, cfg ModelConfig) bool {
	g.Pkg.Build()
	if isSentinel(g) || (slices.Contains(cfg.Sentinels, configName(a.root, g.Pkg.Pkg, g.Name())) && types.Identical(g.Type().(*types.Pointer).Elem(), types.Universe.Lookup("error").Type())) {
		return true
	}
	for _, init := range a.globals {
		if init.global == g {
			return true
		}
	}
	if _, ok := g.Type().(*types.Pointer).Elem().Underlying().(*types.Signature); ok {
		target := functionInitializer(g)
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
	if !init.scan(g.Pkg.Func("init"), map[*ssa.Function]bool{}) || (init.channel == nil && init.value == nil) {
		return false
	}
	if init.channel != nil {
		a.hasBacking = true
	}
	a.globals = append(a.globals, init)
	return true
}

// scan allows a direct initializer and an optional unconditional close. A
// helper with access to the global could change its initial value.
func (init *initializer) scan(fn *ssa.Function, seen map[*ssa.Function]bool) bool {
	if fn == nil || seen[fn] {
		return true
	}
	seen[fn] = true
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			var args [4]*ssa.Value
			for _, arg := range ins.Operands(args[:0]) {
				if arg == nil {
					continue
				}
				if helper, ok := (*arg).(*ssa.Function); ok && helper.Pkg == fn.Pkg && !init.scan(helper, seen) {
					return false
				}
				if *arg == init.global && !init.accept(fn, ins) {
					return false
				}
			}
		}
	}
	return true
}

// accept checks one use of the global and records any store or close it
// permits.
func (init *initializer) accept(fn *ssa.Function, ins ssa.Instruction) bool {
	switch op := ins.(type) {
	case *ssa.Store:
		if fn.Name() != "init" || op.Addr != init.global || init.channel != nil || init.value != nil {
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
		default:
			return false
		}
		return true
	case *ssa.UnOp:
		if op.Op != token.MUL || !strings.HasPrefix(fn.Name(), "init#") || len(fn.Blocks) != 1 || init.closed {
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
		} else if ch := init.channel; ch != nil {
			addr := v.channel(v.constant(ch.Size.(*ssa.Const)), ch.Type().Underlying().(*types.Chan).Elem())
			if init.closed {
				v.closeChannel(addr)
			}
			v.globalValues[init.global] = addr
		} else {
			v.globalValues[init.global] = v.constant(init.value)
			if init.receiver {
				if v.receivers == nil {
					v.receivers = map[*ssa.Global]int64{}
				}
				addr := v.allocate(1, init.value.Type())
				v.Store(addr, v.globalValues[init.global])
				v.receivers[init.global] = addr
			}
		}
	}
}

// functionInitializer resolves a function assigned directly or registered by
// an unconditional one-argument call during package initialization.
func functionInitializer(g *ssa.Global) *ssa.Function {
	var result *ssa.Function
	for _, pkg := range g.Pkg.Prog.AllPackages() {
		if pkg.Func("init") == nil {
			continue
		}
		for name, member := range pkg.Members {
			fn, ok := member.(*ssa.Function)
			if !ok || name != "init" && !strings.HasPrefix(name, "init#") {
				continue
			}
			for _, block := range fn.Blocks {
				for _, ins := range block.Instrs {
					var value ssa.Value
					switch op := ins.(type) {
					case *ssa.Store:
						if op.Addr == g {
							value = op.Val
						}
					case *ssa.Call:
						setter := op.Call.StaticCallee()
						if setter == nil || setter.Pkg != g.Pkg || len(setter.Blocks) != 1 || len(setter.Params) != 1 || len(op.Call.Args) != 1 {
							continue
						}
						for _, instr := range setter.Blocks[0].Instrs {
							if store, ok := instr.(*ssa.Store); ok && store.Addr == g && store.Val == setter.Params[0] {
								value = op.Call.Args[0]
							}
						}
					}
					if value == nil {
						continue
					}
					target, ok := value.(*ssa.Function)
					if !ok || result != nil || name != "init" && len(fn.Blocks) != 1 {
						return nil
					}
					result = target
				}
			}
		}
	}
	return result
}

// replacedReceiver checks whether a replacement can use the stable address of
// a constant-initialized receiver. Writes through aliases make this unsafe.
func (a *analysis) replacedReceiver(ins ssa.Instruction, g *ssa.Global, cfg ModelConfig) bool {
	c, ok := ins.(*ssa.Call)
	if !ok || len(c.Call.Args) == 0 || c.Call.Args[0] != g {
		return false
	}
	fn := c.Call.StaticCallee()
	if fn == nil || fn.Signature.Recv() == nil {
		return false
	}
	key, _ := boundary(a.root, fn)
	if cfg.Replace[key] == "" || !a.global(g, cfg) {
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
