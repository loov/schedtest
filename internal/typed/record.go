package typed

import (
	"go/token"
	"go/types"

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
	if !ok || r.NumFields() == 0 {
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
	t := c.concrete[x.Call.Value]
	m := x.Call.Method
	obj, path, _ := types.LookupFieldOrMethod(t, false, m.Pkg(), m.Name())
	fn, ok := obj.(*types.Func)
	if !ok || len(path) != 1 || !types.Identical(fn.Signature().Recv().Type(), t) {
		return false
	}
	target := x.Parent().Prog.FuncValue(fn)
	if target == nil {
		return false
	}
	c.methods[x] = target
	return true
}

func (c *compiler) arguments(x *ssa.Call) []ssa.Value {
	if c.methods[x] != nil {
		return append([]ssa.Value{x.Call.Value}, x.Call.Args...)
	}
	return x.Call.Args
}

// Snapshot the scalar leaves at the load. A later assignment can
// change either record and must preserve pointers into the destination.
func (c *compiler) snapshotRecord(x *ssa.UnOp) bool {
	src := c.cells[x.X]
	if src == nil || !c.valueRecord(x.Type()) || len(src.members) != x.Type().Underlying().(*types.Struct).NumFields() {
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
	for _, v := range src.members {
		dst.members = append(dst.members, &cell{typ: v.typ, initial: v.initial, input: v.input})
	}
	c.cells[x] = dst
	return true
}
