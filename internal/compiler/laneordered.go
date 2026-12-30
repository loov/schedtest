package compiler

import (
	"go/constant"
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// An ordered scan keeps the helper's control flow. Only the slice
// length and the element reads change representation. In particular,
// a break can leave a different accumulator for each worker order.
type laneScan struct {
	limit *ssa.Call
	index ssa.Value
	slot  int
	reads map[*ssa.UnOp]bool
}

// The address never becomes a register. Keep the induction variable
// as an explicit operand of the load for liveness.
type laneRead struct {
	laneResult
	index ssa.Value
	slot  int
}

func (r *laneRead) Operands(dst []*ssa.Value) []*ssa.Value {
	return append(dst, &r.index)
}

// A range increments before testing, an ordinary counting loop after
// the body. Every continue must supply the same next index.
func scanIndex(head *ssa.BasicBlock, v ssa.Value) *ssa.Phi {
	var index *ssa.Phi
	var next *ssa.BinOp
	switch x := v.(type) {
	case *ssa.BinOp:
		next = x
		index, _ = x.X.(*ssa.Phi)
		if index == nil || index.Block() != head || !laneConstant(index.Edges[0], -1) {
			return nil
		}
	case *ssa.Phi:
		index = x
		if index.Block() != head || !laneConstant(index.Edges[0], 0) {
			return nil
		}
		next, _ = index.Edges[1].(*ssa.BinOp)
	default:
		return nil
	}
	if next == nil || next.Op != token.ADD || next.X != index || !laneConstant(next.Y, 1) {
		return nil
	}
	for _, edge := range index.Edges[1:] {
		if edge != next {
			return nil
		}
	}
	return index
}

// Prove one guarded pass through a column, possibly over a prefix.
// The only way around the loop is through the induction test. No
// suspension or lock operation can change ownership on a back edge.
func (p *expansion) orderedScan(g *invocation, args map[ssa.Value]ssa.Value) *laneScan {
	if len(p.observer.columns) == 0 || len(g.loops) == 0 || len(g.blocks) < 4 {
		return nil
	}
	entry := g.blocks[0]
	if len(entry.Succs) != 1 {
		return nil
	}
	head := entry.Succs[0]
	if len(head.Succs) != 2 || len(head.Preds) != len(g.loops)+1 || head.Preds[0] != entry || len(head.Succs[0].Preds) != 1 {
		return nil
	}
	body, done := head.Succs[0], head.Succs[1]
	if len(done.Succs) != 0 {
		return nil
	}
	for _, edge := range g.loops {
		if edge.head != head || !body.Dominates(edge.tail) {
			return nil
		}
	}
	branch, ok := head.Instrs[len(head.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	cmp, ok := branch.Cond.(*ssa.BinOp)
	if !ok || cmp.Op != token.LSS || scanIndex(head, cmp.X) == nil {
		return nil
	}
	bound := cmp.Y
	if div, ok := bound.(*ssa.BinOp); ok && div.Op == token.QUO {
		if n, ok := staticIndex(div.Y); !ok || n < 1 {
			return nil
		}
		bound = div.X
	}
	limit, ok := bound.(*ssa.Call)
	if !ok || builtin(limit) != "len" {
		return nil
	}
	column := limit.Call.Args[0]
	slot, ok := p.observer.columns[args[column]]
	if !ok {
		return nil
	}

	scan := &laneScan{limit: limit, index: cmp.X, slot: slot, reads: map[*ssa.UnOp]bool{}}
	for _, block := range g.blocks {
		if block == entry || block == done {
			continue
		}
		for _, ins := range g.code(block) {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.BinOp, *ssa.Convert:
				// The inliner checks the scalar operations and types.
			case *ssa.Call:
				if x != limit {
					return nil
				}
			case *ssa.IndexAddr:
				if x.X != column || x.Index != scan.index || !body.Dominates(block) {
					return nil
				}
				load, ok := onlyUser(x).(*ssa.UnOp)
				if !ok || load.Op != token.MUL || !wordType(load.Type()) || load.Block() != block {
					return nil
				}
				scan.reads[load] = true
			case *ssa.UnOp:
				if _, global := x.X.(*ssa.Global); !global && !scan.reads[x] {
					return nil
				}
			case *ssa.Store:
				if _, global := x.Addr.(*ssa.Global); !global {
					return nil
				}
			default:
				return nil
			}
		}
	}
	if len(scan.reads) == 0 {
		return nil
	}
	for i := range g.loops {
		g.loops[i].scan = p.e.lanes.n
	}
	p.observer.rows = uint64(1)<<p.e.lanes.n - 1
	return scan
}

func (p *expansion) scanInstruction(scan *laneScan, ins ssa.Instruction, args map[ssa.Value]ssa.Value) bool {
	switch x := ins.(type) {
	case *ssa.Call:
		if x == scan.limit {
			args[x] = ssa.NewConst(constant.MakeInt64(int64(p.e.lanes.n)), x.Type())
			p.elided[p.block]++
			return true
		}
	case *ssa.IndexAddr:
		if load, ok := onlyUser(x).(*ssa.UnOp); ok && scan.reads[load] {
			p.elided[p.block]++
			return true
		}
	case *ssa.UnOp:
		if scan.reads[x] {
			r := &laneRead{laneResult: x, index: args[scan.index], slot: scan.slot}
			args[x] = r
			p.code = append(p.code, r)
			return true
		}
	}
	return false
}
