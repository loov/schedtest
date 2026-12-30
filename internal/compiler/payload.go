package compiler

import (
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// The only writer is the deferred closure of one call. Every read
// follows that call. Pass the observed scalars through its return
// slots instead of storing an interface or address in a snapshot.
type panicPayload struct {
	reads []payloadRead
}

type payloadRead struct {
	slot         *returnSlot
	typ          types.Type // nil for a comparison against nil
	cmp          *ssa.BinOp
	literal      *ssa.Const
	runtimeFault bool
	ok           bool
}

func (p *expansion) bindPayload(cell *ssa.Alloc) bool {
	if p.depth != 0 || p.end == 0 || p.e.lanes != nil {
		return false
	}
	t, ok := cell.Type().(*types.Pointer).Elem().Underlying().(*types.Interface)
	if !ok || !t.Empty() {
		return false
	}
	var capture *ssa.MakeClosure
	var loads []*ssa.UnOp
	for _, use := range *cell.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.MakeClosure:
			if capture != nil {
				return false
			}
			capture = x
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
			loads = append(loads, x)
		default:
			return false
		}
	}
	if capture == nil || len(loads) == 0 {
		return false
	}
	call, ok := onlyUser(capture).(*ssa.Call)
	if !ok || call.Call.Value != capture || len(call.Call.Args) != 0 {
		return false
	}
	fn := capture.Fn.(*ssa.Function)
	if !emptyRecovery(fn) {
		return false
	}
	var closure *ssa.MakeClosure
	for i, v := range capture.Bindings {
		if v != cell {
			continue
		}
		c, ok := onlyUser(fn.FreeVars[i]).(*ssa.MakeClosure)
		if !ok || closure != nil || !StoresRecovery(c) {
			return false
		}
		d, ok := onlyUser(c).(*ssa.Defer)
		if !ok || d.Call.Value != c || len(d.Call.Args) != 0 || d.Block() != fn.Blocks[0] {
			return false
		}
		closure = c
	}
	if closure == nil {
		return false
	}
	v := &panicPayload{}
	for _, load := range loads {
		if !before(call, load) {
			fail(p.fn, load, "need a recovered value before reading the cell")
		}
		v.observe(p, load)
		p.omit[load] = true
	}
	if p.payloads == nil {
		p.payloads = map[ssa.Value]*helperRecovery{}
	}
	r := &helperRecovery{closure: closure, payload: v}
	p.payloads[cell], p.payloads[call] = r, r
	return true
}

// StoresRecovery recognizes a deferred closure whose only effect is
// to store the result of recover into its captured interface.
func StoresRecovery(c *ssa.MakeClosure) bool {
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 || len(c.Bindings) != 1 || fn.Signature.Results().Len() != 0 {
		return false
	}
	code := recoveryBody(fn.Blocks[0])
	if len(code) != 3 {
		return false
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return false
	}
	store, ok := code[1].(*ssa.Store)
	_, ret := code[2].(*ssa.Return)
	return ok && ret && store.Addr == fn.FreeVars[0] && store.Val == call
}

func (v *panicPayload) observe(p *expansion, load *ssa.UnOp) {
	for _, use := range *load.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.BinOp:
			if x.Op != token.EQL && x.Op != token.NEQ {
				fail(p.fn, x, "unsupported recovery comparison")
			}
			other := x.Y
			if other == load {
				other = x.X
			}
			r := payloadRead{cmp: x}
			if box, ok := other.(*ssa.MakeInterface); ok && onlyUser(box) == x && panicScalar(box.X) {
				lit, ok := box.X.(*ssa.Const)
				if !ok {
					fail(p.fn, x, "need a scalar constant to compare with recover")
				}
				r.typ, r.literal = lit.Type(), lit
				p.omit[box] = true
			} else if c, ok := other.(*ssa.Const); !ok || !c.IsNil() {
				fail(p.fn, x, "need nil or a scalar constant to compare with recover")
			}
			v.bind(p, x, r)
		case *ssa.TypeAssert:
			runtimeFault := RuntimeAssertion(x)
			if !x.CommaOk || !(scalar(x.AssertedType) || runtimeFault) {
				fail(p.fn, x, "need a scalar comma-ok assertion on recover")
			}
			for _, user := range *x.Referrers() {
				if _, debug := user.(*ssa.DebugRef); debug {
					continue
				}
				get, ok := user.(*ssa.Extract)
				if !ok {
					fail(p.fn, user, "escaping recovery tuple")
				}
				if runtimeFault && get.Index == 0 {
					for _, ref := range *get.Referrers() {
						if _, debug := ref.(*ssa.DebugRef); !debug {
							fail(p.fn, ref, "need only the runtime error assertion flag")
						}
					}
					p.omit[get] = true
					continue
				}
				v.bind(p, get, payloadRead{typ: x.AssertedType, ok: get.Index == 1, runtimeFault: runtimeFault})
			}
			p.omit[x] = true
		default:
			fail(p.fn, use, "unsupported recovered value use")
		}
	}
}

func (v *panicPayload) bind(p *expansion, dst ssa.Value, r payloadRead) {
	r.slot = &returnSlot{Value: dst}
	v.reads = append(v.reads, r)
	p.results[dst] = r.slot
}

// A runtime fault is non-nil but cannot have any of the scalar types
// accepted above. The ordinary return path stores nil. Compare types
// before values so distinct named constants remain distinct.
func (v *panicPayload) edge(code []ssa.Instruction, value ssa.Value, panicking bool, pred int) []ssa.Instruction {
	for _, r := range v.reads {
		matches := value != nil && r.typ != nil && types.Identical(value.Type(), r.typ)
		var src ssa.Value
		switch {
		case r.cmp != nil:
			if r.typ == nil {
				matches = !panicking
			}
			if r.literal == nil || !matches {
				src = recoveryValue(matches == (r.cmp.Op == token.EQL))
			} else if lit, ok := value.(*ssa.Const); ok {
				src = recoveryValue(constant.Compare(lit.Value, r.cmp.Op, r.literal.Value))
			} else {
				cmp := *r.cmp
				cmp.X, cmp.Y = value, r.literal
				code = append(code, &cmp)
				src = &cmp
			}
		case r.runtimeFault:
			src = recoveryValue(panicking && value == nil)
		case r.ok:
			src = recoveryValue(matches)
		case matches:
			src = value
		default:
			src = ssa.NewConst(nil, r.typ)
		}
		if pred < 0 {
			r.slot.inputs = append(r.slot.inputs, src)
		} else {
			r.slot.inputs[pred] = src
		}
	}
	return code
}

// A replacement in a helper must unwind to that same call. Earlier
// releases and stores do not determine which call recovers the panic.
func (b *body) replacesPayload(d *ssa.Defer, stack []*ssa.Defer) bool {
	for _, prior := range stack {
		if b.scope[prior] == b.scope[d] {
			if r := b.unwind[prior]; r != nil && r.recovery != nil && r.recovery.payload != nil {
				return true
			}
		}
	}
	return false
}

// The supported scalar payloads have no methods. All supported runtime
// faults implement both error and runtime.Error, including panic(nil).
// RuntimeAssertion reports whether a recovery tests for error or runtime.Error.
func RuntimeAssertion(x *ssa.TypeAssert) bool {
	if types.Identical(x.AssertedType, types.Universe.Lookup("error").Type()) {
		return true
	}
	if pkg := x.Parent().Prog.ImportedPackage("runtime"); pkg != nil {
		obj := pkg.Pkg.Scope().Lookup("Error")
		return obj != nil && types.Identical(x.AssertedType, obj.Type())
	}
	return false
}
