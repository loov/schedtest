package ssac

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A direct assertion uses a private variadic backing. SharedMemory
// still pauses at each heap store, even though the arguments themselves
// are already live at the call. Keep those stores in evaluation order.
func (b *body) assertionMemory(call *ssa.Call) {
	view, stores := literalArgs(call.Call.Args[len(call.Call.Args)-1], call)
	if view == nil {
		return
	}
	if b.argWrites == nil {
		b.argWrites = map[ssa.Instruction]bool{}
	}
	omitLiteral(view, stores, b.argWrites)
	if view.X.(*ssa.Alloc).Heap {
		for _, store := range stores {
			delete(b.omit, store)
		}
	}
}

// Check the original actor bodies before relying on the expanded
// instructions. Closure cells, aggregate copies and result cells can
// disappear during expansion even though their loads and stores would
// be visible to SharedMemory. The expanded code below identifies
// the scalar, slice and map cells that need a pause.
func (e *emitter) memoryBody(b *body, fn *ssa.Function, seen map[*ssa.Function]bool) {
	if seen[fn] {
		return
	}
	seen[fn] = true
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if b.argWrites[ins] || b.assertions[ins] != nil {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.If, *ssa.Jump, *ssa.Return, *ssa.Phi, *ssa.MakeInterface, *ssa.Panic, *ssa.RunDefers:
				continue
			case *ssa.ChangeType:
				if _, ok := x.Type().(*types.Chan); ok {
					continue
				}
			case *ssa.Send, *ssa.Select:
				// planChannels has checked the channel and transfer.
				continue
			case *ssa.Lookup, *ssa.MapUpdate:
				// Map operations are indivisible. planTables checks their
				// bindings, and the load of the map variable gates separately.
				continue
			case *ssa.Range:
				if _, ok := x.X.Type().Underlying().(*types.Map); ok {
					continue
				}
			case *ssa.Next:
				if !x.IsString {
					continue
				}
			case *ssa.Extract:
				// Extracting the result of an expanded call does not
				// read its backing. The call itself is checked below.
				if _, ok := x.Tuple.(*ssa.Call); ok && (scalar(x.Type()) || viewResult(x.Type())) {
					continue
				}
				if tableTuple(x.Tuple) || bitPair(x.Tuple) || channelTuple(x.Tuple) {
					continue
				}
			case *ssa.Alloc:
				if !x.Heap && scalar(x.Type().(*types.Pointer).Elem()) {
					continue
				}
			case *ssa.Slice:
				if t, ok := x.Type().(*types.Slice); ok && scalar(t.Elem()) {
					continue
				}
			case *ssa.FieldAddr:
				// Record binding proves the slot of each field access.
				continue
			case *ssa.IndexAddr:
				if elem := x.Type().(*types.Pointer).Elem(); scalar(elem) || scalarRow(elem) {
					continue
				}
			case *ssa.UnOp:
				if x.Op == token.ARROW {
					continue
				}
				if (b.staticCells[x.X] != nil || condLocker(x.X)) && x.Op == token.MUL {
					continue
				}
				if _, ok := x.Type().Underlying().(*types.Map); ok && x.Op == token.MUL {
					continue
				}
				if t, ok := x.Type().(*types.Slice); ok && x.Op == token.MUL && scalar(t.Elem()) {
					continue
				}
				if timerLoad(x) != nil || isTime(x.Type()) && (x.Op == token.MUL || afterCall(x) != nil) {
					continue
				}
				if scalar(x.Type()) && (x.Op == token.MUL || x.Op == token.NOT || x.Op == token.XOR || x.Op == token.SUB) {
					continue
				}
			case *ssa.Store:
				if t, ok := x.Val.Type().(*types.Slice); ok && scalar(t.Elem()) {
					continue
				}
				if scalar(x.Val.Type()) || isTime(x.Val.Type()) {
					continue
				}
			case *ssa.Call, *ssa.Defer:
				call := x.(ssa.CallInstruction).Common()
				if fn, ok := call.Value.(*ssa.Builtin); ok && len(call.Args) == 1 {
					if _, channel := call.Args[0].Type().(*types.Chan); channel {
						switch fn.Object() {
						case types.Universe.Lookup("close"), types.Universe.Lookup("cap"), types.Universe.Lookup("len"):
							continue
						}
					}
				}
				if c, ok := ins.(*ssa.Call); ok {
					if f, ok := b.bound[c.Call.Value].(*ssa.Function); ok && condThunk(f) {
						continue
					}
					if closure, ok := b.bound[c.Call.Value].(*ssa.MakeClosure); ok {
						e.memoryBody(b, closure.Fn.(*ssa.Function), seen)
						continue
					}
					if mapBuiltin(c) || e.controlled(c) || timerBuiltin(c) || readLocker(c) {
						continue
					}
				}
				// Expansion and planMutexes require a fixed receiver and
				// attach the same operation as a direct lock call.
				if lockerMethod(call, "Lock") || lockerMethod(call, "Unlock") {
					continue
				}
				target := call.StaticCallee()
				if target != nil && e.intrinsic != nil {
					if e.intrinsic(target) {
						continue
					}
					decl := target
					if origin := target.Origin(); origin != nil {
						decl = origin
					}
					if decl.Pkg == e.root.Pkg && len(target.Blocks) > 0 {
						e.memoryBody(b, target, seen)
						continue
					}
				}
			}
			fail(fn, ins, "SharedMemory needs direct scalar operations")
		}
	}
}

// Setup can read or initialize a case field before registering an actor.
// Follow only addresses that the record layout has already resolved.
func (e *emitter) sharedStorage(v ssa.Value) bool {
	for {
		switch x := v.(type) {
		case *ssa.Parameter:
			return len(e.root.Params) == 2 && x == e.root.Params[1]
		case *ssa.Alloc:
			return x.Heap
		case *ssa.FieldAddr:
			if e.records[x.X] == nil {
				return false
			}
			v = x.X
		case *ssa.IndexAddr:
			if e.records[x.X] == nil {
				return false
			}
			v = x.X
		default:
			return false
		}
	}
}

// A setup scalar has a stable world slot even when accessed through
// several helper parameters. A stack allocation needs no pause. Refuse
// other addresses until we can track their identity across resumes.
func (e *emitter) planMemory() {
	if e.lanes != nil || e.frame != nil || len(e.initialLocks) != 0 {
		fail(e.root, nil, "SharedMemory needs fixed actors and scalar accesses")
	}
	for v, id := range e.fields {
		if m := e.tables[id]; m != nil && m.targets == nil {
			switch v.(type) {
			case *ssa.MakeMap, *ssa.Alloc, *ssa.UnOp:
				continue
			}
		}
		t := e.types[id]
		array, backing := t.(*types.Array)
		if e.conditions[id] != nil && condLocker(v) {
			continue
		}
		if !e.sharedStorage(v) || !(scalar(t) || e.conditions[id] != nil || atomicScalar(t) != nil || e.channels[id] != nil || isTime(t) || backing && scalar(array.Elem()) || isWaitGroup(t) || isMutex(t) || isRWMutex(t)) {
			fail(e.root, nil, "SharedMemory needs captured scalar storage, a fixed channel, atomic, Mutex, RWMutex, Cond or WaitGroup")
		}
	}
	words := map[memoryWord]int64{}
	next := int64(e.timerSlots)
	e.memoryBases = make([]int64, len(e.types))
	for id, t := range e.types {
		if a, ok := t.(*types.Array); ok {
			e.memoryBases[id] = next
			next += a.Len()
		}
	}
	accessed := false
	for _, b := range e.groups {
		e.memoryBody(b, b.fn, map[*ssa.Function]bool{})
		b.memory = map[ssa.Instruction]memoryAccess{}
		for _, ins := range b.code {
			var addr ssa.Value
			switch x := ins.(type) {
			case *ssa.UnOp:
				if x.Op != token.MUL {
					continue
				}
				if tm := b.timer[x]; tm != nil {
					accessed = true
					b.memory[ins] = memoryAccess{base: int64(tm.base + b.first), static: true}
					continue
				}
				addr = x.X
			case *ssa.Store:
				if b.argWrites[ins] {
					accessed = true
					b.memory[ins] = memoryAccess{base: next, static: true, private: true}
					next += int64(b.end - b.first)
					continue
				}
				addr = x.Addr
			case *ssa.Call, *ssa.Defer:
				if b.cond[ins] != nil || b.atomic[ins] != nil || b.builtins[ins] != nil || b.assertions[ins] != nil || b.timer[ins] != nil || b.tables[ins] != nil || b.mutex[ins] != nil || b.wait[ins] != nil {
					continue
				}
				if c, ok := ins.(*ssa.Call); ok && (b.results[c] != nil || b.clockOps[c] != noClockOp || b.leaves[c] != "" || b.index[c] || b.actorMethod(c, "Step") || b.actorMethod(c, "Choose")) {
					continue
				}
				fail(b.fn, ins, "unsupported SharedMemory call")
			default:
				continue
			}
			if a, ok := addr.(*ssa.Alloc); ok && !a.Heap {
				continue
			}
			accessed = true
			if x, ok := addr.(*ssa.IndexAddr); ok {
				// Check the possible backings once planViews has
				// followed assignments between captured headers.
				b.memory[ins] = memoryAccess{element: x}
				continue
			}
			word, ok := e.memoryAddress(b, addr)
			if !ok {
				fail(b.fn, ins, "SharedMemory needs a captured scalar or fixed element address")
			}
			if _, ok := words[word]; !ok {
				words[word] = next
				next++
			}
			b.memory[ins] = memoryAccess{base: words[word], static: word.cell != nil || word.locker != nil}
		}
	}
	// A fully checked actor can need no extra memory gates. Keep
	// synchronization history for lock and wait group operations.
	if !accessed && len(e.mutexes) == 0 && len(e.waitBudget) == 0 {
		for _, b := range e.groups {
			b.memory = nil
		}
	}
}

// Two descriptors can span the same word. Give header reads their own
// identity, but use the absolute array offset for an element even when
// the actor loaded a different descriptor or passed it to a helper.
type memoryWord struct {
	locker *condition
	header *viewCell
	cell   *ssa.Alloc
	field  int
}

// Assign each backing a disjoint range. Its saved element address
// already includes the slice offset and the evaluated index, even
// when another actor has since changed the index variable.
type memoryAccess struct {
	base    int64
	static  bool
	private bool
	element *ssa.IndexAddr
}

func (e *emitter) memoryAddress(b *body, addr ssa.Value) (memoryWord, bool) {
	// The captured pointer and its immutable L field are distinct reads.
	if c := b.lockerReads[addr]; c != nil {
		return memoryWord{locker: c}, true
	}
	// Report the captured variable even for a fixed map or pointer.
	if cell := b.staticCells[addr]; cell != nil {
		return memoryWord{cell: cell}, true
	}
	if id, ok := b.captures[addr]; ok && (scalar(e.types[id]) || isTime(e.types[id])) {
		return memoryWord{field: id}, true
	}
	if r := b.views[addr]; r != nil && r.heap && !r.array && !r.element {
		return memoryWord{header: r}, true
	}
	return memoryWord{}, false
}

// Read the PC and, for array accesses, the address kept for resume.
// The replay callback identifies the word even on equal writes.
func (e *emitter) bindMemoryHistory() {
	e.line("st.BindSSAMemoryHistory(&m,func(s *worldSSA,id int)(int64,string){")
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates[1:] {
			access, ok := b.memory[g.at]
			if !ok {
				continue
			}
			if access.private {
				e.line("case %d:return %d+int64(id-%d),%q", g.pc, access.base, b.first, g.label)
			} else if x := access.element; x != nil {
				i := slices.Index(g.live, ssa.Value(x))
				if i < 0 || g.slots[i] != x {
					fail(b.fn, g.at, "missing suspended element address")
				}
				ids := b.layout.refs[x].slots
				if len(ids) == 0 {
					fail(b.fn, g.at, "missing shared array backing")
				}
				e.line("case %d:addr:=s.%s.%s", g.pc, b.actorFrame(), b.names[x])
				if len(ids) > 1 {
					e.line("switch addr.base{")
				}
				for _, id := range ids {
					if id < 0 || id >= e.setupFields {
						fail(b.fn, g.at, "SharedMemory needs fixed setup arrays")
					}
					if a, ok := e.types[id].(*types.Array); !ok || !scalar(a.Elem()) {
						fail(b.fn, g.at, "SharedMemory needs scalar array elements")
					}
					if len(ids) > 1 {
						e.line("case %d:", id)
					}
					e.line("return %d+int64(addr.off),%q", e.memoryBases[id], g.label)
				}
				if len(ids) > 1 {
					e.line("default:panic(\"invalid shared array\")}")
				}
			} else {
				e.line("case %d:return %d,%q", g.pc, access.base, g.label)
			}
		}
		e.line("}")
	})
	e.line(`return 0,""},`)
	if len(e.mutexes) > 0 || len(e.waitBudget) > 0 {
		e.memorySyncs()
	}
	e.line(")")
}

// A gate identifies Wait and Lock. A held mutex becoming free or
// a monotonic counter decreasing identifies a release, including a
// deferred one. An acquire and release can share a single step.
func (e *emitter) memorySyncs() {
	e.line("func(s,next *worldSSA,id int,note func(int,string)){")
	e.byGroup("id", func(b *body) {
		e.line("switch s.%s.PC{", b.actorFrame())
		for _, g := range b.gates[1:] {
			if op := b.wait[g.at]; op != nil && !op.done {
				e.line(`case %d:note(%d,"wait")`, g.pc, op.field)
			}
			op := b.mutex[g.at]
			if c := b.cond[g.at]; c != nil && c.kind == condWait {
				op = c.lock()
			}
			if op != nil && !op.release {
				e.line("case %d:", g.pc)
				if e.locks.TryLocks {
					// Acquisitions and releases now run separately. A failed
					// attempt or an internal writer reservation changes no
					// ownership, even if a different actor holds the lock.
					switch op.mode {
					case plainLock:
						e.line(`if !s.W%[1]d && next.W%[1]d{note(%[1]d,"lock")}`, op.field)
					case readLock:
						e.line(`if next.W%[1]d.readers>s.W%[1]d.readers{note(%[1]d,"rlock")}`, op.field)
					case writeLock:
						e.line(`if s.W%[1]d.writer>=0 && next.W%[1]d.writer<0{note(%[1]d,"lock")}`, op.field)
					default:
						fail(b.fn, g.at, "unsupported shared lock mode")
					}
					continue
				}
				switch op.mode {
				case plainLock:
					e.line(`note(%[1]d,"lock");if !next.W%[1]d{note(%[1]d,"unlock")}`, op.field)
				case readLock:
					e.line(`note(%[1]d,"rlock");if next.W%[1]d.readers==s.W%[1]d.readers{note(%[1]d,"runlock")}`, op.field)
				case writeLock:
					// A positive writer is still waiting for readers.
					e.line(`if next.W%[1]d.writer<=0{note(%[1]d,"lock");if next.W%[1]d.writer==0{note(%[1]d,"unlock")}}`, op.field)
				default:
					fail(b.fn, g.at, "unsupported shared lock mode")
				}
			}
		}
		e.line("}")
	})
	for id, t := range e.types {
		switch {
		case isMutex(t):
			e.line(`if s.W%d&&!next.W%d{note(%d,"unlock")}`, id, id, id)
		case isRWMutex(t):
			e.line(`if s.W%[1]d.writer<0&&next.W%[1]d.writer==0{note(%[1]d,"unlock")}`, id)
			e.line(`if s.W%[1]d.readers>next.W%[1]d.readers{note(%[1]d,"runlock")}`, id)
		case isWaitGroup(t):
			e.line(`if s.W%d!=next.W%d{note(%d,"done")}`, id, id, id)
		}
	}
	e.line("},")
}
