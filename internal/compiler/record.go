package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A value receiver needs a copy, including when a call pauses after
// boxing. Keep the concrete type for dispatch and use its underlying
// record for ordinary assignments, argument passing and spills.
func (c *compiler) valueRecord(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() != c.pkg.Pkg || !c.allowRecord(n) {
		return false
	}
	r, ok := n.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for f := range r.Fields() {
		if _, ok := f.Type().(*types.Basic); !ok || !scalar(f.Type()) || f.Embedded() || f.Name() == "_" {
			return false
		}
	}
	return true
}

// Addressable values use a local only if no pointer to it can escape
// this invocation. An address into a field keeps the whole value live.
func (c *compiler) recordLocal(a *ssa.Alloc) bool {
	if a.Heap || !c.valueRecord(a.Type().(*types.Pointer).Elem()) {
		return false
	}
	var fields []*ssa.FieldAddr
	whole := false
	for _, ins := range *a.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
			whole = true
		case *ssa.Store:
			if x.Addr != a {
				return false
			}
			whole = true
		case *ssa.FieldAddr:
			for _, user := range *x.Referrers() {
				switch u := user.(type) {
				case *ssa.DebugRef:
				case *ssa.UnOp:
					if u.Op != token.MUL {
						return false
					}
				case *ssa.Store:
					if u.Addr != x {
						return false
					}
				default:
					return false
				}
			}
			fields = append(fields, x)
		default:
			return false
		}
	}
	if !whole {
		return false
	}
	c.variable(a)
	r := a.Type().(*types.Pointer).Elem().Underlying().(*types.Struct)
	for _, x := range fields {
		f := r.Field(x.Field)
		c.cells[x] = &cell{typ: f.Type(), private: true, register: a, field: c.vars[a] + "." + f.Name()}
	}
	return true
}

func (c *compiler) bindRecord(p *ssa.Parameter, arg ssa.Value) bool {
	if r := c.receivers[arg]; r != nil {
		if !types.Identical(arg.Type(), p.Type()) || c.cells[p] != nil || c.concrete[p] != nil {
			return false
		}
		if prev := c.receivers[p]; prev != nil {
			return prev == r
		}
		if _, started := c.blocks[p.Parent().Blocks[0]]; started {
			return false
		}
		c.receivers[p] = r
		return true
	}
	if c.receivers[p] != nil {
		return false
	}
	t := c.concrete[arg]
	if t == nil {
		t = arg.Type()
	}
	if !c.valueRecord(t) {
		return false
	}
	if _, ok := p.Type().Underlying().(*types.Interface); !ok {
		return types.Identical(t, p.Type())
	}
	if c.cells[p] != nil {
		return false
	}
	if old := c.concrete[p]; old != nil && !types.Identical(old, t) {
		return false
	}
	c.concrete[p] = t
	return true
}

func (c *compiler) resolveMethod(x *ssa.Call) bool {
	target := valueMethod(x, c.concrete[x.Call.Value])
	if target == nil {
		return false
	}
	c.methods[x] = target
	return true
}

// MethodValue resolves the body with the receiver's type arguments.
// FuncValue only knows declarations and can miss an instantiated method.
func valueMethod(x *ssa.Call, t types.Type) *ssa.Function {
	m := x.Call.Method
	sel := types.NewMethodSet(t).Lookup(m.Pkg(), m.Name())
	if sel == nil || len(sel.Index()) != 1 || sel.Indirect() {
		return nil
	}
	fn := x.Parent().Prog.MethodValue(sel)
	if fn == nil || len(fn.Blocks) == 0 || len(fn.Params) == 0 || !types.Identical(fn.Params[0].Type(), t) {
		return nil
	}
	return fn
}

func (c *compiler) arguments(x *ssa.Call) []ssa.Value {
	if c.methods[x] != nil || c.receivers[x.Call.Value] != nil {
		return append([]ssa.Value{x.Call.Value}, x.Call.Args...)
	}
	return x.Call.Args
}

// Snapshot the scalar leaves at the load. A later assignment can
// change either record and must preserve pointers into the destination.
func (c *compiler) snapshotRecord(x *ssa.UnOp) bool {
	src := c.cells[x.X]
	if src == nil || !types.Identical(src.typ, x.Type()) {
		return false
	}
	for _, use := range *x.Referrers() {
		switch use.(type) {
		case *ssa.DebugRef, *ssa.Store:
		default:
			return false
		}
	}
	dst := &cell{typ: x.Type()}
	if !c.copyInitialRecord(dst, src) {
		return false
	}
	c.cells[x] = dst
	return true
}

// A setup copy can include nested records. Preserve the existing
// destination cells so any field addresses still reach the copy.
func (c *compiler) copyInitialRecord(dst, src *cell) bool {
	record, ok := dst.typ.Underlying().(*types.Struct)
	if !ok || !c.allowRecord(dst.typ) || len(src.members) == 0 || len(src.members) != record.NumFields() {
		return false
	}
	if dst.members == nil {
		for f := range record.Fields() {
			dst.members = append(dst.members, &cell{typ: f.Type()})
		}
	}
	if len(dst.members) != len(src.members) {
		return false
	}
	for i, from := range src.members {
		to := dst.members[i]
		if !types.Identical(to.typ, from.typ) {
			return false
		}
		if scalar(to.typ) {
			to.initial, to.input = from.initial, from.input
		} else if !c.copyInitialRecord(to, from) {
			return false
		}
	}
	return true
}

// A copy of an immutable local record can read the original SSA
// operands. This keeps an element pointer as a checked offset, even
// if only one branch ever reads the pointer field.
func (c *compiler) copyLocal(src *ssa.Alloc) bool {
	t := src.Type().(*types.Pointer).Elem()
	r, ok := t.Underlying().(*types.Struct)
	if src.Heap || !ok || !c.allowRecord(t) {
		return false
	}
	var load *ssa.UnOp
	stores := make([]*ssa.Store, r.NumFields())
	omit := []ssa.Instruction{src}
	for _, ins := range *src.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if load != nil || x.Op != token.MUL {
				return false
			}
			load = x
		case *ssa.FieldAddr:
			write, ok := singleUser(x).(*ssa.Store)
			if !ok || write.Addr != x || stores[x.Field] != nil {
				return false
			}
			if _, elem := write.Val.(*ssa.IndexAddr); !elem && !scalar(write.Val.Type()) {
				return false
			}
			stores[x.Field] = write
			omit = append(omit, x, write)
		default:
			return false
		}
	}
	if load == nil {
		return false
	}
	assign, ok := singleUser(load).(*ssa.Store)
	if !ok {
		return false
	}
	dst, ok := assign.Addr.(*ssa.Alloc)
	if !ok || dst.Heap || dst == src || !c.before(src, dst) || !c.before(load, assign) {
		return false
	}
	for _, write := range stores {
		if write == nil || write.Block() != load.Block() || !c.before(write, load) {
			return false
		}
	}
	var fields []*ssa.FieldAddr
	readFields := make(map[int]bool)
	for _, ins := range *dst.Referrers() {
		if _, debug := ins.(*ssa.DebugRef); debug || ins == assign {
			continue
		}
		field, ok := ins.(*ssa.FieldAddr)
		if !ok || !c.before(assign, field) {
			return false
		}
		for _, user := range *field.Referrers() {
			if _, debug := user.(*ssa.DebugRef); debug {
				continue
			}
			read, ok := user.(*ssa.UnOp)
			if !ok || read.Op != token.MUL || !scalar(read.Type()) && !elementUses(read) {
				return false
			}
			readFields[field.Field] = true
		}
		fields = append(fields, field)
	}
	if len(readFields) != len(stores) {
		return false
	}
	for _, ins := range append(omit, load, assign, dst) {
		c.omit[ins] = true
	}
	for _, field := range fields {
		v := stores[field.Field].Val
		c.cells[field] = &cell{typ: v.Type(), register: v, private: true}
	}
	return true
}

func singleUser(v ssa.Value) ssa.Instruction {
	var use ssa.Instruction
	for _, u := range *v.Referrers() {
		if _, debug := u.(*ssa.DebugRef); debug {
			continue
		}
		if use != nil {
			return nil
		}
		use = u
	}
	return use
}

func (c *compiler) readRecord(x *ssa.UnOp) bool {
	addr, ok := x.X.(*ssa.IndexAddr)
	if !ok || !c.valueRecord(x.Type()) {
		return false
	}
	v := c.cells[addr]
	return v != nil && len(v.members) == x.Type().Underlying().(*types.Struct).NumFields()
}

// A helper can return an alias of storage that belongs to its caller.
// When every exit names the same cell, the call needs no pointer slot.
// A fresh allocation or a variable subscript needs a different proof.
func (c *compiler) aliasResult(call *ssa.Call, fn *ssa.Function, index int) bool {
	if c.origins[call.Call.Value] != nil {
		return false
	}
	ptr, ok := fn.Signature.Results().At(index).Type().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) || len(c.targets(call)) != 1 {
		return false
	}
	var same *cell
	for _, block := range fn.Blocks {
		ret, ok := block.Instrs[len(block.Instrs)-1].(*ssa.Return)
		if !ok {
			continue
		}
		v := ret.Results[index]
		if inner, ok := v.(*ssa.Call); ok {
			// A wrapper may return the address handed back by another
			// helper. Check its formal parameter before binding the call.
			target := c.callee(inner)
			if target == nil || inner.Call.StaticCallee() == nil || len(target.Blocks) != 1 {
				return false
			}
			code := target.Blocks[0].Instrs
			exit, ok := code[len(code)-1].(*ssa.Return)
			if !ok || len(exit.Results) != 1 {
				return false
			}
			p, ok := exit.Results[0].(*ssa.Parameter)
			if !ok {
				return false
			}
			v = inner.Call.Args[slices.Index(target.Params, p)]
		}
		switch v.(type) {
		case *ssa.Parameter, *ssa.FreeVar, *ssa.FieldAddr:
		default:
			return false
		}
		cell := c.address(v)
		if cell == nil || cell.register != nil || cell.indexValue != nil || !types.Identical(cell.typ, ptr.Elem()) || same != nil && same != cell {
			return false
		}
		same = cell
	}
	if same == nil {
		return false
	}
	for _, result := range results(call) {
		if resultIndex(result) != index {
			continue
		}
		c.cells[result] = same
	}
	return true
}

const maxSharedFields = 1024

// Each statically addressed row has its own field bindings. A row
// must occupy at least one slot so the same limit bounds nested arrays.
func recordArray(a *types.Array) bool {
	_, ok := a.Elem().Underlying().(*types.Struct)
	return ok && a.Len() > 0 && a.Len() <= maxSharedFields
}

// Charge the array limit across all dimensions before allocating any
// row slots. Each innermost array keeps its ordinary scalar backing.
func scalarArray(a *types.Array) bool {
	limit := int64(1 << 16)
	for {
		if a.Len() == 0 || a.Len() > limit {
			return false
		}
		if basicScalar(a.Elem()) {
			return true
		}
		limit /= a.Len()
		row, ok := a.Elem().(*types.Array)
		if !ok {
			return false
		}
		a = row
	}
}
