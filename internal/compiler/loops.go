package compiler

import (
	"fmt"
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
	if it := edge.iterator(); it != nil && b.tables[it] != nil {
		return b.tables[it].capacity, true
	}
	return b.loopLimit(edge.counter().limit)
}

// A successful Next must guard every trip through the body. It consumes
// a key even if the body deletes and reinserts that key. Read the expanded
// branch so two calls to the same helper use their own iterator bindings.
// The original control flow proves dominance.
func (edge backEdge) iterator() *ssa.Next {
	head, tail := edge.head, edge.tail
	expanded := edge.to.Instrs
	if len(expanded) == 0 || len(head.Succs) != 2 || !head.Dominates(tail) || !head.Succs[0].Dominates(tail) {
		return nil
	}
	branch, ok := expanded[len(expanded)-1].(*ssa.If)
	if !ok || branch.Block() != head {
		return nil
	}
	test, ok := branch.Cond.(*ssa.Extract)
	if !ok || test.Index != 0 {
		return nil
	}
	next, ok := test.Tuple.(*ssa.Next)
	if !ok || next.Block() != head {
		return nil
	}
	r, ok := next.Iter.(*ssa.Range)
	if !ok || r.Block() == head || !r.Block().Dominates(head) {
		return nil
	}
	return next
}

// LoopLimit returns the strict upper bound of a counter that advances
// once per trip across tail -> head, or nil if no such proof holds.
// The initial value can be -1. Allow one more visit for the exit test.
func LoopLimit(tail, head *ssa.BasicBlock) ssa.Value {
	return (backEdge{tail: tail, head: head}).counter().limit
}

// LoopIndexLimit returns the strict upper bound of a nonnegative loop
// counter where the head test guards the given use.
func LoopIndexLimit(p *ssa.Phi, use *ssa.BasicBlock) ssa.Value {
	head := p.Block()
	for _, tail := range head.Preds {
		c := (backEdge{tail: tail, head: head}).counter()
		if c.test == p && c.start == 0 && c.headTest && head.Succs[0].Dominates(use) {
			return c.limit
		}
	}
	return nil
}

type loopCounter struct {
	test     ssa.Value
	limit    ssa.Value // nil unless the induction proof succeeded
	start    int
	headTest bool
}

func (edge backEdge) counter() loopCounter {
	head, tail := edge.head, edge.tail
	if len(head.Preds) != 2 || !head.Dominates(tail) {
		return loopCounter{}
	}
	back := slices.Index(head.Preds, tail)
	if back < 0 || head.Dominates(head.Preds[1-back]) {
		return loopCounter{}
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
			return loopCounter{test: cmp.X, limit: cmp.Y, start: int(start), headTest: test != tail}
		}
	}
	return loopCounter{}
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
	if b.tables[ins] != nil {
		switch ins.(type) {
		case *ssa.Lookup, *ssa.Next, *ssa.Call, *ssa.MapUpdate:
			// planTables has reserved space for all distinct keys.
			return true
		}
	}
	if x, ok := ins.(*ssa.Extract); ok && (tableTuple(x.Tuple) || bitPair(x.Tuple)) {
		return scalar(x.Type())
	}
	switch x := ins.(type) {
	case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.IndexAddr, *laneFold, *laneRead, *callControl:
		return true
	case *ssa.FieldAddr, *ssa.Alloc, *ssa.MakeInterface:
		return b.omit[x]
	case *ssa.BinOp, *ssa.Convert:
		// Even a short loop can double a string on each trip.
		return wordType(ins.(ssa.Value).Type().Underlying())
	case *ssa.UnOp:
		return b.timer[x] != nil || x.Op == token.MUL || x.Op == token.NOT || x.Op == token.SUB || x.Op == token.XOR
	case *ssa.Store:
		return scalar(x.Val.Type()) || scalarRow(x.Val.Type())
	case *ssa.Phi:
		return scalar(x.Type())
	case *ssa.Extract, *ssa.Field:
		v := x.(ssa.Value)
		return b.results[v] != nil && (wordType(v.Type()) || elementPointer(v.Type()))
	case *ssa.Call:
		if tm := b.timer[x]; tm != nil {
			return x != tm.start || tm.immediate
		}
		if b.clockOps[x] != noClockOp {
			return true
		}
		if b.results[x] != nil {
			return isTime(x.Type()) || wordType(x.Type()) || elementPointer(x.Type())
		}
		if op := b.cond[x]; op != nil {
			return op.kind == condWait || op.kind == condEntry || op.kind == condPark || op.kind == condBroadcast
		}
		if b.atomic[x] != nil || b.laneMutex[x] || b.isLeaf(x) || builtin(x) == "len" || builtin(x) == "cap" {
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

const instructionBudget = 1 << 20

// Keep small, proven loops free of runtime checks. When the bound
// depends on actor input or spans many pauses, charge the exact
// instructions on the path from this resume to the next gate.
func (b *body) checkLoops() {
	if len(b.loops) == 0 && b.observer.rows == 0 {
		return
	}
	at, reason := b.staticBudget()
	if at == nil {
		return
	}
	if !b.directLoop() {
		fail(b.fn, at, reason)
	}
	b.metered = true
}

// Every instruction needs a one-to-one counterpart in the model.
// Inspect the original actor so an expanded call, a removed defer or
// a local closure cannot silently disappear from the count.
func (b *body) directLoop() bool {
	if b.end == 0 || b.own != nil {
		return false
	}
	for _, block := range b.fn.Blocks {
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Return:
			case *ssa.Phi, *ssa.BinOp, *ssa.Convert:
				if !wordType(ins.(ssa.Value).Type()) {
					return false
				}
			case *ssa.UnOp:
				if !wordType(x.Type()) {
					return false
				}
				switch x.Op {
				case token.MUL:
					if _, ok := b.captures[x.X]; !ok {
						return false
					}
				case token.NOT, token.SUB, token.XOR:
				default:
					return false
				}
			case *ssa.Store:
				if _, ok := b.captures[x.Addr]; !ok || !wordType(x.Val.Type()) {
					return false
				}
			case *ssa.Call:
				if !b.index[x] && !b.actorMethod(x, "Step") && !b.actorMethod(x, "Choose") {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// A branch moves its phi operands as part of the jump. A gate costs
// one instruction both when it parks and when execution resumes there.
func (e *emitter) charge(b *body, ins ssa.Instruction) {
	switch ins.(type) {
	case *ssa.DebugRef, *ssa.Phi:
		return
	}
	message := fmt.Sprintf("model: %s %s: no scheduling point within %d instructions", site(b.fn, ins.Pos()), b.fn.Name(), instructionBudget)
	e.line("if budget==0{s.InstructionLimit=%q;*f=@frame%sSSA{PC:-1};return};budget--", message, b.suffix)
}

// Use expanded blocks so a loop also counts updates in its callees.
func (edge backEdge) walk(f func(*ssa.BasicBlock)) map[*ssa.BasicBlock]bool {
	seen := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock)
	visit = func(block *ssa.BasicBlock) {
		if seen[block] {
			return
		}
		seen[block] = true
		f(block)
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
			return nil
		}
		for _, tail := range edge.to.Preds[1:] {
			visit(tail)
		}
	} else {
		visit(edge.from)
	}
	return seen
}

// Bound the work between suspensions by the default model budget.
// Multiply visit counts only for blocks inside each natural loop. This
// accounts for nested loops without multiplying unrelated loops.
func (b *body) staticBudget() (ssa.Instruction, string) {
	const budget = instructionBudget
	visits := map[*ssa.BasicBlock]int{}
	for _, edge := range b.loops {
		at := edge.tail.Instrs[len(edge.tail.Instrs)-1]
		n, ok := edge.bound(b)
		paired := b.lockLoop(edge)
		seen := edge.walk(func(block *ssa.BasicBlock) {
			for _, ins := range block.Instrs {
				if paired && b.mutex[ins] != nil {
					continue
				}
				if !b.repeatable(ins) {
					fail(b.fn, ins, "unsupported operation in loop")
				}
			}
		})
		if seen == nil {
			continue
		}
		if paired || !ok {
			if !paired && !b.waitLoop(edge) && !edge.retry(b, seen) {
				return at, "need a bounded counting loop, condition wait or atomic retry"
			}
			// Each trip parks so a resume visits each block at most twice.
			n = 0
		}
		if n > budget-2 {
			return at, "loop exceeds instruction budget"
		}
		for block := range seen {
			// Include the final test and a possible initial -1.
			count := max(1, visits[block])
			if count > budget/(n+2) {
				return at, "loop exceeds instruction budget"
			}
			visits[block] = count * (n + 2)
		}
	}
	left := budget
	for _, block := range b.blocks {
		count := max(1, visits[block])
		if b.elided[block] > left/count {
			return block.Instrs[0], "loop exceeds instruction budget"
		}
		left -= b.elided[block] * count
		for _, ins := range block.Instrs {
			cost := 1
			if call, ok := ins.(*ssa.Call); ok {
				cost += b.leaves[call].cost
			}
			if cost > left/count {
				return ins, "loop exceeds instruction budget"
			}
			left -= cost * count
		}
	}
	return nil, ""
}
