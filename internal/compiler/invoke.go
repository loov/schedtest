package compiler

import (
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Analysis also records library models implemented by managed frames.
// Only a declaration in the scenario package can be the implementation
// of a user replacement. Follow one edge, even if the implementation
// is itself replaced at some other call site.
func (e *emitter) replacement(call *ssa.Call) *ssa.Function {
	target, _ := call.Call.Value.(*ssa.Function)
	if impl := e.replacements[target]; impl != nil && impl != target && impl.Pkg == e.root.Pkg {
		return impl
	}
	return nil
}

// Use this only on original call operands. A setup copy or an expanded
// interface invocation already carries the selected implementation.
func (e *emitter) directTarget(call *ssa.Call) *ssa.Function {
	if impl := e.replacement(call); impl != nil {
		return impl
	}
	fn, _ := call.Call.Value.(*ssa.Function)
	return fn
}

// Each conversion takes a separate copy, even when two arms use
// the same record type or call the same method.
type valueReceiver struct {
	ssa.Value
	method *ssa.Function
}

// Follow the original use lists before substituting arguments. Each
// helper must forward its parameter exactly once, ending at an invoke.
// The ordinary inliner checks each helper body and the depth limit.
func (p *expansion) receiverCall(v ssa.Value) *ssa.Call {
	use := onlyUser(v)
	if phi, ok := use.(*ssa.Phi); ok && p.depth == 0 {
		v, use = phi, onlyUser(phi)
	}
	for range maxHelperDepth {
		call, ok := use.(*ssa.Call)
		if !ok {
			return nil
		}
		if call.Call.IsInvoke() && call.Call.Value == v {
			return call
		}
		fn := call.Call.StaticCallee()
		if impl := p.e.replacement(call); impl != nil {
			fn = impl
		}
		if fn == nil || len(fn.Params) != len(call.Call.Args) {
			return nil
		}
		i := slices.Index(call.Call.Args, v)
		if i < 0 {
			return nil
		}
		v = fn.Params[i]
		use = onlyUser(v)
	}
	return nil
}

// Each expansion has its own receiver copy. Only the original box
// has use lists that lead to the call.
func (p *expansion) receiverBox(box, original *ssa.MakeInterface) bool {
	if p.end == 0 || p.e.lanes != nil {
		return false
	}
	call := p.receiverCall(original)
	if call == nil {
		return false
	}
	named, ok := types.Unalias(box.X.Type()).(*types.Named)
	if !ok || named.Obj().Pkg() != p.e.root.Pkg.Pkg || p.e.allowStruct == nil || !p.e.allowStruct(named) {
		fail(p.fn, box, "need a local value receiver without contracts")
	}
	st, ok := named.Underlying().(*types.Struct)
	fields := p.fieldsOf(box.X)
	if !ok || st.NumFields() != len(fields) {
		fail(p.fn, box, "need a flat local receiver")
	}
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
	// Resolve exactly once at the original call site. A direct call
	// to the replacement itself may have a different implementation.
	if impl := p.e.replacements[fn]; impl != nil {
		fn = impl
	}
	if fn == nil || len(fn.Blocks) == 0 || len(fn.Params) == 0 || !types.Identical(fn.Params[0].Type(), box.X.Type()) {
		fail(p.fn, call, "need a local value method body")
	}
	if p.boxes == nil {
		p.boxes = make(map[ssa.Value]*valueReceiver)
	}
	recv := &valueReceiver{box.X, fn}
	p.boxes[box] = recv
	// A non-nil slice marks a known record, including struct{}.
	p.copies[recv] = append([]ssa.Value{}, fields...)
	return true
}

// A field computed on one arm has no definition on the others. Give
// it zero inputs there, so liveness never saves a stale register
// while the caller is paused between selection and dispatch.
func (p *expansion) mergeReceiver(recv *valueReceiver, phi *ssa.Phi, edge int) {
	for i, field := range p.copies[recv] {
		if _, ok := field.(*ssa.Const); ok {
			continue
		}
		if ins, ok := field.(ssa.Instruction); ok && ins.Parent() == p.fn && before(ins, phi) {
			continue
		}
		// Each branch-local field consumes an operand on every edge.
		// Charge the expansion before allocating a large switch table.
		p.work += len(phi.Edges)
		if p.work > maxHelperWork {
			fail(p.fn, phi, "receiver expansion exceeds budget")
		}
		inputs := make([]ssa.Value, len(phi.Edges))
		zero := ssa.NewConst(nil, field.Type())
		for j := range inputs {
			inputs[j] = zero
		}
		inputs[edge] = field
		slot := &returnSlot{Value: field, inputs: inputs}
		p.merges[p.block] = append(p.merges[p.block], slot)
		p.copies[recv][i] = slot
	}
}

func (p *expansion) invoke(call *ssa.Call, recv *valueReceiver) {
	fn := recv.method
	c := *call
	c.Call.Method = nil
	c.Call.Value = fn
	c.Call.Args = append([]ssa.Value{recv}, call.Call.Args...)
	if !p.helper(&c, fn) {
		fail(p.fn, call, "unsupported value method")
	}
	p.inlineTo(&c, fn, call)
}
