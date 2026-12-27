package ssac

// Any try-lock makes the interval before an unlock observable, even
// on a different lock. Keep the decision local to each resume. Only
// actors with releases need to track whether the step already acted.
func (e *emitter) planUnlocks(b *body) {
	if !e.locks.TryLocks {
		return
	}
	if e.lanes != nil {
		fail(e.root, e.lanes.at, "try-locks with symmetric lanes")
	}
	for _, ins := range b.code {
		if op := b.cond[ins]; op != nil {
			fail(b.fn, ins, "condition operation with observable lock state")
		}
		if op := b.mutex[ins]; op != nil && op.release {
			b.unlockGaps = true
		}
	}
	if !b.unlockGaps {
		return
	}
	// A channel handoff can resume in a fresh step without acting.
	// Restrict this path until it can distinguish both delivery orders.
	for _, ins := range b.code {
		if b.comm[ins] != nil {
			fail(b.fn, ins, "channel transfer before an observable unlock")
		}
	}
}

// A positive pending ID reserves the internal writer mutex before
// checking the reader count. A negative ID keeps it reserved during
// release, including after a failed TryLock. Readers can enter during
// either phase. The writer keeps its original frame through both.
func (e *emitter) tryMutex(g *gate, op *mutexOp, result string) {
	g.read |= 1 << op.field
	g.write |= 1 << op.field
	switch op.mode {
	case plainLock:
		e.line("%s=!s.W%d;if %s{s.W%d=true}", result, op.field, result, op.field)
	case readLock:
		e.line("%s=s.W%d.writer==0;if %s{s.W%d.readers++}", result, op.field, result, op.field)
	case writeLock:
		e.line("{mu:=&s.W%d;switch {", op.field)
		e.line("case mu.pending==-(c.Actor+1):mu.pending=0;%s=false", result)
		e.line("case mu.pending==c.Actor+1:")
		e.line("if mu.readers!=0{mu.pending=-(c.Actor+1);return}")
		e.line("mu.pending=0;mu.writer=-1;%s=true", result)
		e.line("case mu.pending!=0 || mu.writer!=0:%s=false", result)
		e.line("default:mu.pending=c.Actor+1;return}}")
	}
}
