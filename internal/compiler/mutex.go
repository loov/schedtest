package compiler

import (
	"go/constant"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type mutexUse struct {
	op   types.Object
	cell *cell
}

type mutexOps struct {
	invokeLock, invokeUnlock types.Object
	uses                     map[ssa.Instruction]mutexUse
	typ                      types.Type
	lock, unlock, try        types.Object
	observable               bool
	releases                 []ssa.CallInstruction
}

func mutexMethods(prog *ssa.Program) mutexOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return mutexOps{}
	}
	t := pkg.Pkg.Scope().Lookup("Mutex").Type()
	locker := pkg.Pkg.Scope().Lookup("Locker").Type()
	lock, _, _ := types.LookupFieldOrMethod(locker, false, nil, "Lock")
	unlock, _, _ := types.LookupFieldOrMethod(locker, false, nil, "Unlock")
	return mutexOps{
		typ: t, lock: syncMethod(t, "Lock"), unlock: syncMethod(t, "Unlock"), try: syncMethod(t, "TryLock"),
		invokeLock: lock, invokeUnlock: unlock, uses: map[ssa.Instruction]mutexUse{},
	}
}

func (c *compiler) isLocker(v *cell) bool {
	return v != nil && c.mutex.typ != nil && (types.Identical(v.typ, c.mutex.typ) || c.isRW(v.typ) || v.reader != nil)
}

// The read view shares the writer's storage. Resolve the method before
// scanning defers, which may be the first users of the view we visit.
func (c *compiler) readerView(x *ssa.Call) *cell {
	if c.rw.reader == nil || x.Call.StaticCallee() == nil || x.Call.StaticCallee().Object() != c.rw.reader {
		return nil
	}
	v := c.address(x.Call.Args[0])
	if v == nil || !c.isRW(v.typ) {
		return nil
	}
	alias := &cell{typ: x.Type(), reader: v}
	c.cells[x] = alias
	return alias
}

// A bound try method has no explicit arguments. Its sole free variable
// is the receiver, projected along with the other setup captures.
func (c *compiler) boundTry(fn *ssa.Function) bool {
	if fn == nil || len(fn.FreeVars) != 1 || fn.Object() == nil {
		return false
	}
	switch fn.Object() {
	case c.mutex.try, c.rw.tryRead, c.rw.tryWrite:
		return true
	}
	return false
}

// A Locker call can use the same release path as a direct call only
// when setup resolved its receiver to one concrete mutex. Save that
// decision before emission, including calls registered by defer.
func (c *compiler) mutexCall(x ssa.CallInstruction) bool {
	call := x.Common()
	if c.mutex.typ == nil {
		return false
	}
	var op types.Object
	var receiver ssa.Value
	switch {
	case call.IsInvoke():
		receiver = call.Value
		switch call.Method {
		case c.mutex.invokeLock:
			op = c.mutex.lock
		case c.mutex.invokeUnlock:
			op = c.mutex.unlock
		default:
			return false
		}
	case len(call.Args) == 0 && c.boundTry(c.callbacks[call.Value]):
		fn := c.callbacks[call.Value]
		op, receiver = fn.Object(), fn.FreeVars[0]
	case len(call.Args) == 1 && call.StaticCallee() != nil:
		op, receiver = call.StaticCallee().Object(), call.Args[0]
	default:
		return false
	}
	v := c.address(receiver)
	if !c.isLocker(v) {
		return false
	}
	if call.IsInvoke() {
		if v.reader != nil {
			v = v.reader
			if op == c.mutex.lock {
				op = c.rw.read
			} else {
				op = c.rw.runlock
			}
		} else if c.isRW(v.typ) {
			if op == c.mutex.lock {
				op = c.rw.write
			} else {
				op = c.rw.unlock
			}
		}
	}
	if _, deferred := x.(*ssa.Defer); deferred && op != c.mutex.lock && op != c.mutex.unlock && op != c.rw.unlock && op != c.rw.runlock {
		return false
	}
	switch op {
	case c.mutex.lock:
		if d, ok := x.(*ssa.Defer); ok {
			c.deferOffer(d, "lock")
		} else {
			c.pause(x, "lock", 1)
		}
		c.blocked[c.pc[x]] = v
	case c.rw.read, c.rw.write:
		c.acquireRW(x, mutexUse{op, v})
	case c.mutex.unlock, c.rw.unlock, c.rw.runlock:
		c.mutex.releases = append(c.mutex.releases, x)
	case c.mutex.try, c.rw.tryRead, c.rw.tryWrite:
		c.rw.observable = c.rw.observable || op == c.rw.tryWrite
		c.mutex.observable = true
		c.variable(x.(*ssa.Call))
		c.pause(x, "try lock", 1)
	default:
		return false
	}
	c.mutex.uses[x] = mutexUse{op, v}
	return true
}

// A try in any worker makes a release observable, including releases
// scanned before the try. Delay assigning those gates until all helpers
// have been visited.
func (c *compiler) planUnlocks() {
	for _, x := range c.mutex.releases {
		use := c.mutex.uses[x]
		if !c.mutex.observable && !c.gaps[x] && !(use.op == c.rw.runlock && c.rw.owners[use.cell]) {
			continue
		}
		label := "Mutex.Unlock"
		switch c.mutex.uses[x].op {
		case c.rw.unlock:
			label = "RWMutex.Unlock"
		case c.rw.runlock:
			label = "RWMutex.RUnlock"
		}
		if d, ok := x.(*ssa.Defer); ok {
			c.deferOffer(d, label)
		} else {
			c.pause(x, label, 1)
		}
		c.gaps[x] = true
	}
}

func (c *compiler) emitMutex(x *ssa.Call, use mutexUse) {
	m := use.cell.reference()
	if len(c.gaps) > 0 && c.mutex.observable {
		c.line("acted=true")
	}
	switch use.op {
	case c.mutex.try:
		c.line("%s=!%s;%s=true", c.vars[x], m, m)
	case c.mutex.lock:
		c.line("%s=true", m)
	case c.rw.read, c.rw.tryRead:
		if use.op == c.rw.tryRead {
			c.line("{acquired:=%s.Count>=0&&%s.Writer<=0;%s=acquired;if acquired{", m, m, c.vars[x])
		}
		c.line("%s.Count++", m)
		if c.rw.owners[use.cell] {
			c.line("%s.Owners[id]++", m)
		}
		if use.op == c.rw.tryRead {
			c.line("}}")
		}
	default:
		c.emitUnlock(x, use, "return")
		if len(c.gaps) > 0 && !c.mutex.observable {
			c.line("acted=true")
		}
	}
}

func (c *compiler) emitUnlock(x ssa.CallInstruction, use mutexUse, stop string) {
	m := use.cell.reference()
	invalid, release, msg := "!"+m, m+"=false", "sync: unlock of unlocked mutex"
	switch use.op {
	case c.rw.runlock:
		invalid, release, msg = m+".Count<=0", m+".Count--", "sync: RUnlock of unlocked RWMutex"
	case c.rw.unlock:
		invalid, release, msg = m+".Count!=-1", m+".Count=0", "sync: Unlock of unlocked RWMutex"
	}
	c.line("if %s{", invalid)
	c.recordFault(fault{text: AssertionPrefix(x.Parent(), x.Pos()) + msg})
	c.line("%s};%s", stop, release)
}

// A deferred Lock transfers ownership to the caller if registration
// cannot be bypassed and the only earlier defer is the final recovery.
// A fault or a branch before registration breaks that guarantee.
func (c *compiler) returnedLock(fn *ssa.Function) *cell {
	for _, ins := range c.code(fn.Blocks[0]) {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Alloc, *ssa.MakeClosure:
		case *ssa.Defer:
			if x == c.recoveries[fn].d {
				continue
			}
			if use := c.mutex.uses[x]; use.op == c.mutex.lock {
				return use.cell
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

// If setup holds the mutex, no actor can acquire it until the first
// unmatched release. A single such release by one actor is necessarily
// foreign. Later releases must all have their own local acquisition.
func (c *compiler) setupRelease(ins ssa.Instruction, v *cell) bool {
	if v.indexed || v.initial == nil || !constant.BoolVal(v.initial.Value) || !singleVisit(ins.Block()) {
		return false
	}
	n := 0
	for _, e := range c.entries {
		if e.fn == ins.Parent() {
			n++
		}
	}
	if n != 1 {
		return false
	}
	for _, other := range c.mutex.releases {
		if other != ins && c.mutex.uses[other].cell == v && c.gaps[other] {
			return false
		}
	}
	c.gaps[ins] = true
	return true
}

// A lock order anywhere in the package enables owner tracking. Types
// subject to that order have already been excluded at allocation.
// The remaining releases need no owner choice when every incoming
// path acquired the lock in this invocation. Propagate the minimum
// number of local acquisitions. A loop can lower this number, so
// revisit its users whenever a back edge weakens the proof.
func (c *compiler) localReleases() error {
	if len(c.mutex.releases) == 0 && len(c.cond.join) == 0 {
		return nil
	}
	// A defer reserves an acquisition immediately, but the actor
	// still holds it while entering a later condition wait.
	type count struct{ held, available int }
	type locks = map[mutexUse]count
	acquire := func(m locks, key mutexUse) {
		v := m[key]
		v.held++
		v.available++
		m[key] = v
	}
	returned := map[ssa.Instruction]mutexUse{}
	for _, fn := range c.functions {
		if fn.Recover == nil {
			continue
		}
		mu := c.returnedLock(fn)
		if mu == nil {
			continue
		}
		for _, call := range c.calls[fn] {
			if c.once.calls[call].callback == nil {
				returned[call] = mutexUse{c.mutex.unlock, mu}
			}
		}
	}
	for _, fn := range c.functions {
		held := map[*ssa.BasicBlock]locks{}
		work := []*ssa.BasicBlock{fn.Blocks[0]}
		held[work[0]] = locks{}
		for len(work) > 0 {
			b := work[0]
			work = work[1:]
			owners := maps.Clone(held[b])
			for _, ins := range c.code(b) {
				if lock, ok := returned[ins]; ok {
					acquire(owners, lock)
					continue
				}
				use, ok := c.mutex.uses[ins]
				// The lane proof binds every selection of this column to
				// the actor's row, even across distinct index instructions.
				if ok && use.cell.indexValue != nil {
					use.cell = use.cell.backing
				}
				if c.cond.join[ins] != 0 {
					mu := c.cond.ops[ins].locker.target
					if mu.reader != nil {
						use = mutexUse{c.rw.runlock, mu.reader}
					} else if c.isRW(mu.typ) {
						use = mutexUse{c.rw.unlock, mu}
					} else {
						use = mutexUse{c.mutex.unlock, mu}
					}
					if owners[use].held == 0 {
						return at(fn, ins.Pos(), "condition wait requires a local acquisition")
					}
					continue
				}
				if !ok {
					continue
				}
				switch use.op {
				case c.mutex.lock:
					if _, deferred := ins.(*ssa.Defer); !deferred {
						acquire(owners, mutexUse{c.mutex.unlock, use.cell})
					}
				case c.rw.write:
					acquire(owners, mutexUse{c.rw.unlock, use.cell})
				case c.rw.read:
					acquire(owners, mutexUse{c.rw.runlock, use.cell})
				case c.mutex.unlock, c.rw.unlock, c.rw.runlock:
					n := owners[use]
					if n.available == 0 {
						// TryLock already splits every observable release.
						// Only a read lock can have several possible owners.
						if !c.mutex.observable && use.op != c.rw.runlock {
							if use.op == c.mutex.unlock && c.setupRelease(ins, use.cell) {
								continue
							}
							return at(fn, ins.Pos(), "release requires lock owner tracking")
						}
						if use.op == c.rw.runlock {
							if use.cell.indexed || use.cell.initial == nil || use.cell.initial.Int64() <= 0 || c.lanes != nil {
								return at(fn, ins.Pos(), "need a single setup read lock")
							}
							if c.rw.owners == nil {
								c.rw.owners = map[*cell]bool{}
							}
							c.rw.owners[use.cell] = true
						}
						continue
					}
					n.available--
					if _, deferred := ins.(*ssa.Defer); !deferred {
						n.held--
					}
					owners[use] = n
				}
			}
			succs := c.successors(b)
			for i, to := range succs {
				out := owners
				if i == 0 && len(succs) == 2 {
					if use, ok := c.successfulTry(b); ok {
						out = maps.Clone(owners)
						acquire(out, use)
					}
				}
				prior := held[to]
				if prior == nil {
					held[to] = maps.Clone(out)
				} else {
					changed := false
					for key, n := range prior {
						next := count{min(n.held, out[key].held), min(n.available, out[key].available)}
						if next != n {
							prior[key] = next
							changed = true
						}
					}
					if !changed {
						continue
					}
				}
				work = append(work, to)
			}
		}
	}
	return nil
}

// Only the true edge immediately after the probe establishes a lock.
// A saved result can remain true long after its corresponding unlock.
func (c *compiler) successfulTry(b *ssa.BasicBlock) (mutexUse, bool) {
	code := c.code(b)
	test, ok := code[len(code)-1].(*ssa.If)
	if !ok {
		return mutexUse{}, false
	}
	for _, ins := range slices.Backward(code[:len(code)-1]) {
		if _, ok := ins.(*ssa.DebugRef); ok {
			continue
		}
		if call, ok := ins.(*ssa.Call); ok && test.Cond == call {
			use := c.mutex.uses[call]
			if use.cell == nil {
				break
			}
			switch use.op {
			case c.mutex.try:
				return mutexUse{c.mutex.unlock, use.cell}, true
			case c.rw.tryRead:
				return mutexUse{c.rw.runlock, use.cell}, true
			case c.rw.tryWrite:
				return mutexUse{c.rw.unlock, use.cell}, true
			}
		}
		break
	}
	return mutexUse{}, false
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

func isOnce(t types.Type) bool { return syncType(t, "Once") }
