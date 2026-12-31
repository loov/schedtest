package schedtest

import (
	"go/token"
	"go/types"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// The SSA builder prefixes package initialization with calls to imported
// initializers. Their globals are already handled by the normal loader.
func (a *analysis) importInit(fn *ssa.Function, ins ssa.Instruction) bool {
	if fn != a.pkgInit {
		return false
	}
	call, ok := ins.(*ssa.Call)
	if !ok {
		return false
	}
	target := call.Call.StaticCallee()
	return target != nil && target.Pkg != nil && target.Pkg != fn.Pkg && target == target.Pkg.Func("init")
}

// initGlobals recreates accepted package initializers in the scenario's own
// memory.
func (v *executor) initGlobals() {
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
			addr := v.allocateGlobal(init, elem)
			v.labels[addr] = init.global.Name()
			if init.hasValue() {
				v.Store(addr, v.initialValue(init))
			}
			if v.receivers == nil {
				v.receivers = map[*ssa.Global]int64{}
			}
			v.receivers[init.global] = addr
		} else {
			v.globalValues[init.global] = v.initialValue(init)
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

// A large scalar array can use the same sparse storage as slice backing
// memory. Loading the whole array as one value still obeys the value limit.
func (v *executor) allocateGlobal(init initializer, t types.Type) int64 {
	if a := sparseGlobal(t); a != nil {
		addr := v.allocate(a.Len(), a.Elem())
		for _, e := range init.array {
			v.Store(addr+e.index, v.constant(e.value))
		}
		return addr
	}
	return v.allocate(width(t), t)
}

func sparseGlobal(t types.Type) *types.Array {
	if a, ok := t.Underlying().(*types.Array); ok && a.Len() > maxWords {
		if b, ok := a.Elem().Underlying().(*types.Basic); ok && b.Kind() != types.UnsafePointer {
			return a
		}
	}
	return nil
}

type arrayElement struct {
	index int64
	value *ssa.Const
}

// SSA builds array literals on the stack and then copies the entire
// array. Fold a leading constant literal into the fresh, zeroed global
// before running any code that could observe or change it.
func (a *analysis) planArray(init *initializer) {
	g, fn := init.global, a.pkgInit
	if fn == nil || len(fn.Blocks[0].Succs) != 2 {
		return
	}
	block := fn.Blocks[0].Succs[1]
	if !unconditionalInit(block) {
		return
	}
	var code []ssa.Instruction
	for _, ins := range block.Instrs {
		if _, debug := ins.(*ssa.DebugRef); debug || a.importInit(fn, ins) || a.preinitialized[ins] {
			continue
		}
		if store, ok := ins.(*ssa.Store); ok && store.Addr == fn.Pkg.Var("init$guard") {
			continue
		}
		code = append(code, ins)
	}
	if len(code) < 3 {
		return
	}
	tmp, ok := code[0].(*ssa.Alloc)
	if !ok || !types.Identical(tmp.Type(), g.Type()) {
		return
	}
	for i := 1; i+1 < len(code); i += 2 {
		store, ok := code[i+1].(*ssa.Store)
		if !ok {
			return
		}
		switch x := code[i].(type) {
		case *ssa.IndexAddr:
			_, index := x.Index.(*ssa.Const)
			_, value := store.Val.(*ssa.Const)
			if x.X != tmp || store.Addr != x || !index || !value || len(flow.Uses(x)) != 1 {
				return
			}
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != tmp || store.Addr != g || store.Val != x || len(flow.Uses(x)) != 1 || len(flow.Uses(tmp)) != i/2+1 {
				return
			}
			if a.preinitialized == nil {
				a.preinitialized = make(map[ssa.Instruction]bool)
			}
			for _, ins := range code[:i+2] {
				a.preinitialized[ins] = true
			}
			for j := 1; j < i; j += 2 {
				index := code[j].(*ssa.IndexAddr).Index.(*ssa.Const)
				init.array = append(init.array, arrayElement{index.Int64(), code[j+1].(*ssa.Store).Val.(*ssa.Const)})
			}
			return
		default:
			return
		}
	}
}

// initialValue creates the value assigned by a package initializer.
func (v *executor) initialValue(init initializer) int64 {
	switch {
	case init.box != nil:
		return v.boxed(init.box)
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
