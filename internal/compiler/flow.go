package compiler

import (
	"fmt"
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
	e.expand(b)
	e.planTables(b)
	e.planChannels(b)
	e.planActorCalls(b)
	e.planPanics(b)
	// The block slices still reference the original instruction stream.
	if len(b.omit) > 0 {
		b.code = slices.DeleteFunc(slices.Clone(b.code), func(ins ssa.Instruction) bool { return b.omit[ins] })
	}
	e.planLeaves(b)
	e.planMutexes(b)
	e.planAtomics(b)
	e.planWaitGroups(b)
}

func (e *emitter) exits(b *body) {
	e.planFaults(b)
	e.expandDefers(b)
	// A recovered panic has become a return. Only escaping faults
	// need storage for the panic and code to format its payload.
	for _, ins := range b.code {
		if p, ok := ins.(*ssa.Panic); ok && !b.impossible[p.Block()] {
			e.panics = true
			switch b.faults[p].(type) {
			case nil, *ssa.IndexAddr:
				e.printf = true
			}
		}
	}
	for op := range b.guards {
		_, index := op.(*ssa.IndexAddr)
		e.panics = true
		e.printf = e.printf || index
	}
	e.checkLocks(b)
}

// A phi operand is a use on one incoming edge. Treating every
// operand as live in the join would save uninitialized registers
// from untaken branches and keep unreachable objects alive.
func (b *body) liveness() {
	// Expanded blocks without loops are already in reverse postorder.
	b.computeLive(len(b.loops) != 0)
}

func (b *body) computeLive(iterate bool) {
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
				for _, slot := range b.merges[next] {
					live[slot.inputs[pred]] = true
				}
				for _, ins := range next.Instrs {
					p, ok := ins.(*ssa.Phi)
					if !ok {
						break
					}
					live[p.Edges[pred]] = true
				}
			}
			for _, ins := range slices.Backward(block.Instrs) {
				if b.omit[ins] {
					continue
				}
				if p, ok := ins.(*ssa.Panic); ok && b.faults[p] != nil {
					// The message needs the original index and slice length,
					// even after a deferred operation suspends the actor.
					switch x := b.faults[p].(type) {
					case *ssa.MakeSlice:
						live[x.Len] = true
					case *ssa.Slice:
						for _, bound := range []ssa.Value{x.Low, x.High, x.Max} {
							if bound != nil {
								live[bound] = true
							}
						}
						if indexedArray(x.X.Type()) == nil {
							live[x.X] = true
						}
					case *ssa.IndexAddr:
						live[x.Index] = true
						if indexedArray(x.X.Type()) == nil {
							live[x.X] = true
						}
					}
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
					if op := b.formats[v]; op != nil {
						for _, a := range op.args {
							live[a] = true
						}
						continue
					}
					if result := b.results[v]; result != nil {
						live[result] = true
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
				if tm := b.timer[ins]; tm != nil {
					if ins == tm.start {
						live[tm.start.Call.Args[0]] = true
					} else {
						live[tm.start] = true
						if op := b.timerChanges[ins]; op != nil {
							if op.reset != nil {
								live[op.reset] = true
							}
							if op.gap {
								b.live[ins] = maps.Clone(live)
							}
						} else if _, recv := ins.(*ssa.UnOp); recv {
							b.live[ins] = maps.Clone(live)
						}
					}
					continue
				}
				if ctrl, ok := ins.(*callControl); ok {
					if ctrl.Reject == "" {
						b.live[ins] = maps.Clone(live)
					}
					// The duration is consumed when parking. Earlier pauses
					// must save it, but the wake itself only needs the deadline.
					if ctrl.sleep != nil {
						live[ctrl.sleep] = true
					}
					continue
				}
				if _, ok := ins.(*onceEnter); ok {
					b.live[ins] = maps.Clone(live)
					continue
				}
				if b.atomic[ins] != nil {
					// Atomic arguments have already been evaluated when the
					// actor parks. Only the memory operation waits for resume.
					for _, v := range ins.(ssa.CallInstruction).Common().Args[1:] {
						live[v] = true
					}
					if b.end != 0 {
						b.live[ins] = maps.Clone(live)
					}
					continue
				}
				if op := b.cond[ins]; op != nil {
					if op.kind != condBroadcast && op.kind != condEntry || op.gap {
						b.live[ins] = maps.Clone(live)
					}
					continue
				}
				if op := b.wait[ins]; op != nil && op.done {
					continue
				}
				if op := b.mutex[ins]; op != nil {
					if !op.release || op.pause {
						b.live[ins] = maps.Clone(live)
					}
					continue
				}
				if x, call := ins.(*ssa.Call); b.comm[ins] != nil || ins == b.closeGate || call && b.clockOps[x] == noClockOp && !b.isLeaf(x) && builtin(x) == "" {
					b.live[ins] = maps.Clone(live)
				}
				// Next has only an iterator operand. Its current values still
				// come from the original map. Include aliases as well.
				if m := b.tables[ins]; m != nil && m.local != nil && m.local != ins {
					live[m.local] = true
				}
				for _, v := range ins.Operands(nil) {
					if *v != nil {
						live[*v] = true
					}
				}
				// Pause before the access. The store operand was already
				// evaluated and must survive an intervening writer.
				if _, memory := b.memory[ins]; memory {
					b.live[ins] = maps.Clone(live)
				}
			}
			for _, slot := range b.merges[block] {
				delete(live, slot)
			}
			if len(live) != len(entry[block]) {
				changed = true
			}
			entry[block] = live
		}
		if !iterate || !changed {
			break
		}
	}
	for _, c := range b.calls {
		c.live = entry[c.landing]
	}
}

// A reference phi must select both the native register and the
// relocatable address from the same predecessor.
func (l *layout) move(p, edge ssa.Value, arg func(ssa.Value) string) (dst, src string) {
	_, ref := l.refs[p]
	return l.moveTo(arg(p), ref, edge, arg)
}

func (l *layout) moveTo(to string, ref bool, edge ssa.Value, arg func(ssa.Value) string) (dst, src string) {
	var from, addr string
	// A private scalar has no pointer register until a helper returns
	// its address. Published cells already have a relocatable register.
	if slot, ok := l.locals[edge]; ok {
		from = "&" + slot.name() + "[0]"
		addr = Fragment("@addrSSA{base:%d}", slot.id)
	} else if id, ok := l.scalars[edge]; ok {
		from = fmt.Sprintf("&s.W%d", id)
		addr = Fragment("@addrSSA{base:%d}", id)
	} else {
		from = arg(edge)
		addr = "a" + from
	}
	if !ref {
		return to, from
	}
	if c, ok := edge.(*ssa.Const); ok && c.IsNil() {
		addr = pattern("@addrSSA{base:@nilSSA}")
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
	// Include effects after every possible return from a shared PC.
	for block, first := range b.shared {
		if pc := last[first]; pc != 0 {
			last[block] = pc
		}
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
	// The emitted prefix also executes for every omitted copy. Its
	// memory effects belong to the incoming PCs of all those copies.
	for block, first := range b.shared {
		if in[first] == nil {
			in[first] = map[int]bool{}
		}
		maps.Copy(in[first], in[block])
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
