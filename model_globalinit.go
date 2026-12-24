package schedtest

import (
	"go/types"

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
			if init.hasValue() {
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
