package schedtest

import (
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Instantiated functions and debug builds can retain both sides of
// an if whose condition is already a constant.
func reachable(fn *ssa.Function) map[*ssa.BasicBlock]bool {
	live := map[*ssa.BasicBlock]bool{}
	var walk func(*ssa.BasicBlock)
	walk = func(b *ssa.BasicBlock) {
		if live[b] {
			return
		}
		live[b] = true
		if branch, ok := b.Instrs[len(b.Instrs)-1].(*ssa.If); ok {
			if c, ok := branch.Cond.(*ssa.Const); ok {
				if constant.BoolVal(c.Value) {
					walk(b.Succs[0])
				} else {
					walk(b.Succs[1])
				}
				return
			}
		}
		for _, next := range b.Succs {
			walk(next)
		}
	}
	if len(fn.Blocks) > 0 {
		walk(fn.Blocks[0])
	}
	return live
}

// A bound method can be passed as a lazy formatting callback. Its
// receiver is still evaluated. Only skip the body when every use is
// an argument to a known function that never reads that parameter.
func unusedCallback(c *ssa.MakeClosure, root *ssa.Package, cfg ModelConfig) bool {
	for _, use := range *c.Referrers() {
		if _, ok := use.(*ssa.DebugRef); ok {
			continue
		}
		call, ok := use.(*ssa.Call)
		if !ok || call.Call.Value == c {
			return false
		}
		fn := call.Call.StaticCallee()
		if fn != nil && fn.Pkg != nil && len(cfg.Replace) > 0 {
			key, sig := boundary(fn)
			if name, ok := cfg.Replace[key]; ok {
				fn = root.Func(name)
				if fn == nil || !types.Identical(fn.Signature, sig) {
					return false
				}
			}
		}
		buildPackage(fn)
		if fn == nil || len(fn.Blocks) == 0 || intrinsic(fn) != "" {
			return false
		}
		live := reachable(fn)
		for i, arg := range call.Call.Args {
			if arg != c {
				continue
			}
			for _, ref := range *fn.Params[i].Referrers() {
				if _, ok := ref.(*ssa.DebugRef); !ok && live[ref.Block()] {
					if store, ok := ref.(*ssa.Store); ok && unusedLocal(store, live) {
						continue
					}
					return false
				}
			}
		}
	}
	return true
}

// Closure capture can spill the parameter into an otherwise unused local.
func unusedLocal(store *ssa.Store, live map[*ssa.BasicBlock]bool) bool {
	local, ok := store.Addr.(*ssa.Alloc)
	if !ok {
		return false
	}
	for _, ref := range *local.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); !debug && live[ref.Block()] && ref != store {
			return false
		}
	}
	return true
}
