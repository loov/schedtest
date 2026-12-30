package typed

import (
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
	if len(checks) > 0 {
		return at(fn, checks[0].Pos(), "operand requires a runtime order check")
	}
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
