package compiler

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
					args := x.Call.Args
					if len(args) == 0 || len(args) != len(p.e.frame.Params) || !p.actors[args[0]] {
						return false
					}
					// Even a later call with a returned pointer would
					// make shareableFrame keep separate bodies.
					for _, arg := range args[1:] {
						if elementPointer(arg.Type()) && !indexedAddress(arg) {
							return false
						}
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

// A shared body needs all possible incoming pauses, parameter
// backings and return backings at each call site.
func treeCovered(fn *ssa.Function, blocks, levels int) bool {
	var params, results int
	for _, param := range fn.Params[1:] {
		if elementPointer(param.Type()) {
			params++
		} else if !wordType(param.Type()) {
			return false
		}
	}
	for result := range fn.Signature.Results().Variables() {
		if elementPointer(result.Type()) {
			results++
		} else if !wordType(result.Type()) {
			return false
		}
	}
	if params == 0 {
		// With straight return arms the first body includes all last
		// pauses. A third arm may return silently even when the leaf
		// pauses. Keep a full child so a preceding pause can flow
		// through that exit to the actor's store.
		return results == 0 && (blocks == 3 || levels >= 2)
	}

	// With two straight arms, one complete child exposes all pauses
	// that can reach a sibling or a parent's accesses on return.
	// With more exits, the first level exposes silent returns and
	// the second exposes every possible last pause and every access
	// before a pause. Keep one more level to connect these across
	// calls, including any intervening silent siblings.
	if levels < 2 || blocks != 3 && levels < 3 || levels < params {
		return false
	}
	// shareableFrame proves every pointer argument of a self call
	// is a parameter. A backing can reach any reachable parameter
	// in at most params-1 hops. Keep the next edge for its return.
	//
	// Each pointer result starts with one leaf parameter. Every
	// deeper expansion unions the leaf with the recursive returns
	// through the same argument mappings. Until this stops changing,
	// at least one result gains a parameter per level. Allow another
	// results*(params-1) levels below the edge for these gains.
	return params == 1 || results <= (levels-params)/(params-1)
}

func (p *expansion) summarizeTree(fn *ssa.Function, g *invocation, leaf *ssa.BasicBlock, depth, fanout int) bool {
	// A deferred closure adds instructions at every return that
	// are absent from the SSA count of the enclosing helper.
	if fn.Recover != nil || !p.directFrames || fn != p.e.frame || p.frameParent == nil || p.frameParent.blocks == nil ||
		g.ordered != nil || len(g.loops) != 0 || depth >= maxHelperDepth-p.depth {
		return false
	}
	if !treeCovered(fn, len(g.blocks), p.depth) {
		return false
	}

	// Expansion charges the original body including debug references,
	// even for a specialized leaf. The loop check counts the emitted
	// instructions instead, including the elided guard. A single result
	// leaves a call marker in addition to the jump into each child.
	var work, full, base int
	for _, block := range g.blocks {
		work += len(block.Instrs)
		inBase := block == g.blocks[0] || leaf.Dominates(block)
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			full++
			if inBase {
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
