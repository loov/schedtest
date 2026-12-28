package ssac

import (
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// Communication or an unbound actor argument can make shareCalls keep
// separate bodies. Prove before expansion that every call of the frame
// target uses this actor and nothing else can introduce a channel op.
func (p *expansion) directFrameActor() bool {
	if p.e.frame == nil || p.end == 0 || p.e.lanes != nil {
		return false
	}
	for _, block := range p.fn.Blocks {
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return,
				*ssa.Store, *ssa.Alloc, *ssa.MakeInterface, *ssa.Slice, *ssa.IndexAddr, *ssa.Extract, *ssa.Panic:
			case *ssa.UnOp:
				switch x.Op {
				case token.MUL, token.NOT, token.XOR, token.SUB:
				default:
					return false
				}
			case *ssa.Call:
				if x.Call.Value == p.e.frame {
					if len(x.Call.Args) == 0 || !p.actors[x.Call.Args[0]] {
						return false
					}
					continue
				}
				if !p.actorMethod(x, "Step") && !p.actorMethod(x, "Choose") && !p.actorMethod(x, "Index") &&
					!p.actorMethod(x, "Fatal") && !p.actorMethod(x, "Fatalf") && !p.e.leaf(x.Call.StaticCallee()) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// Keep one complete body and one leaf per self call. Binding the
// parameters and merging the results at the leaf preserves the uses on
// each call edge. With straight return arms the last suspension before
// returning to the actor is either in the leaf or in the recursive arm.
// A third, silent exit could give a different pause the caller's effects.
func (p *expansion) summarizeTree(fn *ssa.Function, g *invocation, leaf *ssa.BasicBlock, depth, fanout int) bool {
	if !p.directFrames || fn != p.e.frame || p.frameParent == nil || p.frameParent.blocks == nil ||
		len(g.blocks) != 3 || g.ordered != nil || len(g.loops) != 0 || depth >= maxHelperDepth-p.depth {
		return false
	}
	for _, param := range fn.Params[1:] {
		if !wordType(param.Type()) {
			return false
		}
	}
	for result := range fn.Signature.Results().Variables() {
		if !wordType(result.Type()) {
			return false
		}
	}

	// Expansion charges the original body including debug references,
	// even for a specialized leaf. The loop check counts the emitted
	// instructions instead, including the elided guard. A single result
	// leaves a call marker in addition to the jump into each child.
	var work, full, base int
	for _, block := range g.blocks {
		work += len(block.Instrs)
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			full++
			if block == g.blocks[0] || block == leaf {
				base++
			}
		}
	}
	if fn.Signature.Results().Len() == 1 {
		full += fanout
	}

	// One invocation and one leaf's loop cost are already accounted
	// for. If the tree will not fit, expand the next level normally
	// so that the original failing instruction gets the diagnostic.
	left := maxHelperWork - p.work
	extra, cost := 0, base
	for range depth {
		if extra+work > left/fanout {
			return false
		}
		extra = (extra + work) * fanout
		cost = full + fanout*cost
	}
	p.work += extra
	p.elided[p.block] += cost - base
	p.summarized = true
	return true
}
