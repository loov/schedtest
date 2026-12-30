package typed

import (
	"go/constant"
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
	blocks, checks := o.FixedBlocks(fn)
	if len(checks) > 0 && (c.lanes == nil || c.memory || !c.actors[fn]) {
		return at(fn, checks[0].Pos(), "operand requires a runtime order check")
	}
	c.rowChecks = append(c.rowChecks, checks...)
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
		if test, ok := b.Instrs[len(b.Instrs)-1].(*ssa.If); ok {
			if k, ok := test.Cond.(*ssa.Const); ok {
				if constant.BoolVal(k.Value) {
					visit(b.Succs[0])
				} else {
					visit(b.Succs[1])
				}
				return
			}
		}
		for _, next := range b.Succs {
			visit(next)
		}
	}
	visit(fn.Blocks[0])
	if fn.Recover != nil {
		visit(fn.Recover)
	}
	for _, b := range fn.Blocks {
		if !live[b.Index] {
			c.ordered[b] = nil
		}
	}
}
