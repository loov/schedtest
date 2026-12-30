package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

// Require a single registration to capture the array. Check which
// elements the actor can access once all registrations are known.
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
		return s.initialSlots(a, array.Len())
	}
	call, ok := singleUser(lit).(*ssa.Call)
	if !ok || call.Call.StaticCallee() == nil || call.Call.StaticCallee().Object() != s.group && call.Call.StaticCallee().Object() != s.start {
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

// A local pointer array whose entries all name the same scalar needs
// one presence bit per entry. No address of an entry can escape.
func (c *compiler) localSlots(a *ssa.Alloc, t *types.Array) bool {
	ptr, ok := t.Elem().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) || a.Heap {
		return false
	}
	for _, user := range *a.Referrers() {
		if _, debug := user.(*ssa.DebugRef); debug {
			continue
		}
		addr, ok := user.(*ssa.IndexAddr)
		if !ok || addr.X != a || !dereferencesOnly(addr) {
			return false
		}
	}
	return true
}

func dereferencesOnly(v ssa.Value) bool {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.Store:
			if x.Addr != v {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != v {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *compiler) slotBacking(addr ssa.Value) *cell {
	if v := c.cells[addr]; v != nil {
		if _, slots := c.slotTargets[v.backing]; slots {
			return v.backing
		}
	}
	return nil
}

func (c *compiler) slotStore(a *cell, x *ssa.Store) bool {
	if k, ok := x.Val.(*ssa.Const); ok && k.IsNil() {
		return true
	}
	v := c.cells[x.Val]
	if v == nil || v.indexValue != nil || v.register != nil || !scalar(v.typ) || c.slotTargets[a] != nil && c.slotTargets[a] != v {
		return false
	}
	c.slotTargets[a] = v
	return true
}

// A nullable reference carries its presence through pauses. Check it
// before the memory gate since nil has no address to schedule.
func (c *compiler) optionalPointer(v ssa.Value, target *cell) bool {
	if target == nil || target.indexValue != nil || target.register != nil || !scalar(target.typ) || !dereferencesOnly(v) {
		return false
	}
	if c.optional == nil {
		c.optional = map[ssa.Value]bool{}
	}
	c.optional[v] = true
	c.cells[v] = target
	c.variable(v)
	return true
}

func (c *compiler) pointerJoin(x *ssa.Phi) bool {
	if _, ok := x.Type().Underlying().(*types.Pointer); !ok {
		return false
	}
	var target *cell
	for _, v := range x.Edges {
		if k, ok := v.(*ssa.Const); ok && k.IsNil() {
			continue
		}
		if c.cells[v] == nil || target != nil && c.cells[v] != target {
			return false
		}
		target = c.cells[v]
	}
	return c.optionalPointer(x, target)
}

func (c *compiler) nilCheck(ins ssa.Instruction) ssa.Value {
	var addr ssa.Value
	switch x := ins.(type) {
	case *ssa.UnOp:
		if x.Op != token.MUL {
			return nil
		}
		addr = x.X
	case *ssa.Store:
		addr = x.Addr
	default:
		return nil
	}
	if c.optional[addr] || c.nullableReference(addr) {
		return addr
	}
	if _, load := addr.(*ssa.UnOp); load && c.nodes.values[addr] != nil {
		return addr
	}
	return nil
}

// An array captured by one actor can store the same cell numbers as
// that actor's registers. Keep zero for a nil pointer. Two addresses
// of one element must name the same slot, even across a pause.
func (c *compiler) referenceSlots(base *ssa.FreeVar, n int64) bool {
	if len(c.entries) != 1 || c.entries[0].fn != base.Parent() {
		return false
	}
	var addresses []*ssa.IndexAddr
	for _, use := range *base.Referrers() {
		if _, debug := use.(*ssa.DebugRef); debug {
			continue
		}
		addr, ok := use.(*ssa.IndexAddr)
		if !ok || addr.X != base || !dereferencesOnly(addr) {
			return false
		}
		i := nonnegative(addr.Index, -1)
		if i < 0 || int64(i) >= n {
			return false
		}
		addresses = append(addresses, addr)
	}
	slots := map[int]*cell{}
	for _, addr := range addresses {
		i := nonnegative(addr.Index, -1)
		if slots[i] == nil {
			slots[i] = c.referenceSlot()
		}
		c.cells[addr] = slots[i]
		c.refs.slots[addr] = true
		c.omit[addr] = true
	}
	return true
}

func (c *compiler) referenceSlot() *cell {
	if c.refs.slots == nil {
		c.refs.slots = map[ssa.Value]bool{}
	}
	v := &cell{typ: types.Typ[types.Int], local: true, field: fmt.Sprintf("local%d", len(c.locals))}
	c.locals = append(c.locals, v)
	return v
}

// A shared pointer array stores one-based cell numbers. Unlike private
// slots, a later read can see an address published by a different actor.
func (c *compiler) sharedSlots(base *ssa.FreeVar, n int64) bool {
	if c.refs.table != nil || n < 1 || n > 64 || !c.actors[base.Parent()] {
		return false
	}
	c.refs.sharedInit()
	for _, use := range *base.Referrers() {
		if _, debug := use.(*ssa.DebugRef); debug {
			continue
		}
		addr, ok := use.(*ssa.IndexAddr)
		if !ok || addr.X != base || !dereferencesOnly(addr) {
			return false
		}
		c.refs.slots[addr] = true
	}
	c.newSlots(base, n, base.Name())
	return true
}

func (c *compiler) newSlots(base ssa.Value, n int64, label string) {
	table := &cell{typ: types.NewArray(types.Typ[types.Int], n), field: fmt.Sprintf("X%d", len(c.shared)), label: label}
	table.initArray(n)
	c.cells[base] = table
	c.shared = append(c.shared, table)
	c.refs.table = table
}

// A constant index shared by actors and checks is an immutable alias
// only if no captured copy can write to that index. Keep mutable entries
// as one-based addresses, including their initial values from setup.
func (s *initializer) initialSlots(a *ssa.Alloc, n int64) bool {
	if s.refs.table != nil || n < 1 || n > 64 {
		return false
	}
	var slots []*ssa.IndexAddr
	for _, use := range *a.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.IndexAddr:
			for _, ref := range *x.Referrers() {
				if _, debug := ref.(*ssa.DebugRef); debug {
					continue
				}
				if write, ok := ref.(*ssa.Store); !ok || write.Addr != x {
					return false
				}
			}
		case *ssa.MakeClosure:
			for i, b := range x.Bindings {
				if b == a {
					uses := slotAddresses(x.Fn.(*ssa.Function).FreeVars[i], n)
					if uses == nil {
						return false
					}
					slots = append(slots, uses...)
				}
			}
		default:
			return false
		}
	}
	if len(slots) == 0 {
		return false
	}
	s.refs.sharedInit()
	s.newSlots(a, n, a.Comment)
	s.mutableSlots = map[*cell]bool{}
	for _, addr := range slots {
		for _, op := range *addr.Referrers() {
			if _, ok := op.(*ssa.Store); ok {
				s.mutableSlots[s.refs.table.member(nonnegative(addr.Index, -1))] = true
			}
		}
	}
	for _, addr := range slots {
		if s.mutableSlots[s.refs.table.member(nonnegative(addr.Index, -1))] {
			s.refs.slots[addr] = true
		}
	}
	return true
}

func slotAddresses(base *ssa.FreeVar, n int64) []*ssa.IndexAddr {
	var slots []*ssa.IndexAddr
	for _, ref := range *base.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug {
			continue
		}
		addr, ok := ref.(*ssa.IndexAddr)
		if !ok || !dereferencesOnly(addr) {
			return nil
		}
		index := nonnegative(addr.Index, -1)
		if index < 0 || int64(index) >= n {
			return nil
		}
		slots = append(slots, addr)
	}
	return slots
}

func (s *initializer) initialPointer(slot, target *cell) bool {
	if target == nil || target.local || !scalar(target.typ) || target.indexValue != nil {
		return false
	}
	base := target
	if target.backing != nil {
		base = target.backing
	}
	if !slices.Contains(s.shared, base) {
		return false
	}
	if s.mutableSlots[slot] {
		slot.input = strconv.Itoa(1 + s.refs.number(target))
	} else {
		slot.target = target
	}
	return true
}

func (c *compiler) tableSlot(v ssa.Value) bool {
	addr, ok := v.(*ssa.IndexAddr)
	return ok && c.refs.table != nil && c.cells[addr.X] == c.refs.table
}

// A nullable reference can be copied to another entry of the same
// table. Calls and non-nil comparisons use zero-based addresses.
func (c *compiler) slotUses(v *ssa.UnOp, allowDeref bool) bool {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.BinOp:
			if nilOperand(x) != v {
				return false
			}
		case *ssa.UnOp:
			if !allowDeref || x.Op != token.MUL {
				return false
			}
		case *ssa.Store:
			if x.Addr == v && allowDeref {
				continue
			}
			if x.Val != v || !c.tableSlot(v.X) || !c.tableSlot(x.Addr) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
