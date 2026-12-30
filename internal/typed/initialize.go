package typed

import (
	"go/constant"
	"go/token"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) known(v ssa.Value) *ssa.Const {
	if k, ok := v.(*ssa.Const); ok {
		return k
	}
	return c.constants[v]
}

// Resolve setup before choosing the layout. Registration in a loop
// produces one entry for each iteration, but each visit must use the
// same bindings for a particular actor body.
func (c *compiler) walkSetup(fn *ssa.Function, visit func(ssa.Instruction) error) error {
	c.constants = map[ssa.Value]*ssa.Const{}
	defer func() { c.constants = nil }()
	budget := 1 << 16
	var pred *ssa.BasicBlock
	block := fn.Blocks[0]
	for {
		budget -= len(block.Instrs)
		if budget < 0 {
			return at(fn, block.Instrs[0].Pos(), "setup exceeds expansion budget")
		}
		if pred != nil {
			// Phi assignments use the old values, even on a loop back edge.
			next := map[ssa.Value]*ssa.Const{}
			edgeMoves(pred, block, func(p *ssa.Phi, v ssa.Value) { next[p] = c.known(v) })
			for p, k := range next {
				if k == nil || !scalar(p.Type()) {
					return at(fn, p.Pos(), "need a constant scalar at setup join")
				}
				c.constants[p] = k
			}
		}
		pred = block
		for _, ins := range c.code(block) {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi:
				continue
			case *ssa.Return:
				return nil
			case *ssa.Jump:
				block = pred.Succs[0]
			case *ssa.If:
				k := c.known(x.Cond)
				if k == nil {
					return at(fn, x.Cond.Pos(), "need a constant setup condition")
				}
				block = pred.Succs[1]
				if constant.BoolVal(k.Value) {
					block = pred.Succs[0]
				}
			default:
				if v, ok := ins.(ssa.Value); ok {
					if k := c.fold(v); k != nil {
						c.constants[v] = k
						continue
					}
				}
				if err := visit(ins); err != nil {
					return err
				}
			}
		}
	}
}

func (c *compiler) fold(v ssa.Value) *ssa.Const {
	if !scalar(v.Type()) {
		return nil
	}
	switch x := v.(type) {
	case *ssa.Call:
		if n, ok := c.size(x); ok {
			return ssa.NewConst(constant.MakeInt64(int64(n)), x.Type())
		}
	case *ssa.UnOp:
		switch x.Op {
		case token.SUB, token.NOT, token.XOR:
			if k := c.known(x.X); k != nil {
				return fixed.SetupConstant(constant.UnaryOp(x.Op, k.Value, 0), x.Type())
			}
		case token.MUL:
			if storage := c.cells[x.X]; storage != nil {
				if storage.initial != nil {
					return storage.initial
				}
				if types.Identical(x.Type(), types.Typ[types.Bool]) {
					return ssa.NewConst(constant.MakeBool(false), x.Type())
				}
				return ssa.NewConst(constant.MakeInt64(0), x.Type())
			}
		}
	case *ssa.Convert:
		if k := c.known(x.X); k != nil && scalar(x.X.Type()) {
			return fixed.SetupConstant(k.Value, x.Type())
		}
	case *ssa.BinOp:
		a, b := c.known(x.X), c.known(x.Y)
		if a == nil || b == nil || !plainBinary(x) {
			return nil
		}
		switch x.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return ssa.NewConst(constant.MakeBool(constant.Compare(a.Value, x.Op, b.Value)), x.Type())
		}
		return fixed.SetupConstant(constant.BinaryOp(a.Value, x.Op, b.Value), x.Type())
	}
	return nil
}
