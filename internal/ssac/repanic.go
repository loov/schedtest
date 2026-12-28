package ssac

import "golang.org/x/tools/go/ssa"

// A deferred constant panic can replace the pending exit without
// running any user code at registration. Retain the deferred function's
// original panic site. An intervening call or a second observable effect
// would need its own instructions on every unwind path.
func (e *emitter) replacementPanic(b *body, d *ssa.Defer) *ssa.Panic {
	fn, ok := d.Call.Value.(*ssa.Function)
	if !ok || len(d.Call.Args) != 0 || len(fn.FreeVars) != 0 || len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 0 {
		return nil
	}
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	if decl.Pkg != e.root.Pkg || e.intrinsic == nil || e.intrinsic(fn) {
		return nil
	}
	var box *ssa.MakeInterface
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.MakeInterface:
			if _, literal := x.X.(*ssa.Const); !literal || box != nil {
				return nil
			}
			box = x
		case *ssa.Panic:
			if box == nil || x.X != box {
				return nil
			}
			v := b.panicBox(x).X
			p := *x
			b.recordPanic(&p, v)
			return &p
		default:
			return nil
		}
	}
	return nil
}
