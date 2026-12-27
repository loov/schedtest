package ssac

import (
	"go/types"
	"maps"

	"golang.org/x/tools/go/ssa"
)

type lockMode uint8

const (
	plainLock lockMode = iota
	readLock
	writeLock
)

type mutexOp struct {
	field   int
	mode    lockMode
	release bool
}

// Recognize the standard declaration, including type aliases. A
// similarly shaped type can have arbitrary methods.
func isMutex(t types.Type) bool     { return syncType(t, "Mutex") }
func isRWMutex(t types.Type) bool   { return syncType(t, "RWMutex") }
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

// Only direct locking operations may use a captured mutex address.
// In particular TryLock would expose intermediate writer phases.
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
			op := &mutexOp{field: id, mode: plainLock}
			if isRWMutex(e.types[id]) {
				op.mode = writeLock
			}
			switch {
			case direct && method(call, v, "Lock"):
			case (direct || deferred) && method(call, v, "Unlock"):
				op.release = true
			case op.mode == writeLock && direct && method(call, v, "RLock"):
				op.mode = readLock
			case op.mode == writeLock && (direct || deferred) && method(call, v, "RUnlock"):
				op.mode, op.release = readLock, true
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
	// Each entry proves exclusive ownership (-1), or the minimum
	// number of read locks held by this actor on all incoming paths.
	// Foreign releases would need a runtime choice of reader.
	exit := map[*ssa.BasicBlock]map[int]int{}
	quiet := map[*ssa.BasicBlock]bool{}
	for _, block := range b.blocks {
		held := map[int]int{}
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
			for id, n := range held {
				m := exit[pred][id]
				if n > 0 && m > 0 {
					held[id] = min(n, m)
				} else if m != n {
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
				if op := b.cond[ins]; op != nil && op.kind == condWait && held[op.mutex] != -1 {
					fail(b.fn, ins, "condition wait without the associated mutex")
				}
			}
			op := b.mutex[ins]
			if op == nil {
				continue
			}
			switch {
			case op.release && op.mode == readLock:
				if held[op.field] <= 0 {
					fail(b.fn, ins, "read unlock without a matching read lock on every path")
				}
				held[op.field]--
			case op.release:
				if held[op.field] != -1 {
					fail(b.fn, ins, "unlock without a matching lock on every path")
				}
				delete(held, op.field)
			case op.mode == readLock:
				held[op.field]++
			default:
				held[op.field] = -1
			}
		}
		exit[block] = held
		quiet[block] = clean
	}
}

func (op *mutexOp) label() string {
	switch op.mode {
	case readLock:
		return "RWMutex.RLock"
	case writeLock:
		return "RWMutex.Lock"
	default:
		return "lock"
	}
}

// A writer reaching Lock has not announced itself yet. On its first
// resume it either takes the lock or claims the next turn. Keep the
// actor's frame at the same gate until all existing readers release.
// writer is zero when free, actor ID + 1 when announced, -1 when held.
func (e *emitter) offerMutex(g gate, op *mutexOp) {
	e.line("case %d:", g.pc)
	switch op.mode {
	case readLock:
		e.line("if s.W%d.writer==0{return %q,1}", op.field, g.label)
	case writeLock:
		e.line("if s.W%d.writer==0 || s.W%d.writer==id+1 && s.W%d.readers==0{return %q,1}", op.field, op.field, op.field, g.label)
	default:
		e.line("if !s.W%d{return %q,1}", op.field, g.label)
	}
	e.line("return %q,0", g.label)
}

func (e *emitter) acquireMutex(g *gate, op *mutexOp) {
	g.read |= 1 << op.field
	g.write |= 1 << op.field
	switch op.mode {
	case readLock:
		e.line("s.W%d.readers++", op.field)
	case writeLock:
		e.line("if s.W%d.readers!=0{s.W%d.writer=c.Actor+1;return}", op.field, op.field)
		e.line("s.W%d.writer=-1", op.field)
	default:
		e.line("s.W%d=true", op.field)
	}
}

func (e *emitter) releaseMutex(g *gate, op *mutexOp) {
	g.write |= 1 << op.field
	switch op.mode {
	case readLock:
		g.read |= 1 << op.field
		e.line("s.W%d.readers--", op.field)
	case writeLock:
		e.line("s.W%d.writer=0", op.field)
	default:
		e.line("s.W%d=false", op.field)
	}
}
