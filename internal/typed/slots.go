package typed

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Only the group can observe this array. The actor scan still has to
// prove that each member publishes and reads its own allocation.
func (s *initializer) slotArray(a *ssa.Alloc, t types.Type) bool {
	array, ok := t.Underlying().(*types.Array)
	if !ok {
		return false
	}
	ptr, ok := array.Elem().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) {
		return false
	}
	lit, ok := singleUser(a).(*ssa.MakeClosure)
	if !ok {
		return false
	}
	call, ok := singleUser(lit).(*ssa.Call)
	if !ok || call.Call.StaticCallee() == nil || call.Call.StaticCallee().Object() != s.group {
		return false
	}
	if s.slots == nil {
		s.slots = map[*ssa.FreeVar]int64{}
	}
	i := slices.Index(lit.Bindings, ssa.Value(a))
	s.slots[lit.Fn.(*ssa.Function).FreeVars[i]] = array.Len()
	s.cells[a] = &cell{typ: t}
	return true
}

// A pointer written once before every load is an alias for the
// actor's own scalar. Keep the scheduling points of the pointer
// accesses even though there is no shared pointer in the snapshot.
func (c *compiler) privateSlots(base *ssa.FreeVar, n int64) bool {
	if !c.actors[base.Parent()] || int64(len(c.entries)) > n {
		return false
	}
	var write *ssa.Store
	var loads []*ssa.UnOp
	var addresses []*ssa.IndexAddr
	for _, ins := range *base.Referrers() {
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		addr, ok := ins.(*ssa.IndexAddr)
		if !ok || addr.X != base {
			return false
		}
		index, ok := addr.Index.(*ssa.Call)
		if !ok || index.Call.StaticCallee() == nil || index.Call.StaticCallee().Object() != c.index || index.Call.Args[0] != base.Parent().Params[0] {
			return false
		}
		addresses = append(addresses, addr)
		for _, use := range *addr.Referrers() {
			switch x := use.(type) {
			case *ssa.DebugRef:
			case *ssa.Store:
				if write != nil || x.Addr != addr {
					return false
				}
				write = x
			case *ssa.UnOp:
				if x.Op != token.MUL || !elementUses(x) {
					return false
				}
				loads = append(loads, x)
			default:
				return false
			}
		}
	}
	if write == nil || len(c.code(write.Block())) == 0 || !singleVisit(write.Block()) {
		return false
	}
	alloc, ok := write.Val.(*ssa.Alloc)
	if !ok || !alloc.Heap || singleUser(alloc) != write {
		return false
	}
	for _, read := range loads {
		if !c.before(write, read) {
			return false
		}
	}
	if !c.actorLocal(alloc) {
		return false
	}
	for _, addr := range addresses {
		c.cells[addr] = &cell{target: c.cells[alloc]}
		c.omit[addr] = true
	}
	c.omit[write] = true
	c.access(write, "write")
	return true
}
