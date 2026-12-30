package compiler

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Each expansion gets its own destination. The recovered path supplies
// the result to the same return slot as the ordinary return paths.
type helperRecovery struct {
	discard *ssa.Defer
	missing *ssa.Panic
	payload *panicPayload
	closure *ssa.MakeClosure
	landing *ssa.BasicBlock
	assign  bool // failed = recover() != nil also writes false on return
}

func recoveryValue(v bool) *ssa.Const {
	return ssa.NewConst(constant.MakeBool(v), types.Typ[types.Bool])
}

// Recognize a direct recover that only reports whether the helper
// panicked. The conditional form leaves an ordinary result unchanged.
// A second use of the payload, a different store or a callback here
// must go through the ordinary defer checks instead.
func (cells results) recovery(c *ssa.MakeClosure) *helperRecovery {
	if len(cells) != 1 || len(c.Bindings) != 1 || cells[c.Bindings[0]] == nil ||
		!types.Identical(c.Parent().Signature.Results().At(0).Type(), types.Typ[types.Bool]) {
		return nil
	}
	assign, ok := RecoverBool(c)
	if !ok {
		return nil
	}
	return &helperRecovery{closure: c, assign: assign}
}

// RecoverBool matches a direct recover that writes a captured boolean.
// The first result says whether a normal return also writes false.
func RecoverBool(c *ssa.MakeClosure) (assign, ok bool) {
	if len(c.Bindings) != 1 {
		return false, false
	}
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 && len(fn.Blocks) != 3 {
		return false, false
	}
	start := fn.Blocks[0]
	code := recoveryBody(start)
	if len(code) < 3 {
		return false, false
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return false, false
	}
	cmp, ok := code[1].(*ssa.BinOp)
	if !ok || cmp.Op != token.NEQ || cmp.X != call {
		return false, false
	}
	nilValue, ok := cmp.Y.(*ssa.Const)
	if !ok || !nilValue.IsNil() {
		return false, false
	}
	if len(code) == 4 && len(fn.Blocks) == 1 {
		store, ok := code[2].(*ssa.Store)
		ret, returns := code[3].(*ssa.Return)
		if ok && store.Addr == fn.FreeVars[0] && store.Val == cmp && returns && len(ret.Results) == 0 {
			return true, true
		}
		return false, false
	}
	branch, ok := code[2].(*ssa.If)
	if !ok || len(code) != 3 || branch.Cond != cmp || len(start.Succs) != 2 {
		return false, false
	}
	then, done := start.Succs[0], start.Succs[1]
	if len(then.Succs) != 1 || then.Succs[0] != done {
		return false, false
	}
	write, end := recoveryBody(then), recoveryBody(done)
	if len(write) != 2 || len(end) != 1 {
		return false, false
	}
	store, ok := write[0].(*ssa.Store)
	_, jumps := write[1].(*ssa.Jump)
	ret, returns := end[0].(*ssa.Return)
	if !ok || store.Addr != fn.FreeVars[0] || !jumps || !returns || len(ret.Results) != 0 {
		return false, false
	}
	v, ok := store.Val.(*ssa.Const)
	if !ok || v.Value.Kind() != constant.Bool || !constant.BoolVal(v.Value) {
		return false, false
	}
	return false, true
}

func callsRecover(call *ssa.Call) bool {
	f, ok := call.Call.Value.(*ssa.Builtin)
	return ok && f.Object() == types.Universe.Lookup("recover")
}

func recoveryBody(block *ssa.BasicBlock) []ssa.Instruction {
	return slices.DeleteFunc(slices.Clone(block.Instrs), func(ins ssa.Instruction) bool {
		_, debug := ins.(*ssa.DebugRef)
		return debug
	})
}

// A call one level below the deferred function cannot stop its
// caller's panic. Only elide the wrapper when neither function does
// anything else, including observing the result of recover.
func (e *emitter) soleCall(c *ssa.CallCommon) *ssa.Call {
	fn, ok := c.Value.(*ssa.Function)
	if !ok || len(c.Args) != 0 || fn.Pkg != e.root.Pkg || len(fn.FreeVars) != 0 || len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 0 || e.intrinsic == nil || e.intrinsic(fn) {
		return nil
	}
	return SoleCall(fn)
}

// SoleCall returns the only operation of a single-block function
// when it calls another function and discards the result.
func SoleCall(fn *ssa.Function) *ssa.Call {
	if len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 0 {
		return nil
	}
	body := recoveryBody(fn.Blocks[0])
	if len(body) != 2 {
		return nil
	}
	if _, ok := body[1].(*ssa.Return); !ok {
		return nil
	}
	call, _ := body[0].(*ssa.Call)
	return call
}

func (e *emitter) indirectRecovery(d *ssa.Defer) bool {
	call := e.soleCall(&d.Call)
	if call == nil {
		return false
	}
	nested := e.soleCall(&call.Call)
	return nested != nil && callsRecover(nested)
}

func (e *emitter) discardRecovery(d *ssa.Defer) bool {
	call := e.soleCall(&d.Call)
	return call != nil && callsRecover(call)
}
