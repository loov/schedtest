package compiler

import (
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type liveSet map[ssa.Value]bool

// Phi inputs belong to the incoming edge. Both liveness and emission
// must use the same predecessor, including the back edge of a swap.
func edgeMoves(from, to *ssa.BasicBlock, move func(*ssa.Phi, ssa.Value)) {
	i := slices.Index(to.Preds, from)
	for _, ins := range to.Instrs {
		phi, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		move(phi, phi.Edges[i])
	}
}

func (c *compiler) liveAcross() map[ssa.Instruction]liveSet {
	after := map[ssa.Instruction]liveSet{}
	entry := map[*ssa.BasicBlock]liveSet{}
	for _, fn := range slices.Concat(c.functions, c.cleanups) {
		for changed := true; changed; {
			changed = false
			for _, b := range slices.Backward(fn.Blocks) {
				live := liveSet{}
				add := func(v ssa.Value) {
					if ins, ok := v.(ssa.Instruction); ok {
						if tm := c.timerOps[ins]; tm != nil && c.vars[v] == "" {
							live[tm.start] = true
						}
					}
					if p := c.views.pool; p != nil && p.local != nil {
						if addr := c.cells[v]; addr != nil && addr.backing == p.local {
							live[p.alloc] = true
						}
					}
					if f := c.cells[v]; f != nil && f.register != nil {
						v = f.register
					}
					// A checked offset can be relative to a dynamic row.
					// Follow views and constant subscripts back to that row.
					for {
						if cell := c.cells[v]; cell != nil && cell.indexValue != nil {
							if cell.indexValue.Parent() != fn {
								return
							}
							v = cell.indexValue
						}
						if c.vars[v] == "" {
							break
						}
						live[v] = true
						index, ok := v.(*ssa.IndexAddr)
						if !ok {
							break
						}
						v = index.X
					}
				}
				for _, next := range b.Succs {
					if len(c.code(next)) == 0 {
						continue
					}
					maps.Copy(live, entry[next])
					edgeMoves(b, next, func(_ *ssa.Phi, v ssa.Value) { add(v) })
				}
				for _, ins := range slices.Backward(c.code(b)) {
					if c.omit[ins] {
						if c.gates[ins] {
							after[ins] = maps.Clone(live)
						}
						continue
					}
					switch x := ins.(type) {
					case *ssa.DebugRef, *ssa.Extract:
						continue
					case *ssa.Phi:
						delete(live, x)
						continue
					case *ssa.Next:
						if m := c.mapOps[x]; m != nil && m.local != nil {
							add(m.local)
						}
					case *ssa.Defer:
						for _, v := range c.capturedOffsets(x) {
							add(v)
						}
					case *ssa.Store:
						if c.localVariable(x.Addr) {
							delete(live, x.Addr)
							add(x.Val)
							continue
						}
					case *ssa.Call:
						if assertion, fails := c.failures[x]; fails {
							clear(live)
							for _, arg := range assertion.args {
								add(arg)
							}
							continue
						}
					}
					if v, ok := ins.(ssa.Value); ok {
						for _, result := range results(v) {
							delete(live, result)
						}
					}
					// Helper arguments already live in the callee and channel
					// operands in the pending transfer when the actor pauses.
					_, call := ins.(*ssa.Call)
					consumed := call && !c.gates[ins] || c.sleeping(ins) || c.comm[ins] != nil || c.dynamic[ins] != nil
					if consumed && c.pc[ins] != 0 {
						after[ins] = maps.Clone(live)
					}
					if x, ok := ins.(*ssa.Call); ok {
						if args, _, ok := c.formats.Lookup(x); ok {
							for _, arg := range args {
								add(arg)
							}
							continue
						}
						for _, store := range c.appends[x] {
							add(store.Val)
						}
					}
					for _, p := range ins.Operands(nil) {
						if p != nil {
							add(*p)
						}
					}
					// Stores and atomic operations consume their inputs on resume,
					// including values whose last use is this very instruction.
					if !consumed && c.pauseSlot(ins) {
						after[ins] = maps.Clone(live)
					}
				}
				if !maps.Equal(entry[b], live) {
					entry[b] = live
					changed = true
				}
			}
		}
	}
	return after
}

func (c *compiler) pauseSlot(ins ssa.Instruction) bool {
	_, exit := ins.(*ssa.RunDefers)
	return c.gates[ins] || exit && c.suspends
}
