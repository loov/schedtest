package ssac

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// An actor can call a method on a value selected from two local
// records. The interface itself never enters the snapshot. Its only
// consumer must be the call, possibly through a two-way phi.
func (p *expansion) receiverBox(box *ssa.MakeInterface) bool {
	if p.depth != 0 || p.end == 0 || p.e.lanes != nil {
		return false
	}
	var v ssa.Value = box
	use := onlyUser(v)
	if phi, ok := use.(*ssa.Phi); ok {
		v, use = phi, onlyUser(phi)
	}
	call, ok := use.(*ssa.Call)
	if !ok || !call.Call.IsInvoke() || call.Call.Value != v {
		return false
	}
	named, ok := types.Unalias(box.X.Type()).(*types.Named)
	if !ok || named.Obj().Pkg() != p.e.root.Pkg.Pkg || p.e.allowStruct == nil || !p.e.allowStruct(named) {
		fail(p.fn, box, "need a local value receiver without contracts")
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok || st.NumFields() != 0 && p.fieldsOf(box.X) == nil {
		fail(p.fn, box, "need a flat local receiver")
	}
	// A branch-local value cannot be read from the other arm. Require
	// every saved field to be available before the join, even if a
	// pause separates the join from the method call.
	if phi, ok := v.(*ssa.Phi); ok {
		for _, field := range p.fieldsOf(box.X) {
			if _, constant := field.(*ssa.Const); constant {
				continue
			}
			ins, ok := field.(ssa.Instruction)
			if !ok || ins.Parent() != p.fn || !before(ins, phi) {
				fail(p.fn, box, "receiver field does not dominate interface selection")
			}
		}
	}
	return true
}

// Resolve the method by the concrete method set. Keep the receiver's
// original value, including any fields copied before the caller paused.
func (p *expansion) invoke(call *ssa.Call, box *ssa.MakeInterface) {
	results := call.Call.Signature().Results()
	if results.Len() > 1 || results.Len() == 1 && !scalar(call.Type()) {
		fail(p.fn, call, "need void or scalar method return")
	}
	method := call.Call.Method
	sel := types.NewMethodSet(box.X.Type()).Lookup(method.Pkg(), method.Name())
	if sel == nil || len(sel.Index()) != 1 || sel.Indirect() {
		fail(p.fn, call, "need a direct value method")
	}
	fn := p.fn.Prog.MethodValue(sel)
	if fn == nil || len(fn.Blocks) == 0 || len(fn.Params) == 0 || !types.Identical(fn.Params[0].Type(), box.X.Type()) {
		fail(p.fn, call, "need a local value method body")
	}
	if p.receivers == nil {
		p.receivers = make(map[ssa.Value]*ssa.Function)
	}
	p.receivers[box.X] = fn
	c := *call
	c.Call.Method = nil
	c.Call.Value = fn
	c.Call.Args = append([]ssa.Value{box.X}, call.Call.Args...)
	if !p.helper(&c, fn) {
		fail(p.fn, call, "unsupported value method")
	}
	p.inlineTo(&c, fn, call)
}
