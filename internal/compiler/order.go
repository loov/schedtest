package compiler

import (
	"go/constant"
	"go/token"
	"go/types"
	"maps"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// The Go compiler can evaluate a call before loading an earlier
// operand of the same expression. Use one instruction stream for
// scheduling, liveness, code generation and journal analysis.
func (c *compiler) order(fn *ssa.Function) error {
	// Inspect the body only after ruling out a modeled operation. Local
	// contract stubs also have ordinary, compilable Go bodies.
	if c.intrinsic != nil && c.intrinsic(fn) {
		return at(fn, fn.Pos(), "modeled operation requires a dedicated implementation")
	}
	var o *flow.Order
	var err error
	if c.operands != nil {
		o, err = c.operands(fn)
	} else {
		o, err = flow.OrderOperands(fn, func(t types.Type) bool { return !scalar(t) })
	}
	if err != nil {
		return at(fn, fn.Pos(), err.Error())
	}
	blocks, checks := o.TypedBlocks(fn, c.memory)
	if len(checks) > 0 && !c.actors[fn] {
		return at(fn, checks[0].Pos(), "operand requires a runtime order check")
	}
	c.operandChecks = append(c.operandChecks, checks...)
	maps.Copy(c.ordered, blocks)
	for b, code := range blocks {
		for _, ins := range code {
			if ins.Block() != b {
				c.moved[ins] = b
			}
		}
	}
	return nil
}

// A captured map has a fixed identity. A literal-key lookup also
// stays fixed when the sole actor reaches it once and every map
// mutation is in a later block. A helper that mutates a map rules
// out this proof, even if the helper receives the map through aliases.
func (c *compiler) stableMapRead(ins ssa.Instruction) bool {
	if len(c.entries) != 1 || c.entries[0].fn != ins.Parent() {
		return false
	}
	switch x := ins.(type) {
	case *ssa.UnOp:
		return x.Op == token.MUL && c.mapAt(x) != nil
	case *ssa.Lookup:
		_, literal := x.Index.(*ssa.Const)
		if !literal || c.mapAt(x.X) == nil || !singleVisit(x.Block()) {
			return false
		}
	default:
		return false
	}
	for op := range c.mapOps {
		switch op.(type) {
		case *ssa.Lookup, *ssa.Next, *ssa.Range:
			continue
		case *ssa.Call, *ssa.MapUpdate:
			if op.Parent() != ins.Parent() || op.Block() == ins.Block() || !ins.Block().Dominates(op.Block()) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *compiler) code(b *ssa.BasicBlock) []ssa.Instruction {
	if code, ok := c.ordered[b]; ok {
		return code
	}
	return b.Instrs
}

func (c *compiler) containing(ins ssa.Instruction) []ssa.Instruction {
	if b := c.moved[ins]; b != nil {
		return c.code(b)
	}
	return c.code(ins.Block())
}

// Keep the SSA intact. Referrers still lists uses in the discarded
// suffix, so record which instructions no longer need their operands.
func (c *compiler) truncate(b *ssa.BasicBlock, n int) {
	code := c.code(b)
	for _, ins := range code[n:] {
		if c.pruned == nil {
			c.pruned = make(map[ssa.Instruction]bool)
		}
		c.pruned[ins] = true
	}
	c.ordered[b] = code[:n]
}

// SSA retains branches guarded by compile-time flags. A disabled path
// may refer to a callback whose body was never included in the model.
// Share the filtered instruction stream without modifying the SSA.
func (c *compiler) prune(fn *ssa.Function) {
	live := make([]bool, len(fn.Blocks))
	var visit func(*ssa.BasicBlock)
	visit = func(b *ssa.BasicBlock) {
		if live[b.Index] {
			return
		}
		live[b.Index] = true
		// SSA can retain a continuation after Fatal or a local helper
		// whose only exit is a panic. Drop it before allocating pause
		// sites, otherwise Resume includes unreachable Go statements.
		for i, ins := range c.code(b) {
			if x, ok := ins.(*ssa.Call); ok && c.terminalCall(x) {
				c.truncate(b, i+1)
				return
			}
		}
		for _, next := range c.successors(b) {
			visit(next)
		}
	}
	visit(fn.Blocks[0])
	if fn.Recover != nil {
		visit(fn.Recover)
	}
	for _, b := range fn.Blocks {
		if !live[b.Index] {
			c.truncate(b, 0)
		}
	}
}

// successors follows the compiled terminator. The original SSA can
// retain edges after a terminal call or into a disabled branch.
func (c *compiler) successors(b *ssa.BasicBlock) []*ssa.BasicBlock {
	code := c.code(b)
	if len(code) == 0 {
		return nil
	}
	switch end := code[len(code)-1].(type) {
	case *ssa.If:
		if k, ok := end.Cond.(*ssa.Const); ok {
			if constant.BoolVal(k.Value) {
				return b.Succs[:1]
			}
			return b.Succs[1:]
		}
		return b.Succs
	case *ssa.Jump:
		return b.Succs
	}
	return nil
}

func (c *compiler) terminalCall(x *ssa.Call) bool {
	if reject, ok := c.controls[x]; ok {
		return reject != ""
	}
	fn := x.Call.StaticCallee()
	if fn == nil {
		return false
	}
	if obj := fn.Object(); obj != nil && (obj == c.fatal || obj == c.fatalf) {
		return true
	}
	// A managed intrinsic or an alternative dispatch target can return
	// even when the source declaration has no body or panics.
	if fn.Pkg != c.pkg || fn != c.callee(x) || len(fn.Blocks) == 0 || fn.Recover != nil || c.intrinsic != nil && c.intrinsic(fn) {
		return false
	}
	for _, b := range fn.Blocks {
		if _, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
			return false
		}
	}
	return true
}
