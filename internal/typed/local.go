package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// go/ssa leaves some result cells in memory when a function has
// defers. A cell used only by direct loads and stores is a mutable
// local. Its address can never cross an invocation boundary. Keep
// heap accesses visible when memory operations are scheduling points.
func (c *compiler) privateScalar(a *ssa.Alloc) bool {
	if a.Heap && c.memory || !scalar(a.Type().(*types.Pointer).Elem()) {
		return false
	}
	for _, ins := range *a.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != a {
				return false
			}
		case *ssa.Store:
			if x.Addr != a {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Only allocations lowered to Go locals kill a variable on store.
// A write to a captured cell may suspend with its input still live.
func (c *compiler) localVariable(addr ssa.Value) bool {
	_, ok := addr.(*ssa.Alloc)
	return ok && c.nodes.values[addr] == nil && c.vars[addr] != "" && !c.refs.values[addr] && (c.views.pool == nil || c.views.pool.alloc != addr)
}

func (c *compiler) localType(v ssa.Value) types.Type {
	if c.nodes.values[v] != nil {
		return types.Typ[types.Int]
	}
	if p := c.views.pool; p != nil && p.alloc == v {
		return types.Typ[types.Int]
	}
	if r := c.receivers[v]; r != nil {
		return r.layout
	}
	if c.alternatives[v] != nil || c.environments[v] != nil {
		return types.Typ[types.Int]
	}
	if c.views.values[v] {
		return descriptorType
	}
	if c.optional[v] {
		return types.Typ[types.Bool]
	}
	if c.boxes[v] {
		return boxType
	}
	switch x := v.(type) {
	case *ssa.Range:
		return c.mapOps[x].typ(true)
	case *ssa.MakeMap, *ssa.Parameter:
		if m := c.mapAt(x); m != nil {
			return m.typ(false)
		}
	}
	if t := c.concrete[v]; t != nil {
		return t.Underlying()
	}
	if cell := c.cells[v]; cell != nil && cell.indexValue == v {
		return types.Typ[types.Int]
	}
	if codegen.IsTime(v.Type()) {
		return c.instantType()
	}
	if _, ok := v.Type().Underlying().(*types.Slice); ok {
		return types.Typ[types.Int]
	}
	if a, ok := v.(*ssa.Alloc); ok {
		return a.Type().(*types.Pointer).Elem().Underlying()
	}
	return v.Type().Underlying()
}

func zeroValue(t types.Type) string {
	if _, ok := t.Underlying().(*types.Struct); ok {
		return t.String() + "{}"
	}
	if rowValue(t) {
		return t.Underlying().String() + "{}"
	}
	if textType(t) {
		return `""`
	}
	if types.Identical(t.Underlying(), types.Typ[types.Bool]) {
		return "false"
	}
	return "0"
}

// Each actor entry has a single invocation. Its escaping locals can use
// stable fields, shared by synchronous helpers. A nonescaping record
// may be reinitialized on each trip through a loop.
func (c *compiler) actorLocal(a *ssa.Alloc) bool {
	if a.Heap && !singleVisit(a.Block()) {
		return false
	}
	t := a.Type().(*types.Pointer).Elem()
	if !c.actors[a.Parent()] && c.factories[a.Parent()] == nil {
		c.localOwners = append(c.localOwners, a)
	}
	field := func(t types.Type) *cell {
		v := &cell{typ: t, local: true, private: !a.Heap, field: fmt.Sprintf("local%d", len(c.locals))}
		c.locals = append(c.locals, v)
		return v
	}
	if array, ok := t.Underlying().(*types.Array); ok && c.actors[a.Parent()] && singleVisit(a.Block()) && array.Len() <= 4096 {
		slots := c.localSlots(a, array)
		k := c.nodes.element(array.Elem())
		if k != nil {
			slots = false
			t = types.NewArray(types.Typ[types.Int], array.Len())
		} else if slots {
			t = types.NewArray(types.Typ[types.Bool], array.Len())
		} else if _, basic := array.Elem().(*types.Basic); !basic || !scalar(array.Elem()) {
			return false
		}
		v := field(t)
		if k != nil {
			c.nodes.roots[v] = k
		}
		if slots {
			if c.slotTargets == nil {
				c.slotTargets = map[*cell]*cell{}
			}
			c.slotTargets[v] = nil
		}
		v.initArray(array.Len())
		c.cells[a] = v
		c.omit[a] = true
		return true
	}
	if c.actors[a.Parent()] && emptyInterface(t) && a.Heap {
		c.cells[a] = field(boxType)
		c.omit[a] = true
		return true
	}
	if scalar(t) && a.Heap {
		c.cells[a] = field(t)
		c.omit[a] = true
		return true
	}
	record, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	if !c.allowRecord(t) {
		return false
	}
	v := &cell{typ: t, local: true}
	for f := range record.Fields() {
		if !scalar(f.Type()) {
			return false
		}
		v.members = append(v.members, field(f.Type()))
	}
	c.cells[a] = v
	c.omit[a] = a.Heap
	return true
}

func (v *cell) reference() string {
	if v.selection != "" {
		return v.selection
	}
	if v.backing != nil && v.backing.selection != "" {
		return v.backing.selection + "[" + v.subscript + "]"
	}
	if v.register != nil {
		return v.field
	}
	if v.stacked {
		return "s." + v.field + "[depth]"
	}
	if v.local {
		return "s." + v.field
	}
	return "w.Shared." + v.field
}

// A slice literal or an element address may depend on an array
// declared by the actor. Bind it when the scan reaches its store.
func (c *compiler) bindActorCapture(a *ssa.Alloc, store *ssa.Store, t types.Type) bool {
	switch typ := t.Underlying().(type) {
	case *types.Slice:
		if !scalar(typ.Elem()) {
			return false
		}
		if c.views.captures == nil {
			c.views.captures = map[*ssa.Store]*cell{}
		}
		h := &cell{typ: t, local: true}
		c.views.captures[store] = h
		c.cells[a] = h
	case *types.Pointer:
		if !scalar(typ.Elem()) {
			return false
		}
		switch store.Val.(type) {
		case *ssa.Call, *ssa.IndexAddr:
			c.cells[a] = c.referenceSlot()
			c.refs.slots[a] = true
		default:
			return false
		}
	default:
		return false
	}
	c.omit[a] = true
	return true
}

// A captured pointer often has its own address in SSA. One
// dominating initialization lets every load reuse the caller's cell.
func (c *compiler) bindPointer(a *ssa.Alloc) bool {
	t := a.Type().(*types.Pointer).Elem()
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Signature, *types.Chan, *types.Slice:
	default:
		return false
	}
	var store *ssa.Store
	for _, user := range *a.Referrers() {
		if x, ok := user.(*ssa.Store); ok {
			if store != nil || x.Addr != a {
				return false
			}
			store = x
		}
	}
	if store == nil {
		return false
	}
	actorLocal := a.Heap && c.actors[a.Parent()] && singleVisit(a.Block()) && singleVisit(store.Block())
	captured := false
	for _, user := range *a.Referrers() {
		switch user.(type) {
		case *ssa.DebugRef, *ssa.Store:
			continue
		case *ssa.UnOp:
		case *ssa.MakeClosure:
			captured = true
			if _, indexed := store.Val.(*ssa.IndexAddr); indexed && !actorLocal {
				lit := user.(*ssa.MakeClosure)
				for _, use := range *lit.Referrers() {
					switch use.(type) {
					case *ssa.Defer, *ssa.DebugRef:
					default:
						return false
					}
				}
			}
		default:
			return false
		}
		if !c.before(store, user) {
			return false
		}
	}

	if actorLocal && captured && c.bindActorCapture(a, store, t) {
		return true
	}
	if _, slice := t.Underlying().(*types.Slice); slice {
		if f := c.factories[a.Parent()]; f == nil || !f.borrowed {
			return false
		}
		p, ok := store.Val.(*ssa.Parameter)
		if !ok {
			return false
		}
		v := c.cells[p]
		if v == nil || !v.array || v.length != nil || v.indexValue != nil || v.backing == nil || v.backing.indexValue != nil {
			return false
		}
	}
	p := store.Val
	switch src := p.(type) {
	case *ssa.Parameter:
		if choices := c.alternatives[p]; choices != nil && c.factories[a.Parent()] != nil {
			// A factory saves the callback index alongside its scalar
			// captures. The returned function can forward it again.
			v := &cell{typ: types.Typ[types.Int], local: true, field: fmt.Sprintf("local%d", len(c.locals))}
			c.locals = append(c.locals, v)
			c.cells[a] = v
			if c.storedCallbacks == nil {
				c.storedCallbacks = map[*cell][]*ssa.Function{}
			}
			c.storedCallbacks[v] = choices
			c.omit[a] = true
			return true
		}
		if _, channel := t.Underlying().(*types.Chan); channel && (c.cells[p] == nil || c.cells[p].ch == nil) {
			return false
		}
		if fn := c.callbacks[p]; fn != nil {
			c.cells[p] = &cell{typ: t, body: closure{fn: fn}}
		}
		if c.cells[p] == nil && !c.handles[p] {
			return false
		}
	case *ssa.IndexAddr:
		if c.address(src.X) == nil || !c.indexAddress(src) {
			return false
		}
	default:
		return false
	}
	c.cells[a] = &cell{typ: t, target: c.cells[p], handle: c.handles[p]}
	c.omit[a], c.omit[store] = true, true
	c.access(store, "write")
	return true
}

// A named result shared only with deferred literals belongs to this
// invocation. Both the helper and its defers can use the current stack
// level. An address passed into a deeper call needs a separate proof.
func deferredLocal(a *ssa.Alloc) bool {
	for _, user := range *a.Referrers() {
		switch x := user.(type) {
		case *ssa.DebugRef:
		case *ssa.Store:
			if x.Addr != a {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
		case *ssa.MakeClosure:
			for _, use := range *x.Referrers() {
				switch u := use.(type) {
				case *ssa.DebugRef:
				case *ssa.Defer:
					if u.Call.Value != x {
						return false
					}
				default:
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// A helper can use one stable address per actor if every call on
// the path from the entry occurs at most once. Check after discovery
// so a second caller or a back edge cannot reuse a live address.
func (c *compiler) validateLocals() error {
	for _, a := range c.localOwners {
		// emitReturn clears the captured recovery result on both exits.
		// Calls directly from actors cannot overlap in the same frame.
		if c.recoveries[a.Parent()].dest == a && !slices.ContainsFunc(c.calls[a.Parent()], func(call *ssa.Call) bool { return !c.actors[call.Parent()] }) {
			continue
		}
		for fn := a.Parent(); !c.actors[fn]; {
			calls := c.calls[fn]
			if len(calls) != 1 || !singleVisit(calls[0].Block()) {
				if v := c.cells[a]; scalar(v.typ) && deferredLocal(a) {
					v.stacked = true
					c.stackedLocals = true
					break
				}
				return at(a.Parent(), a.Pos(), "local address requires a single helper invocation")
			}
			fn = calls[0].Parent()
		}
	}
	return nil
}

func (c *compiler) before(a, b ssa.Instruction) bool {
	if c.moved[a] != nil || c.moved[b] != nil {
		return false
	}
	if a.Block() != b.Block() {
		return a.Block().Dominates(b.Block())
	}
	code := c.code(a.Block())
	i := slices.Index(code, a)
	return i >= 0 && i < slices.Index(code, b)
}
