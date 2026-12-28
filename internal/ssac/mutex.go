package ssac

import (
	"go/token"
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
	try     bool
	setup   bool // this release consumes the initial lock
	pause   bool // release can stop for a gap or reader choice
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

// Setup finishes before any actor can run. Track one acquisition per
// lock and prove that at most one actor can release it. The generated
// world only needs the same lock state as an ordinary acquisition.
type initialLock struct {
	mode     lockMode
	releaser *body
	track    bool
}

func (s *setup) acquireInitial(call *ssa.Call) bool {
	if len(call.Call.Args) != 1 {
		return false
	}
	v := call.Call.Args[0]
	id, ok := s.fields[v]
	if !ok || !s.mutexes[id] {
		return false
	}
	var mode lockMode
	switch {
	case isMutex(s.types[id]) && method(call, v, "Lock"):
		mode = plainLock
	case isRWMutex(s.types[id]) && method(call, v, "Lock"):
		mode = writeLock
	case isRWMutex(s.types[id]) && method(call, v, "RLock"):
		mode = readLock
	default:
		fail(s.root, call, "need direct Lock or RLock in setup")
	}
	if s.initialLocks == nil {
		s.initialLocks = map[int]*initialLock{}
	}
	if s.initialLocks[id] != nil {
		fail(s.root, call, "need one setup acquisition per lock")
	}
	s.initialLocks[id] = &initialLock{mode: mode}
	return true
}

// Only direct locking operations may use a captured mutex address.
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
			case (direct || deferred && op.mode == plainLock) && method(call, v, "Lock"):
			case (direct || deferred) && method(call, v, "Unlock"):
				op.release = true
			case op.mode == writeLock && direct && method(call, v, "RLock"):
				op.mode = readLock
			case op.mode == writeLock && (direct || deferred) && method(call, v, "RUnlock"):
				op.mode, op.release = readLock, true
			case direct && method(call, v, "TryLock"):
				op.try = true
			case direct && op.mode == writeLock && method(call, v, "TryRLock"):
				op.try, op.mode = true, readLock
			default:
				fail(b.fn, use, "unsupported mutex method")
			}
			b.mutex[call] = op
		}
	}
}

// A try-lock proves ownership only on its success edge. Require the
// branch to test the result in the same expanded block, with no
// intervening operation on this lock. Testing a saved result again
// after releasing the lock must not restore ownership.
func (b *body) trySuccess(pred, next *ssa.BasicBlock) *mutexOp {
	if len(pred.Succs) != 2 || pred.Succs[0] == pred.Succs[1] {
		return nil
	}
	branch, ok := pred.Instrs[len(pred.Instrs)-1].(*ssa.If)
	if !ok {
		return nil
	}
	v := branch.Cond
	success := pred.Succs[0] == next
	for {
		if u, ok := v.(*ssa.UnOp); ok && u.Op == token.NOT {
			v, success = u.X, !success
		} else if result := b.results[v]; result != nil {
			v = result
		} else {
			break
		}
	}
	call, ok := v.(*ssa.Call)
	if !ok || !success {
		return nil
	}
	op := b.mutex[call]
	if op == nil || !op.try {
		return nil
	}
	for i := len(pred.Instrs) - 2; i >= 0; i-- {
		ins := pred.Instrs[i]
		if ins == call {
			return op
		}
		if other := b.mutex[ins]; other != nil && other.field == op.field {
			break
		}
	}
	return nil
}

func (op *mutexOp) hold(held map[int]int) {
	if op.mode == readLock {
		held[op.field]++
	} else {
		held[op.field] = -1
	}
}

// Every trip through the tail parks at Lock and leaves the mutex
// released. Require all acquisitions and releases in the actor to be
// direct pairs in that block. Then no path carries ownership around
// the back edge or consumes a setup lock on a second iteration.
func (b *body) lockLoop(edge backEdge) bool {
	if len(b.loops) != 1 || len(b.mutex) == 0 || len(b.cond) != 0 || !edge.head.Dominates(edge.tail) {
		return false
	}
	held, seen := -1, 0
	for _, ins := range edge.from.Instrs {
		op := b.mutex[ins]
		if op == nil {
			continue
		}
		if _, direct := ins.(*ssa.Call); !direct || op.mode != plainLock || op.try {
			return false
		}
		if op.release {
			if held != op.field {
				return false
			}
			held = -1
		} else {
			if held != -1 {
				return false
			}
			held = op.field
		}
		seen++
	}
	return held == -1 && seen == len(b.mutex)
}

func (e *emitter) checkLocks(b *body) {
	if len(b.mutex) == 0 && len(b.cond) == 0 {
		return
	}
	for _, edge := range b.loops {
		if edge.scan != 0 || b.waitLoop(edge) || b.lockLoop(edge) {
			continue
		}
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
	// A lock from setup can be released only if no incoming path
	// has spent it. Local ownership instead needs every path.
	released := map[*ssa.BasicBlock]map[int]bool{}
	quiet := map[*ssa.BasicBlock]bool{}
	for _, block := range b.blocks {
		held := map[int]int{}
		if len(e.initialLocks) != 0 {
			released[block] = map[int]bool{}
		}
		clean, first := true, true
		for _, pred := range block.Preds {
			// A permitted back edge preserves lock ownership through
			// a wait, a column scan or a balanced lock pair.
			if exit[pred] == nil {
				continue
			}
			clean = clean && quiet[pred]
			maps.Copy(released[block], released[pred])
			in := exit[pred]
			if op := b.trySuccess(pred, block); op != nil {
				in = maps.Clone(in)
				op.hold(in)
			}
			if first {
				first = false
				held = maps.Clone(in)
				continue
			}
			for id, n := range held {
				m := in[id]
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
			if op == nil || op.try {
				continue
			}
			switch {
			case op.release && held[op.field] == 0 && e.initialLocks[op.field] != nil:
				lock := e.initialLocks[op.field]
				if op.mode != lock.mode || released[block][op.field] {
					fail(b.fn, ins, "no matching setup lock on every path")
				}
				if b.end-b.first != 1 || lock.releaser != nil && lock.releaser != b {
					fail(b.fn, ins, "need one actor to release a setup lock")
				}
				// A defer can expand at several exits. Give this
				// particular release its own ownership proof.
				release := *op
				release.setup = true
				b.mutex[ins] = &release
				lock.releaser = b
				released[block][op.field] = true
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
			default:
				op.hold(held)
			}
		}
		exit[block] = held
		quiet[block] = clean
	}
}

func (op *mutexOp) label() string {
	if op.try {
		return "try lock"
	}
	if op.release {
		switch op.mode {
		case readLock:
			return "RWMutex.RUnlock"
		case writeLock:
			return "RWMutex.Unlock"
		default:
			return "Mutex.Unlock"
		}
	}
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
func (e *emitter) offerMutex(b *body, g gate, op *mutexOp) {
	e.line("case %d:", g.pc)
	if e.locks.TryWriter && op.mode == writeLock {
		e.line("if s.W%d.pending==id+1 || s.W%d.pending==-(id+1){return %q,1}", op.field, op.field, "RWMutex.writer")
		if !op.try && !op.release {
			e.line("if s.W%d.pending!=0{return %q,0}", op.field, g.label)
		}
	}
	if op.mode == readLock && op.release && e.tracksReaders(op.field) {
		e.line("if s.%s.Foreign{return %q,s.W%d.choices()}", b.actorFrame(), g.label, op.field)
	}
	if op.try || op.release {
		e.line("return %q,1", g.label)
		return
	}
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
		if e.tracksReaders(op.field) {
			e.line("s.W%d.owners[c.Actor]++", op.field)
		}
	case writeLock:
		if e.locks.TryWriter {
			e.line("if s.W%d.writer==0 && s.W%d.pending==0{s.W%d.pending=c.Actor+1;return}", op.field, op.field, op.field)
			e.line("s.W%d.pending=0", op.field)
		}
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
		if e.tracksReaders(op.field) {
			e.line("if !s.W%d.release(c.Actor,c.Variant,f.Foreign){f.Foreign=true;return}", op.field)
		} else {
			e.line("s.W%d.readers--", op.field)
		}
	case writeLock:
		if e.locks.TryWriter {
			g.read |= 1 << op.field
			e.line("if s.W%d.pending==0{s.W%d.writer=0;s.W%d.pending=-(c.Actor+1);return}", op.field, op.field, op.field)
			e.line("s.W%d.pending=0", op.field)
			return
		}
		e.line("s.W%d.writer=0", op.field)
	default:
		e.line("s.W%d=false", op.field)
	}
}
