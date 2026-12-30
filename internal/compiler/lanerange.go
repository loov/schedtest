package compiler

import (
	"go/token"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type laneFoldKind int

const (
	laneSum laneFoldKind = iota
	laneCount
	laneAny
	laneMax
)

type laneResult interface {
	ssa.Value
	ssa.Instruction
}

// A fold reads the packed column in one step. The result has the type
// and source position of the original accumulator. None of the loop's
// temporaries survive, even when the caller pauses with the result.
type laneFold struct {
	laneResult
	kind      laneFoldKind
	slot      int
	target    int64
	increment int64
}

func (f *laneFold) Operands(dst []*ssa.Value) []*ssa.Value { return dst }

func (f *laneFold) lower(e *emitter, result string) {
	workers := e.lanes.workers.suffix
	e.line("%s=0;for i:=range s.Actors%s {v:=s.Actors%s[i].slots.Slot%d", result, workers, workers, f.slot)
	switch f.kind {
	case laneSum:
		e.line("%s+=v", result)
	case laneCount:
		e.line("if v==%d{%s+=%d}", f.target, result, f.increment)
	case laneAny:
		e.line("if v==%d{%s=1;break}", f.target, result)
	case laneMax:
		e.line("if v>%s{%s=v}", result, result)
	}
	e.line("}")
}

func laneInstructions(g *invocation, block *ssa.BasicBlock) []ssa.Instruction {
	return slices.DeleteFunc(slices.Clone(g.code(block)), func(ins ssa.Instruction) bool {
		_, debug := ins.(*ssa.DebugRef)
		return debug
	})
}

func laneConstant(v ssa.Value, want int64) bool {
	c, ok := v.(*ssa.Const)
	if !ok {
		return false
	}
	n, ok := integerValue(c)
	return ok && n == want
}

// Check the index on every back edge, including the path skipping
// the update. A second phi can carry a zero-based accumulator.
func laneIterator(head *ssa.BasicBlock, test, step []ssa.Instruction, limit *ssa.Call) (*ssa.UnOp, *ssa.Phi) {
	if (len(test) != 4 && len(test) != 5) || len(step) < 3 {
		return nil, nil
	}
	column := limit.Call.Args[0]
	inc, iok := test[len(test)-3].(*ssa.BinOp)
	cmp, cok := test[len(test)-2].(*ssa.BinOp)
	branch, bok := test[len(test)-1].(*ssa.If)
	if !iok ||
		!cok || cmp.Op != token.LSS || cmp.X != inc || cmp.Y != limit ||
		!bok || branch.Cond != cmp {
		return nil, nil
	}
	index := scanIndex(head, inc)
	if index == nil {
		return nil, nil
	}
	addr, aok := step[0].(*ssa.IndexAddr)
	load, lok := step[1].(*ssa.UnOp)
	if !aok || addr.X != column || addr.Index != inc || !lok || load.Op != token.MUL || load.X != addr || !wordType(load.Type()) {
		return nil, nil
	}
	var acc *ssa.Phi
	for _, ins := range test[:len(test)-3] {
		if ins == index {
			continue
		}
		phi, ok := ins.(*ssa.Phi)
		if !ok || !laneConstant(phi.Edges[0], 0) || !wordType(phi.Type()) {
			return nil, nil
		}
		acc = phi
	}
	return load, acc
}

// A comparison can update the accumulator and continue, or return
// the same successful result for a match at any position.
func (f *laneFold) conditional(g *invocation, body *ssa.BasicBlock, step []ssa.Instruction, load *ssa.UnOp, acc *ssa.Phi) bool {
	if len(step) != 4 {
		return false
	}
	predicate, pok := step[2].(*ssa.BinOp)
	cond, bok := step[3].(*ssa.If)
	if !pok || predicate.X != load || !bok || cond.Cond != predicate {
		return false
	}
	then, head := body.Succs[0], body.Succs[1]
	if len(then.Preds) != 1 || len(then.Succs) != 1 {
		return false
	}
	update := laneInstructions(g, then)
	if predicate.Op == token.EQL {
		c, ok := predicate.Y.(*ssa.Const)
		if !ok {
			return false
		}
		f.target, ok = integerValue(c)
		if !ok {
			return false
		}
	}
	if acc == nil {
		done := head.Succs[1]
		f.kind = laneAny
		return predicate.Op == token.EQL && len(update) == 1 && then.Succs[0] == done && len(done.Preds) == 2 && done.Preds[1] == then
	}
	if then.Succs[0] != head || len(head.Preds) != 3 || head.Preds[2] != then || acc.Edges[1] != acc {
		return false
	}
	f.laneResult = acc
	switch predicate.Op {
	case token.GTR:
		f.kind = laneMax
		return len(update) == 1 && predicate.Y == acc && acc.Edges[2] == load
	case token.EQL:
		if len(update) != 2 {
			return false
		}
		add, ok := update[0].(*ssa.BinOp)
		if !ok || add.Op != token.ADD || add.X != acc || acc.Edges[2] != add {
			return false
		}
		c, ok := add.Y.(*ssa.Const)
		if !ok {
			return false
		}
		f.kind = laneCount
		f.increment, ok = integerValue(c)
		return ok
	}
	return false
}

type laneRange struct {
	column             ssa.Value
	addr               *ssa.IndexAddr
	before, after      []ssa.Instruction
	fold               *laneFold
	store              *ssa.Store
	done               *ssa.BasicBlock
	testCost, stepCost int
}

// LaneRangeIndex identifies a complete, order-independent reduction.
// The caller must verify that the operand is the entire column and
// that the loop cannot suspend.
func LaneRangeIndex(fn *ssa.Function, code func(*ssa.BasicBlock) []ssa.Instruction) *ssa.IndexAddr {
	if len(fn.Blocks) < 4 || len(fn.Blocks) > 5 {
		return nil
	}
	g := &invocation{blocks: fn.Blocks, ordered: make(map[*ssa.BasicBlock][]ssa.Instruction)}
	for _, b := range fn.Blocks {
		g.ordered[b] = code(b)
	}
	if r := matchLaneRange(g); r != nil {
		return r.addr
	}
	return nil
}

func matchLaneRange(g *invocation) *laneRange {
	entry := g.blocks[0]
	if len(entry.Succs) != 1 {
		return nil
	}
	head := entry.Succs[0]
	if len(head.Succs) != 2 || len(head.Preds) < 2 || head.Preds[0] != entry {
		return nil
	}
	body, done := head.Succs[0], head.Succs[1]
	if len(done.Succs) != 0 || len(body.Preds) != 1 || head.Preds[1] != body || done.Preds[0] != head {
		return nil
	}

	before, test, step := laneInstructions(g, entry), laneInstructions(g, head), laneInstructions(g, body)
	if len(before) < 2 {
		return nil
	}
	limit, ok := before[len(before)-2].(*ssa.Call)
	if !ok || builtin(limit) != "len" {
		return nil
	}
	column := limit.Call.Args[0]
	load, acc := laneIterator(head, test, step, limit)
	if load == nil {
		return nil
	}
	before = before[:len(before)-2]
	after := laneInstructions(g, done)
	f := &laneFold{}
	var store *ssa.Store
	switch {
	case len(g.blocks) == 4 && len(body.Succs) == 1 && body.Succs[0] == head:
		if acc != nil {
			if len(step) != 4 {
				return nil
			}
			add, ok := step[2].(*ssa.BinOp)
			if !ok || add.Op != token.ADD || add.X != acc || add.Y != load || acc.Edges[1] != add {
				return nil
			}
			f.kind, f.laneResult = laneSum, acc
		} else {
			// The accumulator lives in memory. An unconditional reset and
			// a store to the same global enclose only the max operation.
			store = laneMaxStore(before, step, load)
			if store == nil {
				return nil
			}
			f.kind, f.laneResult = laneMax, store.Val.(*ssa.Call)
		}
	case len(g.blocks) == 5 && len(body.Succs) == 2 && body.Succs[1] == head:
		if !f.conditional(g, body, step, load, acc) {
			return nil
		}
		if f.kind == laneAny {
			if len(after) < 2 {
				return nil
			}
			result, ok := after[0].(*ssa.Phi)
			if !ok || !laneConstant(result.Edges[0], 0) || !laneConstant(result.Edges[1], 1) {
				return nil
			}
			f.laneResult = result
			after = after[1:]
		}

	default:
		return nil
	}
	if len(after) == 0 {
		return nil
	}
	if _, phi := after[0].(*ssa.Phi); phi {
		return nil
	}

	// The accumulator is the only result that can leave the loop.
	// In particular, a successful search must not expose its index.
	for _, ins := range after {
		for _, operand := range ins.Operands(nil) {
			if operand == nil || *operand == f.laneResult {
				continue
			}
			if def, ok := (*operand).(ssa.Instruction); ok && def.Block() != entry && def.Block() != done {
				return nil
			}
		}
	}
	r := &laneRange{
		column: column, addr: load.X.(*ssa.IndexAddr),
		before: before, after: after, fold: f, store: store, done: done,
		testCost: len(test), stepCost: len(step),
	}
	if len(body.Succs) == 2 {
		r.stepCost += len(g.code(body.Succs[0]))
	}
	return r
}

// Replace a single range over a known column. Code before and
// after the loop still goes through the inliner, including locks.
func (p *expansion) expandLaneRange(g *invocation, args map[ssa.Value]ssa.Value, emit func(ssa.Instruction)) {
	if len(p.observer.columns) == 0 || len(g.blocks) < 4 || len(g.blocks) > 5 || len(g.loops) == 0 {
		return
	}
	r := matchLaneRange(g)
	if r == nil {
		return
	}
	slot, ok := p.observer.columns[args[r.column]]
	if !ok {
		return
	}
	f := r.fold
	f.slot = slot
	for _, ins := range r.before {
		emit(ins)
	}
	// Charge even an early exit for visiting every row.
	n := p.e.lanes.n
	cost := 2 + (n+1)*r.testCost + n*r.stepCost
	p.elided[p.block] += cost - 1 // the fold itself costs one
	p.observer.rows = uint64(1)<<n - 1
	p.code = append(p.code, f)
	args[f.laneResult] = f
	if r.store != nil {
		emit(r.store)
	}
	g.blocks = []*ssa.BasicBlock{r.done}
	g.ordered = map[*ssa.BasicBlock][]ssa.Instruction{r.done: r.after}
}

func laneMaxStore(before, step []ssa.Instruction, load *ssa.UnOp) *ssa.Store {
	if len(before) == 0 || len(step) != 6 {
		return nil
	}
	reset, ok := before[len(before)-1].(*ssa.Store)
	if !ok || !laneConstant(reset.Val, 0) {
		return nil
	}
	if _, ok := reset.Addr.(*ssa.Global); !ok {
		return nil
	}
	read, ok := step[2].(*ssa.UnOp)
	if !ok || read.Op != token.MUL || read.X != reset.Addr {
		return nil
	}
	call, ok := step[3].(*ssa.Call)
	if !ok || builtin(call) != "max" || len(call.Call.Args) != 2 || call.Call.Args[0] != read || call.Call.Args[1] != load {
		return nil
	}
	store, ok := step[4].(*ssa.Store)
	if !ok || store.Addr != read.X || store.Val != call {
		return nil
	}
	return store
}
