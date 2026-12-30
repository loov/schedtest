package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Emit the acyclic region up to the first block reached on every path.
// Only scalar values may differ at the join. Registrations and allocation
// decisions remain in the static setup walk.
func (s *initializer) branch(start *ssa.BasicBlock) (*ssa.BasicBlock, error) {
	begin := len(s.initCode)
	label := func(b *ssa.BasicBlock) string { return fmt.Sprintf("branch%d_%d", begin, b.Index) }
	pending := map[*ssa.BasicBlock]int{}
	var ready []*ssa.BasicBlock
	phis := map[*ssa.Phi]string{}
	writes := map[*cell]string{}
	var before []string
	block := start
	for {
		end := block.Instrs[len(block.Instrs)-1]
		switch x := end.(type) {
		case *ssa.If:
			cond := s.operand(x.Cond)
			if cond == "" {
				return nil, at(x.Parent(), x.Cond.Pos(), "need a scalar condition")
			}
			s.initCode = append(s.initCode, "if "+cond+" {")
		case *ssa.Jump:
		default:
			return nil, at(end.Parent(), end.Pos(), "setup branch exits before rejoining")
		}
		for i, to := range block.Succs {
			if to.Dominates(block) || !start.Dominates(to) {
				return nil, at(end.Parent(), end.Pos(), "need an acyclic setup branch")
			}
			pending[to]++
			if pending[to] == len(to.Preds) {
				ready = append(ready, to)
			}
			var bad *ssa.Phi
			edgeMoves(block, to, func(p *ssa.Phi, v ssa.Value) {
				s.budget--
				expr := s.operand(v)
				if expr == "" || s.budget < 0 {
					bad = p
					return
				}
				if phis[p] == "" {
					phis[p] = s.local(p.Type())
					delete(s.constants, p)
					s.cells[p] = &cell{typ: p.Type(), input: phis[p]}
				}
				s.initCode = append(s.initCode, phis[p]+"="+expr)
			})
			if bad != nil {
				return nil, at(bad.Parent(), bad.Pos(), "need a bounded scalar setup join")
			}
			s.initCode = append(s.initCode, "goto "+label(to))
			if i == 0 && len(block.Succs) == 2 {
				s.initCode = append(s.initCode, "}")
			}
		}
		if len(ready) == 0 {
			return nil, at(end.Parent(), end.Pos(), "missing setup continuation")
		}
		block, ready = ready[0], ready[1:]
		delete(pending, block)
		s.initCode = append(s.initCode, label(block)+":;")
		if len(pending) == 0 {
			s.initCode = slices.Insert(s.initCode, begin, before...)
			return block, nil
		}
		code := s.code(block)
		s.budget -= len(code)
		if s.budget < 0 {
			return nil, at(end.Parent(), end.Pos(), "setup exceeds expansion budget")
		}
		for _, ins := range code[:len(code)-1] {
			switch x := ins.(type) {
			case *ssa.Phi, *ssa.DebugRef:
				continue
			case *ssa.Store:
				dst := s.cells[x.Addr]
				expr := s.operand(x.Val)
				if dst == nil || !scalar(dst.typ) || expr == "" {
					return nil, at(x.Parent(), x.Pos(), "need a scalar setup assignment")
				}
				// Initialize the local before branching in case the chosen arm
				// skips the store. All aliases update this same local.
				if writes[dst] == "" {
					initial := dst.input
					if dst.initial != nil {
						initial = s.expr(dst.initial)
					}
					if initial == "" {
						initial = zeroValue(dst.typ)
					}
					writes[dst] = s.local(dst.typ)
					before = append(before, writes[dst]+"="+initial)
					dst.setInput(writes[dst], nil)
				}
				s.initCode = append(s.initCode, writes[dst]+"="+expr)
				continue
			case *ssa.Call:
				fn := s.callee(x)
				if fn == nil || !arithmeticLeaf(fn) {
					return nil, at(x.Parent(), x.Pos(), "need a pure arithmetic setup call")
				}
			case *ssa.UnOp:
				if x.Op == token.MUL && !scalar(x.Type()) {
					// Capturing the parameter boxes the case pointer. The
					// branch can write its fields but cannot rebind the box.
					if _, ok := x.Type().Underlying().(*types.Pointer); !ok || s.cells[x.X] == nil || s.cells[x.X].target == nil {
						return nil, at(x.Parent(), x.Pos(), "need a scalar or bound pointer load")
					}
				}
			case *ssa.FieldAddr, *ssa.IndexAddr, *ssa.BinOp, *ssa.Convert, *ssa.ChangeType:
			default:
				return nil, at(ins.Parent(), ins.Pos(), "unsupported instruction in case branch")
			}
			if err := s.evaluate(ins); err != nil {
				return nil, err
			}
			// A later store to the same local must leave a previous load intact.
			if x, ok := ins.(*ssa.UnOp); ok && x.Op == token.MUL && writes[s.cells[x.X]] != "" {
				name := s.local(x.Type())
				s.initCode = append(s.initCode, name+"="+s.operand(x))
				s.cells[x] = &cell{typ: x.Type(), input: name}
			}
		}
	}
}
