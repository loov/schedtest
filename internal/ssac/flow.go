package ssac

import (
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

func emptyRecovery(fn *ssa.Function) bool {
	r := fn.Recover
	if r == nil || len(r.Preds) != 0 || len(r.Instrs) != 1 {
		return false
	}
	ret, ok := r.Instrs[0].(*ssa.Return)
	return ok && len(ret.Results) == 0
}

// Use reverse postorder for forward joins. Only scalar phis can carry
// values around a loop, so reference layouts still use a single pass.
func (e *emitter) flow(b *body) {
	if len(b.fn.Blocks) == 0 {
		fail(b.fn, nil, "missing body")
	}
	seen := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock)
	visit = func(block *ssa.BasicBlock) {
		seen[block] = false
		for _, next := range block.Succs {
			done, ok := seen[next]
			if !ok {
				visit(next)
			} else if !done {
				b.loops = append(b.loops, backEdge{block, next})
			}
		}
		seen[block] = true
		b.blocks = append(b.blocks, block)
	}
	visit(b.fn.Blocks[0])
	// A function with defer has an extra recovery block outside
	// normal control flow. Direct deferred Unlock cannot recover.
	reachable := len(b.fn.Blocks)
	if len(e.mutexes) > 0 && emptyRecovery(b.fn) {
		reachable--
	}
	if len(b.blocks) != reachable {
		fail(b.fn, nil, "unreachable block")
	}
	slices.Reverse(b.blocks)
	e.expand(b)
	e.planChannels(b)
	e.planActorCalls(b)
	e.planPanics(b)
	// The block slices still reference the original instruction stream.
	if len(b.omit) > 0 {
		b.code = slices.DeleteFunc(slices.Clone(b.code), func(ins ssa.Instruction) bool { return b.omit[ins] })
	}
	e.planLeaves(b)
	e.planMutexes(b)
	b.liveness()
}

// A phi operand is a use on one incoming edge. Treating every
// operand as live in the join would save uninitialized registers
// from untaken branches and keep unreachable objects alive.
func (b *body) liveness() {
	b.live = make(map[ssa.Instruction]map[ssa.Value]bool)
	entry := make(map[*ssa.BasicBlock]map[ssa.Value]bool)
	// A value may first be used on the next iteration. Propagate
	// uses back to a fixed point before choosing saved registers.
	for {
		changed := false
		for _, block := range slices.Backward(b.blocks) {
			live := map[ssa.Value]bool{}
			for _, next := range block.Succs {
				maps.Copy(live, entry[next])
				pred := slices.Index(next.Preds, block)
				for _, ins := range next.Instrs {
					p, ok := ins.(*ssa.Phi)
					if !ok {
						break
					}
					live[p.Edges[pred]] = true
				}
			}
			for _, ins := range slices.Backward(b.instrs[block]) {
				if b.omit[ins] {
					continue
				}
				if v := b.panics[ins]; v != nil {
					live[v] = true
					continue
				}
				if a := b.assertions[ins]; a != nil {
					for _, v := range a.args {
						live[v] = true
					}
					continue
				}
				if v, ok := ins.(ssa.Value); ok {
					delete(live, v)
					if call, ok := v.(*ssa.Call); ok && b.results[call] != nil {
						live[b.results[call]] = true
						continue
					}
					if b.index[v] {
						continue
					}
				}
				if c := b.comparisons[ins]; c != nil {
					for _, v := range c.fields {
						live[v] = true
					}
					continue
				}
				switch ins.(type) {
				case *ssa.DebugRef, *ssa.Phi:
					continue
				}
				if op := b.mutex[ins]; op != nil && op.release {
					continue
				}
				if x, call := ins.(*ssa.Call); b.comm[ins] != nil || call && b.leaves[x] == "" && (builtin(x) == "" || x == b.afterSend) {
					b.live[ins] = maps.Clone(live)
				}
				for _, v := range ins.Operands(nil) {
					if *v != nil {
						live[*v] = true
					}
				}
			}
			if len(live) != len(entry[block]) {
				changed = true
			}
			entry[block] = live
		}
		if len(b.loops) == 0 || !changed {
			break
		}
	}
}

// A reference phi must select both the native register and the
// relocatable address from the same predecessor.
func (l *layout) phi(p *ssa.Phi, edge ssa.Value, arg func(ssa.Value) string) (dst, src string) {
	from, to := arg(edge), arg(p)
	if _, ok := l.refs[p]; !ok {
		return to, from
	}
	addr := "a" + from
	if c, ok := edge.(*ssa.Const); ok && c.IsNil() {
		addr = "addrSSA{base:nilSSA}"
	}
	return to + ",a" + to, from + "," + addr
}

// The segment after a join can belong to several different scheduling
// points. Propagate its effects to each one. An intervening call starts
// a new segment on that branch only.
type segments struct {
	incoming map[*ssa.BasicBlock]map[int]bool
	active   map[int]bool
	effects  gate
}

// Each block prefix runs under the most recent scheduling point on
// its incoming path. Follow successors until the first suspension,
// including paths back to the same block on the next iteration.
func (b *body) segments() segments {
	last := map[*ssa.BasicBlock]int{}
	for _, g := range b.gates[1:] {
		last[g.block] = g.pc
	}
	in := map[*ssa.BasicBlock]map[int]bool{}
	var reach func(*ssa.BasicBlock, int)
	reach = func(block *ssa.BasicBlock, pc int) {
		if in[block][pc] {
			return
		}
		if in[block] == nil {
			in[block] = map[int]bool{}
		}
		in[block][pc] = true
		if last[block] != 0 {
			return
		}
		for _, next := range block.Succs {
			reach(next, pc)
		}
	}
	reach(b.blocks[0], 0)
	for block, pc := range last {
		for _, next := range block.Succs {
			reach(next, pc)
		}
	}
	return segments{incoming: in}
}

func (s *segments) flush(gates []gate) {
	for pc := range s.active {
		gates[pc].read |= s.effects.read
		gates[pc].write |= s.effects.write
	}
	s.effects = gate{}
}
