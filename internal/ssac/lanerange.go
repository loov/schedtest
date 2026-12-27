package ssac

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Expand a helper's single range sum into the same loads and adds as
// an explicit sum. This keeps the lock and unlock around the loop in
// their original positions without introducing a cyclic continuation.
func (p *expansion) expandLaneRange(g *invocation, args map[ssa.Value]ssa.Value, emit func(ssa.Instruction)) {
	if len(p.observer.columns) == 0 || len(g.blocks) != 4 || len(g.loops) != 1 {
		return
	}
	entry, head, body := g.blocks[0], g.loops[0].head, g.loops[0].tail
	if len(entry.Succs) != 1 || entry.Succs[0] != head || len(head.Succs) != 2 ||
		head.Succs[0] != body || len(body.Succs) != 1 || body.Succs[0] != head {
		return
	}
	done := head.Succs[1]
	if len(done.Succs) != 0 || len(head.Preds) != 2 || head.Preds[0] != entry || head.Preds[1] != body {
		return
	}
	instructions := func(block *ssa.BasicBlock) []ssa.Instruction {
		return slices.DeleteFunc(slices.Clone(g.code(block)), func(ins ssa.Instruction) bool {
			_, debug := ins.(*ssa.DebugRef)
			return debug
		})
	}
	before, test, step := instructions(entry), instructions(head), instructions(body)
	if len(before) < 2 || len(test) != 5 || len(step) != 4 {
		return
	}
	limit, ok := before[len(before)-2].(*ssa.Call)
	if !ok || builtin(limit) != "len" {
		return
	}
	column := limit.Call.Args[0]
	if _, ok := p.observer.columns[args[column]]; !ok {
		return
	}
	inc, iok := test[2].(*ssa.BinOp)
	cmp, cok := test[3].(*ssa.BinOp)
	branch, bok := test[4].(*ssa.If)
	if !iok || inc.Op != token.ADD || !cok || cmp.Op != token.LSS || cmp.X != inc || cmp.Y != limit || !bok || branch.Cond != cmp {
		return
	}
	one, ok := staticIndex(inc.Y)
	if !ok || one != 1 {
		return
	}
	index, ok := inc.X.(*ssa.Phi)
	if !ok || index.Block() != head || index.Edges[1] != inc {
		return
	}
	init, ok := index.Edges[0].(*ssa.Const)
	if !ok {
		return
	}
	if start, ok := integerValue(init); !ok || start != -1 {
		return
	}

	addr, aok := step[0].(*ssa.IndexAddr)
	load, lok := step[1].(*ssa.UnOp)
	add, sok := step[2].(*ssa.BinOp)
	if !aok || addr.X != column || addr.Index != inc || !lok || load.Op != token.MUL || load.X != addr {
		return
	}
	if !sok || add.Op != token.ADD || add.Y != load || !wordType(add.Type()) {
		return
	}
	sum, ok := add.X.(*ssa.Phi)
	if !ok || sum.Block() != head || sum.Edges[1] != add || onlyUser(add) != sum {
		return
	}
	if zero, ok := staticIndex(sum.Edges[0]); !ok || zero != 0 {
		return
	}

	// Only the accumulated value may leave the loop. The induction
	// variable and bound are not available to the continuation.
	for _, ins := range before[:len(before)-2] {
		emit(ins)
	}
	n := p.e.lanes.n
	p.work += len(step) * n
	if p.work > 1<<16 {
		fail(p.fn, limit, "helper expansion exceeds budget")
	}
	for i := range n {
		args[inc] = ssa.NewConst(constant.MakeInt64(int64(i)), types.Typ[types.Int])
		emit(addr)
		emit(load)
		if i == 0 {
			args[sum] = args[load]
			continue
		}
		emit(add)
		args[sum] = args[add]
		if i+1 < n {
			p.observer.partial[args[add]] = true
		}
	}
	delete(args, inc)
	delete(args, addr)
	delete(args, load)
	delete(args, add)
	g.blocks = []*ssa.BasicBlock{done}
}
