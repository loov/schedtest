package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// An outside reader must finish each reduction without pausing. A
// partial sum or a saved element address would pin the workers.
func (c *compiler) rowObserver(e entry, positions map[*cell]bool) bool {
	if c.memory || c.metered || len(c.ops) > 0 || len(c.operandChecks) > 0 {
		return false
	}
	for _, v := range e.captures {
		if v.target != nil && (v.target.body.fn != nil || slices.Contains(c.lanes.columns, v.target)) {
			continue
		}
		if positions[v] || v.indexed || !slices.Contains(c.shared, v) || !(scalar(v.typ) || c.isLocker(v)) {
			return false
		}
	}
	return c.observesRows(e.fn)
}

func (c *compiler) observesRows(fn *ssa.Function) bool {
	fold := laneRangeIndex(fn, c.code)
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			if c.moved[ins] != nil {
				return false
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.MakeInterface, *ssa.BinOp:
			case *ssa.Call:
				// Only complete sums can reach a scheduling point. A
				// partially read column would distinguish the workers.
				if target := x.Call.StaticCallee(); target != nil && target.Object() == c.choose {
					continue
				}
				if use := c.mutex.uses[x]; use.cell != nil {
					if !slices.Contains(c.shared, use.cell) || use.op != c.mutex.lock && use.op != c.mutex.unlock {
						return false
					}
					continue
				}
				if _, ok := c.size(x); ok || extremum(x) != "" {
					continue
				}
				child := c.callee(x)
				if child == nil || len(child.FreeVars) != 0 || len(c.dispatch[x]) != 0 || len(c.calls[child]) != 1 || c.calls[child][0] != x || !c.observesRows(child) {
					return false
				}
			case *ssa.Store:
				if _, ok := x.Addr.(*ssa.Global); !ok || !scalar(x.Val.Type()) {
					return false
				}
			case *ssa.UnOp:
				if x.Op != token.MUL {
					return false
				}
				switch x.X.(type) {
				case *ssa.FreeVar, *ssa.Global, *ssa.IndexAddr:
				default:
					return false
				}
			case *ssa.IndexAddr:
				if !slices.Contains(c.lanes.columns, c.cells[x.X]) || x != fold && !c.columnSum(x) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// A sum is invariant under worker permutations if it reads each row
// exactly once. Follow single-use additions up to the complete sum.
// All the loads must come from the same column without a pause between
// them, including when the actor reloads a captured slice header.
func (c *compiler) columnSum(addr *ssa.IndexAddr) bool {
	if !wordScalar(addr.Type().Underlying().(*types.Pointer).Elem()) {
		return false
	}
	load, ok := singleUser(addr).(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return false
	}
	column := c.cells[addr.X]
	block := addr.Block()
	seen := make(map[int]bool)
	var collect func(ssa.Value) bool
	collect = func(v ssa.Value) bool {
		switch x := v.(type) {
		case *ssa.BinOp:
			return x.Op == token.ADD && x.Block() == block && collect(x.X) && collect(x.Y) && singleUser(x.X) == x && singleUser(x.Y) == x
		case *ssa.UnOp:
			a, ok := x.X.(*ssa.IndexAddr)
			if !ok || a.Block() != block || x.Block() != block || x.Op != token.MUL || c.cells[a.X] != column || singleUser(a) != x {
				return false
			}
			i := nonnegative(a.Index, -1)
			if i < 0 || i >= c.lanes.count || seen[i] {
				return false
			}
			seen[i] = true
			return true
		}
		return false
	}
	var v ssa.Value = load
	for {
		add, ok := singleUser(v).(*ssa.BinOp)
		if !ok || add.Op != token.ADD || add.Block() != block {
			return false
		}
		clear(seen)
		if !collect(add) {
			return false
		}
		if len(seen) == c.lanes.count {
			// For each address, check its own interval up to the sum.
			started := false
			for _, ins := range c.code(block) {
				if ins == add {
					return started
				}
				if ins == addr {
					started = true
				}
				if started {
					switch x := ins.(type) {
					case *ssa.DebugRef, *ssa.IndexAddr:
					case *ssa.UnOp:
						if x.Op != token.MUL {
							return false
						}
					case *ssa.BinOp:
						if x.Op != token.ADD {
							return false
						}
					default:
						return false
					}
				}
			}
			return false
		}
		v = add
	}
}

type laneCode func(*ssa.BasicBlock) []ssa.Instruction

func (g laneCode) instructions(block *ssa.BasicBlock) []ssa.Instruction {
	return slices.DeleteFunc(slices.Clone(g(block)), func(ins ssa.Instruction) bool {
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
	if !aok || addr.X != limit.Call.Args[0] || addr.Index != inc || !lok || load.Op != token.MUL || load.X != addr || !wordType(load.Type()) {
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
type laneFold struct {
	result   ssa.Value
	anyMatch bool
}

func (f *laneFold) conditional(g laneCode, body *ssa.BasicBlock, step []ssa.Instruction, load *ssa.UnOp, acc *ssa.Phi) bool {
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
	update := g.instructions(then)
	if predicate.Op == token.EQL {
		c, ok := predicate.Y.(*ssa.Const)
		if !ok {
			return false
		}
		_, ok = integerValue(c)
		if !ok {
			return false
		}
	}
	if acc == nil {
		done := head.Succs[1]
		f.anyMatch = true
		return predicate.Op == token.EQL && len(update) == 1 && then.Succs[0] == done && len(done.Preds) == 2 && done.Preds[1] == then
	}
	if then.Succs[0] != head || len(head.Preds) != 3 || head.Preds[2] != then || acc.Edges[1] != acc {
		return false
	}
	f.result = acc
	switch predicate.Op {
	case token.GTR:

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

		_, ok = integerValue(c)
		return ok
	}
	return false
}

// laneRangeIndex identifies a complete, order-independent reduction.
// The caller must verify that the operand is the entire column and
// that the loop cannot suspend.
func laneRangeIndex(fn *ssa.Function, code func(*ssa.BasicBlock) []ssa.Instruction) *ssa.IndexAddr {
	if len(fn.Blocks) < 4 || len(fn.Blocks) > 5 {
		return nil
	}
	g := laneCode(code)
	entry := fn.Blocks[0]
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

	before, test, step := g.instructions(entry), g.instructions(head), g.instructions(body)
	if len(before) < 2 {
		return nil
	}
	limit, ok := before[len(before)-2].(*ssa.Call)
	if !ok || builtin(limit) != "len" {
		return nil
	}

	load, acc := laneIterator(head, test, step, limit)
	if load == nil {
		return nil
	}
	before = before[:len(before)-2]
	after := g.instructions(done)
	f := &laneFold{}
	var store *ssa.Store
	switch {
	case len(fn.Blocks) == 4 && len(body.Succs) == 1 && body.Succs[0] == head:
		if acc != nil {
			if len(step) != 4 {
				return nil
			}
			add, ok := step[2].(*ssa.BinOp)
			if !ok || add.Op != token.ADD || add.X != acc || add.Y != load || acc.Edges[1] != add {
				return nil
			}
			f.result = acc
		} else {
			// The accumulator lives in memory. An unconditional reset and
			// a store to the same global enclose only the max operation.
			store = laneMaxStore(before, step, load)
			if store == nil {
				return nil
			}
			f.result = store.Val
		}
	case len(fn.Blocks) == 5 && len(body.Succs) == 2 && body.Succs[1] == head:
		if !f.conditional(g, body, step, load, acc) {
			return nil
		}
		if f.anyMatch {
			if len(after) < 2 {
				return nil
			}
			result, ok := after[0].(*ssa.Phi)
			if !ok || !laneConstant(result.Edges[0], 0) || !laneConstant(result.Edges[1], 1) {
				return nil
			}
			f.result = result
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
			if operand == nil || *operand == f.result {
				continue
			}
			if def, ok := (*operand).(ssa.Instruction); ok && def.Block() != entry && def.Block() != done {
				return nil
			}
		}
	}
	return load.X.(*ssa.IndexAddr)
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
func wordType(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger) != 0
}
