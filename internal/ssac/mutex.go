package ssac

import (
	"go/types"
	"maps"

	"golang.org/x/tools/go/ssa"
)

type mutexOp struct {
	field   int
	release bool
}

// Recognize the standard declaration, including type aliases. A
// similarly shaped type can have arbitrary methods.
func isMutex(t types.Type) bool     { return syncType(t, "Mutex") }
func isWaitGroup(t types.Type) bool { return syncType(t, "WaitGroup") }

func syncType(t types.Type, name string) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	pkg := obj.Pkg()
	return pkg != nil && pkg.Path() == "sync" && pkg.Scope().Lookup(name) == obj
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
			op := &mutexOp{field: id}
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
}

func (b *body) checkLocks() {
	if len(b.mutex) == 0 && len(b.cond) == 0 {
		return
	}
	if len(b.loops) != 0 && !b.waitLoop(b.loops[0]) {
		for _, ins := range b.code {
			if b.mutex[ins] != nil || b.cond[ins] != nil {
				fail(b.fn, ins, "mutex in a cyclic actor")
			}
		}
		return
	}
	exit := map[*ssa.BasicBlock]map[int]bool{}
	quiet := map[*ssa.BasicBlock]bool{}
	for _, block := range b.blocks {
		held := map[int]bool{}
		clean, first := true, true
		for _, pred := range block.Preds {
			// A permitted back edge ends with Wait, which preserves
			// ownership and resumes with no prior act.
			if exit[pred] == nil {
				continue
			}
			clean = clean && quiet[pred]
			if first {
				first = false
				held = maps.Clone(exit[pred])
				continue
			}
			for id := range held {
				if !exit[pred][id] {
					delete(held, id)
				}
			}
		}
		for _, ins := range block.Instrs {
			if b.omit[ins] {
				continue
			}
			if len(b.cond) > 0 {
				clean = b.quietAfter(ins, clean)
				if op := b.cond[ins]; op != nil && op.kind == condWait && !held[op.mutex] {
					fail(b.fn, ins, "condition wait without the associated mutex")
				}
			}
			op := b.mutex[ins]
			if op == nil {
				continue
			}
			if op.release {
				if !held[op.field] {
					fail(b.fn, ins, "unlock without a matching lock on every path")
				}
				delete(held, op.field)
			} else {
				held[op.field] = true
			}
		}
		exit[block] = held
		quiet[block] = clean
	}
}
