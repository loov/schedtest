package ssac

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type backEdge struct {
	tail, head *ssa.BasicBlock // original loop used for the bound
	from, to   *ssa.BasicBlock // edge after call expansion
	scan       int             // column length for a verified ordered scan
}

// Accept natural loops with a single entry and one increment per trip.
// Count both the ordinary for form (test at the head) and range over
// integers (test at the tail). Range over slices increments before the
// head test, starting from -1.
func (edge backEdge) bound(b *body) (int, bool) {
	if edge.scan != 0 {
		return edge.scan, true
	}
	head, tail := edge.head, edge.tail
	if len(head.Preds) != 2 || !head.Dominates(tail) {
		return 0, false
	}
	back := slices.Index(head.Preds, tail)
	if back < 0 || head.Dominates(head.Preds[1-back]) {
		return 0, false
	}
	for _, ins := range head.Instrs {
		p, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		// With a strict upper bound of the counter's own type,
		// incrementing a value below it cannot wrap.
		if t, ok := p.Type().(*types.Basic); !ok || t.Info()&types.IsInteger == 0 {
			continue
		}
		init, ok := p.Edges[1-back].(*ssa.Const)
		if !ok {
			continue
		}
		start, ok := integerValue(init)
		if !ok || (start != 0 && start != -1) {
			continue
		}
		inc, ok := p.Edges[back].(*ssa.BinOp)
		if !ok || inc.Op != token.ADD || inc.X != p {
			continue
		}
		if one, ok := staticIndex(inc.Y); !ok || one != 1 {
			continue
		}
		for _, test := range []*ssa.BasicBlock{head, tail} {
			branch, ok := test.Instrs[len(test.Instrs)-1].(*ssa.If)
			if !ok {
				continue
			}
			cmp, ok := branch.Cond.(*ssa.BinOp)
			if !ok || cmp.Op != token.LSS || (cmp.X != p && cmp.X != inc) {
				continue
			}
			// A head test must guard every path to the back edge.
			// A tail test must take the back edge on true.
			next := test.Succs[0]
			if test == tail {
				if next != head || cmp.X != inc {
					continue
				}
			} else if len(next.Preds) != 1 || !next.Dominates(tail) {
				continue
			}
			return b.loopLimit(cmp.Y)
		}
	}
	return 0, false
}

func (b *body) loopLimit(v ssa.Value) (int, bool) {
	if n, ok := staticIndex(v); ok {
		return n, true
	}
	call, ok := v.(*ssa.Call)
	if !ok || builtin(call) != "len" {
		return 0, false
	}
	load, ok := call.Call.Args[0].(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return 0, false
	}
	// planViews has seen every actor's stores to this descriptor.
	r := b.views[load.X]
	if r == nil || r.id >= 0 || r.element || r.array {
		return 0, false
	}
	return r.high - r.low, true
}

// A repeated allocation needs a different storage proof. Keep only
// operations that do not allocate backing storage or change its identity.
func (b *body) repeatable(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.IndexAddr, *laneFold, *laneRead:
		return true
	case *ssa.FieldAddr, *ssa.Alloc, *ssa.MakeInterface:
		return b.omit[x]
	case *ssa.BinOp, *ssa.Convert:
		// Even a short loop can double a string on each trip.
		return wordType(ins.(ssa.Value).Type())
	case *ssa.UnOp:
		return x.Op == token.MUL || x.Op == token.NOT || x.Op == token.SUB || x.Op == token.XOR
	case *ssa.Store:
		return scalar(x.Val.Type())
	case *ssa.Phi:
		return scalar(x.Type())
	case *ssa.Extract, *ssa.Field:
		v := x.(ssa.Value)
		return b.results[v] != nil && (wordType(v.Type()) || elementPointer(v.Type()))
	case *ssa.Call:
		if b.results[x] != nil {
			return wordType(x.Type()) || elementPointer(x.Type())
		}
		if op := b.cond[x]; op != nil {
			return op.kind == condWait
		}
		if b.atomic[x] != nil || b.laneMutex[x] || b.leaves[x] != "" || builtin(x) == "len" || builtin(x) == "cap" {
			return true
		}
		return b.end != 0 && (b.index[x] || b.actorMethod(x, "Choose") || b.actorMethod(x, "ChooseNamed") || b.actorMethod(x, "Step"))
	}
	return false
}

// A failed compare-and-swap can retry without a counting induction
// variable. Both the load and the swap park on every trip. Require a
// single natural loop with a read-only retry path and an immediate
// exit on success. A failure then requires another actor's write.
func (edge backEdge) retry(b *body, loop map[*ssa.BasicBlock]bool) bool {
	if b.end == 0 || len(b.loops) != 1 || !edge.head.Dominates(edge.tail) {
		return false
	}
	head := edge.to
	if len(head.Instrs) == 0 || len(head.Succs) != 2 || loop[head.Succs[0]] || !loop[head.Succs[1]] {
		return false
	}
	branch, ok := head.Instrs[len(head.Instrs)-1].(*ssa.If)
	if !ok {
		return false
	}
	cas, ok := branch.Cond.(*ssa.Call)
	if !ok {
		return false
	}
	op := b.atomic[cas]
	if op == nil || op.kind != "CompareAndSwap" {
		return false
	}
	load, ok := cas.Call.Args[1].(*ssa.Call)
	if !ok {
		return false
	}
	read := b.atomic[load]
	if read == nil || read.kind != "Load" || read.field != op.field {
		return false
	}
	var loaded, swapped bool
	for block := range loop {
		for _, ins := range block.Instrs {
			switch ins.(type) {
			case *ssa.BinOp, *ssa.Convert, *ssa.UnOp, *ssa.If, *ssa.Jump, *ssa.Phi:
			case *ssa.Call:
				switch {
				case block == head && ins == load:
					loaded = true
				case block == head && ins == cas:
					swapped = true
				default:
					return false
				}
			default:
				return false
			}
		}
	}
	return loaded && swapped
}

// Bound the work between suspensions by the default model budget.
// Multiply visit counts only for blocks inside each natural loop. This
// accounts for nested loops without multiplying unrelated loops.
func (b *body) checkLoops() {
	if len(b.loops) == 0 && b.observer.rows == 0 {
		return
	}
	const budget = 1 << 20
	visits := map[*ssa.BasicBlock]int{}
	for _, edge := range b.loops {
		at := edge.tail.Instrs[len(edge.tail.Instrs)-1]
		n, ok := edge.bound(b)
		seen := map[*ssa.BasicBlock]bool{}
		var visit func(*ssa.BasicBlock)
		visit = func(block *ssa.BasicBlock) {
			if seen[block] {
				return
			}
			seen[block] = true
			for _, ins := range block.Instrs {
				if !b.repeatable(ins) {
					fail(b.fn, ins, "unsupported operation in loop")
				}
			}
			if block != edge.to {
				for _, pred := range block.Preds {
					visit(pred)
				}
			}
		}
		if edge.scan != 0 {
			// A scan may continue along several back edges. Their
			// trips share one counter, so charge their union once.
			if edge.from != edge.to.Preds[1] {
				continue
			}
			for _, tail := range edge.to.Preds[1:] {
				visit(tail)
			}
		} else {
			visit(edge.from)
		}
		if !ok {
			if !b.waitLoop(edge) && !edge.retry(b, seen) {
				fail(b.fn, at, "need a bounded counting loop, condition wait or atomic retry")
			}
			// One resume can span the tail and the next header at most.
			n = 0
		}
		if n > budget-2 {
			fail(b.fn, at, "loop exceeds instruction budget")
		}
		for block := range seen {
			// Include the final test and a possible initial -1.
			count := max(1, visits[block])
			if count > budget/(n+2) {
				fail(b.fn, at, "loop exceeds instruction budget")
			}
			visits[block] = count * (n + 2)
		}
	}
	left := budget
	for _, block := range b.blocks {
		count := max(1, visits[block])
		if b.elided[block] > left/count {
			fail(b.fn, block.Instrs[0], "loop exceeds instruction budget")
		}
		left -= b.elided[block] * count
		for _, ins := range block.Instrs {
			cost := 1
			if call, ok := ins.(*ssa.Call); ok && b.leaves[call] != "" {
				cost += len(call.Call.StaticCallee().Blocks[0].Instrs)
			}
			if cost > left/count {
				fail(b.fn, ins, "loop exceeds instruction budget")
			}
			left -= cost * count
		}
	}
}
