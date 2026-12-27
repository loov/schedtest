package ssac

import (
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type mutexOp struct {
	field    int
	release  bool
	deferred bool
}

// Recognize the standard declaration, including type aliases. A
// similarly shaped type can have arbitrary methods.
func isMutex(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	pkg := obj.Pkg()
	return pkg != nil && pkg.Path() == "sync" && pkg.Scope().Lookup("Mutex") == obj
}

// Only direct Lock and Unlock on a captured setup mutex may use its
// address. Prove that the current actor holds a lock on every path
// reaching an unlock. Then no actor can release another actor's lock
// and no runtime ownership or unlock-failure state is needed.
func (e *emitter) planMutexes(b *body) {
	if len(e.mutexes) == 0 {
		return
	}
	b.mutex = map[ssa.Instruction]*mutexOp{}
	for _, use := range b.code {
		if call, ok := use.(*ssa.Call); ok && b.results[call] != nil {
			continue
		}
		for _, arg := range use.Operands(nil) {
			v := *arg
			id, ok := b.captures[v]
			if !ok || !e.mutexes[id] {
				continue
			}
			call, ok := use.(ssa.CallInstruction)
			if !ok || b.end == 0 {
				fail(b.fn, use, "need direct actor mutex operation")
			}
			_, direct := call.(*ssa.Call)
			_, deferred := call.(*ssa.Defer)
			op := &mutexOp{field: id, deferred: deferred}
			switch {
			case direct && method(call, v, "Lock"):
			case (direct || deferred) && method(call, v, "Unlock"):
				op.release = true
			default:
				fail(b.fn, use, "unsupported mutex method")
			}
			b.mutex[call] = op
		}
	}
	if len(b.loops) != 0 {
		for _, ins := range b.code {
			if b.mutex[ins] != nil {
				fail(b.fn, ins, "mutex in a cyclic actor")
			}
		}
		return
	}
	exit := map[*ssa.BasicBlock]map[int]bool{}
	// A single sequence per block makes the defer stack implicit
	// in the program counter, even when a lock spans a pause.
	type pending struct {
		field int
		owner *ssa.Call
	}
	stacks := map[*ssa.BasicBlock][]pending{}
	b.unwind = map[ssa.Instruction][]int{}
	for _, block := range b.blocks {
		held := map[int]bool{}
		var stack []pending
		for i, pred := range block.Preds {
			if i == 0 {
				held = maps.Clone(exit[pred])
				stack = slices.Clone(stacks[pred])
				continue
			}
			if !slices.Equal(stack, stacks[pred]) {
				fail(b.fn, block.Instrs[0], "conditional deferred unlock")
			}
			for id := range held {
				if !exit[pred][id] {
					delete(held, id)
				}
			}
		}
		for _, ins := range block.Instrs {
			op := b.mutex[ins]
			switch ins.(type) {
			case *ssa.Defer:
				if op == nil {
					fail(b.fn, ins, "need a direct deferred mutex unlock")
				}
			case *ssa.RunDefers, *ssa.Panic:
				// Return runs only this invocation's defers. A panic
				// unwinds the entire stack.
				_, panicking := ins.(*ssa.Panic)
				cut := len(stack)
				for cut > 0 && (panicking || stack[cut-1].owner == b.scope[ins]) {
					cut--
				}
				var fields []int
				for _, d := range stack[cut:] {
					fields = append(fields, d.field)
				}
				b.unwind[ins] = fields
				stack = stack[:cut:cut]
			case *ssa.Return:
				if len(stack) != 0 {
					fail(b.fn, ins, "missing deferred unlock")
				}
			}
			if op == nil {
				continue
			}
			if op.release {
				if !held[op.field] {
					fail(b.fn, ins, "unlock without a matching lock on every path")
				}
				delete(held, op.field)
				if op.deferred {
					stack = append(stack, pending{op.field, b.scope[ins]})
				}
			} else {
				held[op.field] = true
			}
		}
		exit[block] = held
		stacks[block] = stack
	}
}
