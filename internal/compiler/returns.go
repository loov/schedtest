package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// The expanded graph only needs scalar registers. A record occupies one
// register per field, in declaration order, even when a return is zero.
func (p *expansion) flatRecord(t types.Type) *types.Struct {
	st, ok := t.Underlying().(*types.Struct)
	if !ok || st.NumFields() == 0 || st.NumFields() > 64 || p.end == 0 {
		return nil
	}
	if n, ok := types.Unalias(t).(*types.Named); ok && (n.Obj().Pkg() != p.e.root.Pkg.Pkg || p.e.allowStruct == nil || !p.e.allowStruct(n)) {
		return nil
	}
	for field := range st.Fields() {
		if field.Name() == "_" || !scalar(field.Type()) {
			return nil
		}
	}
	return st
}

// Passing a private record to a method can put it on the heap even
// when the method never inspects its receiver. Erase just the allocation.
// Argument evaluation and the method body still run in their usual order.
func (p *expansion) unusedReceiver(a *ssa.Alloc) bool {
	if p.omit[a] {
		return false
	}
	fn := UnusedReceiver(a, p.e.directTarget)
	if fn == nil || p.flatRecord(a.Type().(*types.Pointer).Elem()) == nil {
		return false
	}
	if p.receivers == nil {
		p.receivers = map[ssa.Value]*ssa.Function{}
	}
	p.receivers[a] = fn
	return true
}

// UnusedReceiver returns the one method that takes a without ever
// reading or capturing the receiver. Other uses require real storage.
func UnusedReceiver(a *ssa.Alloc, target func(*ssa.Call) *ssa.Function) *ssa.Function {
	if !a.Heap {
		return nil
	}
	call, ok := onlyUser(a).(*ssa.Call)
	if !ok || len(call.Call.Args) == 0 || call.Call.Args[0] != a {
		return nil
	}
	fn := target(call)
	if fn == nil || fn.Signature.Recv() == nil || len(fn.Blocks) == 0 {
		return nil
	}
	for _, use := range *fn.Params[0].Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug {
			return nil
		}
	}
	return fn
}

func zeroFields(st *types.Struct) []ssa.Value {
	values := make([]ssa.Value, st.NumFields())
	for i := range values {
		values[i] = ssa.NewConst(nil, st.Field(i).Type())
	}
	return values
}

func (p *expansion) fieldsOf(v ssa.Value) []ssa.Value {
	if c, ok := v.(*ssa.Const); ok && c.Value == nil {
		if st := p.flatRecord(c.Type()); st != nil {
			return zeroFields(st)
		}
	}
	return p.copies[v]
}

// All writes to a private record must be in the allocating block.
// Its instructions run in order, and any later block that can read the
// record sees the final bindings from that block. Copy the bindings
// on each whole load so later assignments cannot change a saved value.
func (p *expansion) localRecord(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.Alloc:
		// compareLane already bound the fields of its literal. Leave
		// that allocation and its uses to the lane comparison.
		if x.Heap || p.omit[x] {
			return false
		}
		st := p.flatRecord(x.Type().(*types.Pointer).Elem())
		if st == nil {
			return false
		}
		p.locals[x] = zeroFields(st)
	case *ssa.FieldAddr:
		if p.locals[x.X] == nil {
			return false
		}
		for _, user := range *x.Referrers() {
			switch u := user.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.Store:
				if scalar(u.Val.Type()) {
					continue
				}
			case *ssa.UnOp:
				if u.Op == token.MUL {
					continue
				}
			}
			fail(x.Parent(), user, "escaping local field address")
		}
	case *ssa.Store:
		addr := x.Addr
		field, part := addr.(*ssa.FieldAddr)
		if part {
			addr = field.X
		}
		dst := p.locals[addr]
		if dst == nil {
			return false
		}
		if addr.(*ssa.Alloc).Block() != x.Block() {
			fail(x.Parent(), x, "record write outside its allocating block")
		}
		if part {
			dst[field.Field] = x.Val
		} else {
			src := p.fieldsOf(x.Val)
			if len(src) != len(dst) {
				fail(x.Parent(), x, "unknown local record source")
			}
			copy(dst, src)
		}
	case *ssa.UnOp:
		if x.Op != token.MUL {
			return false
		}
		if src := p.locals[x.X]; src != nil {
			p.copies[x] = slices.Clone(src)
		} else if f, ok := x.X.(*ssa.FieldAddr); ok && p.locals[f.X] != nil {
			p.results[x] = p.locals[f.X][f.Field]
			p.code = append(p.code, x)
			return true
		} else {
			return false
		}
	case *ssa.Field:
		values := p.fieldsOf(x.X)
		if values == nil {
			return false
		}
		p.results[x] = values[x.Field]
		p.code = append(p.code, x)
		return true
	default:
		return false
	}
	p.elided[p.block]++
	return true
}

func elementPointer(t types.Type) bool {
	ptr, ok := t.(*types.Pointer)
	return ok && scalar(ptr.Elem())
}

// A returned view occupies one register. Layout tracks its backing
// and offset through calls, tuple extractions and branch joins.
func viewResult(t types.Type) bool {
	if v, ok := t.(*types.Slice); ok {
		return scalar(v.Elem())
	}
	return elementPointer(t)
}

// A frame parameter can only forward another such parameter or
// an indexed address. Layout proves the backing at the original index.
func indexedAddress(v ssa.Value) bool {
	if slot, ok := v.(*returnSlot); ok {
		_, formal := slot.Value.(*ssa.Parameter)
		return formal
	}
	_, indexed := v.(*ssa.IndexAddr)
	return indexed
}

// An inlined helper can also forward addresses through results and
// tuple extractions. Layout carries the offset through each one.
func (p *expansion) elementOperand(v ssa.Value) bool {
	if t, ok := v.Type().(*types.Slice); ok {
		return scalar(t.Elem())
	}
	return elementPointer(v.Type()) && (indexedAddress(v) || p.results[v] != nil)
}
