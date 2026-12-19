package schedtest

import (
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// reachable excludes dead branches that survive in SSA after generic
// instantiation or a debug build. It leaves out fn.Recover, which only
// runs when a deferred call recovers a panic. The model does not
// support recovery.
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
		if fn.Recover != nil {
			// A recovered panic resumes here from any block.
			walk(fn.Recover)
		}
	}
	if len(fn.Blocks) > 0 {
		walk(fn.Blocks[0])
	}
	return live
}

// unusedCallback skips a bound callback's body only when all consumers ignore
// the argument. Its receiver still gets evaluated.
func unusedCallback(c *ssa.MakeClosure, root *ssa.Package, cfg ModelConfig) bool {
	lives := map[*ssa.Function]map[*ssa.BasicBlock]bool{}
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
			key, sig := boundary(root.Pkg, fn)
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
		live := lives[fn]
		if live == nil {
			live = reachable(fn)
			lives[fn] = live
		}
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

// unusedLocal recognizes a parameter spilled into an otherwise unused local by
// closure capture.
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
