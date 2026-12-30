package compiler

import (
	"go/token"

	"golang.org/x/tools/go/ssa"
)

type deferredPanic struct {
	site *ssa.Panic
	test token.Token // comparison of recover() with nil, zero for unconditional
}

// A checked recovery tests the builtin directly and returns without
// effects on its false branch. Check the panic branch separately.
func panicComparison(fn *ssa.Function) *ssa.BinOp {
	start := fn.Blocks[0]
	code := recoveryBody(start)
	if len(code) != 3 || len(start.Succs) != 2 {
		return nil
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return nil
	}
	cmp, ok := code[1].(*ssa.BinOp)
	if !ok || cmp.Op != token.EQL && cmp.Op != token.NEQ {
		return nil
	}
	x, y := cmp.X, cmp.Y
	if y == call {
		x, y = y, x
	}
	c, ok := y.(*ssa.Const)
	if x != call || !ok || !c.IsNil() {
		return nil
	}
	branch, ok := code[2].(*ssa.If)
	if !ok || branch.Cond != cmp {
		return nil
	}
	done := recoveryBody(start.Succs[1])
	if len(done) != 1 {
		return nil
	}
	if _, ok := done[0].(*ssa.Return); !ok {
		return nil
	}
	return cmp
}

// A deferred constant panic can replace the pending exit without
// running any user code at registration. Retain the deferred function's
// original panic site. An intervening call or a second observable effect
// would need its own instructions on every unwind path.
func (e *emitter) replacementPanic(d *ssa.Defer) deferredPanic {
	fn, ok := d.Call.Value.(*ssa.Function)
	if !ok || len(d.Call.Args) != 0 || len(fn.FreeVars) != 0 || fn.Signature.Results().Len() != 0 {
		return deferredPanic{}
	}
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	if decl.Pkg != e.root.Pkg || e.intrinsic == nil || e.intrinsic(fn) {
		return deferredPanic{}
	}
	var block *ssa.BasicBlock
	var test token.Token
	switch len(fn.Blocks) {
	case 1:
		block = fn.Blocks[0]
	case 3:
		cmp := panicComparison(fn)
		if cmp == nil {
			return deferredPanic{}
		}
		test, block = cmp.Op, fn.Blocks[0].Succs[0]
	default:
		return deferredPanic{}
	}
	code := recoveryBody(block)
	if len(code) != 2 {
		return deferredPanic{}
	}
	box, ok := code[0].(*ssa.MakeInterface)
	if !ok {
		return deferredPanic{}
	}
	if _, literal := box.X.(*ssa.Const); !literal || !panicScalar(box.X) {
		return deferredPanic{}
	}
	site, ok := code[1].(*ssa.Panic)
	if !ok || site.X != box {
		return deferredPanic{}
	}
	return deferredPanic{site: site, test: test}
}

func (b *body) copyPanic(site *ssa.Panic) *ssa.Panic {
	p := *site
	b.recordPanic(&p, b.panicBox(site).X)
	return &p
}

// A replacement guarded by recover() != nil only changes an active
// panic. Other helper replacements need a continuation for the panic
// they raise on an ordinary return. inline handles a first nil check.
func (p deferredPanic) allowed(b *body, d *ssa.Defer, stack []*ssa.Defer) bool {
	if b.end == 0 || p.site == nil {
		return false
	}
	if b.scope[d] == nil || p.test == token.NEQ {
		return true
	}
	return p.test == 0 && b.replacesPayload(d, stack)
}
