package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// inferLanes accepts only direct uses of a captured slice and loop variable.
// An index expression alone cannot establish ownership across suspensions.
func (v *Executor) inferLanes(first, n int) {
	if v.mode != inSetup || n < 2 || first < 0 || first > len(v.actors)-n {
		panic("invalid actor range in InferLanes")
	}
	group := v.actors[first : first+n]
	root := group[0].frames[0]
	for _, actor := range group {
		if len(actor.frames) != 1 || actor.frames[0].fn != root.fn {
			panic("InferLanes requires a single actor closure")
		}
	}
	var names []string
	var index *ssa.FreeVar
	declared := map[ssa.Value]bool{}
	for j, free := range root.fn.FreeVars {
		ptr, ok := free.Type().(*types.Pointer)
		if !ok {
			continue
		}
		slice, ok := ptr.Elem().Underlying().(*types.Slice)
		if !ok {
			continue
		}
		id := directIndex(free)
		if id == nil {
			panic("InferLanes: " + free.Name() + " must be indexed directly by one captured index")
		}
		if index != nil && id != index {
			panic("InferLanes: slices use different indices")
		}
		index = id
		for i, t := range group {
			f := t.frames[0]
			if f.regs[j] != root.regs[j] || v.Load(f.regs[f.slots[id]]) != int64(i) {
				panic("InferLanes: expected a shared slice and consecutive zero-based indices")
			}
		}
		header := v.values[v.Load(root.regs[j])]
		if len(header) != 3 || header[1] != int64(n) {
			panic(fmt.Sprintf("InferLanes: %s must have %d elements", free.Name(), n))
		}
		v.declareColumn(first, header[0], header[1], width(slice.Elem()), slice.Elem())
		names = append(names, free.Name())
		declared[free] = true
	}
	if index == nil {
		panic("InferLanes: no captured indexed slice")
	}
	for _, use := range uses(index) {
		load, ok := use.(*ssa.UnOp)
		if !ok || load.Op != token.MUL {
			panic("InferLanes: mutable actor index")
		}
		for _, ref := range uses(load) {
			a, ok := ref.(*ssa.IndexAddr)
			if !ok || a.Index != load {
				panic("InferLanes: actor index used outside a slice subscript")
			}
			// An array or a slice reached through a field does not
			// move with the actor.
			if x, ok := a.X.(*ssa.UnOp); !ok || x.Op != token.MUL || !declared[x.X] {
				panic("InferLanes: actor index used outside a declared slice")
			}
		}
	}
	v.indexed.inferred = strings.Join(names, ", ") + " indexed by " + index.Name()
}

// directIndex finds the captured index shared by all direct uses of a slice,
// or returns nil.
func directIndex(slice *ssa.FreeVar) *ssa.FreeVar {
	var id *ssa.FreeVar
	for _, ref := range uses(slice) {
		load, ok := ref.(*ssa.UnOp)
		if !ok || load.Op != token.MUL {
			return nil
		}
		for _, use := range uses(load) {
			a, ok := use.(*ssa.IndexAddr)
			if !ok || a.X != load {
				return nil
			}
			sub, ok := a.Index.(*ssa.UnOp)
			if !ok || sub.Op != token.MUL {
				return nil
			}
			free, ok := sub.X.(*ssa.FreeVar)
			if !ok || id != nil && id != free {
				return nil
			}
			id = free
		}
	}
	return id
}

// uses lists the instructions that consume x, ignoring source-level debug
// references.
func uses(x ssa.Value) []ssa.Instruction {
	var out []ssa.Instruction
	for _, ref := range *x.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); !debug {
			out = append(out, ref)
		}
	}
	return out
}
