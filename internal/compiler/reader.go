package compiler

// Only an initial read lock released by an actor can introduce a
// choice of owner. Decide after all groups have registered their
// releases. Unrelated RWMutexes keep their ordinary reader count.
func (e *emitter) planReaders() {
	if !e.locks.Holders || len(e.initialLocks) == 0 {
		return
	}
	for _, b := range e.groups {
		for _, ins := range b.code {
			op := b.mutex[ins]
			if op == nil || op.mode != readLock || op.release {
				continue
			}
			lock := e.initialLocks[op.field]
			if lock != nil && lock.mode == readLock && lock.releaser != nil {
				lock.track = true
			}
		}
	}
}

func (e *emitter) tracksReaders(id int) bool {
	lock := e.initialLocks[id]
	return lock != nil && lock.track
}

// The total includes the anonymous setup lock and any locks left
// behind by actors that have returned. Recompute the choices at offer
// time because readers can enter or leave after RUnlock parks.
func (e *emitter) readerCode() {
	// Each read acquisition runs at most once per actor. checkLoops
	// refuses lock operations on a back edge.
	limit := 0
	for _, b := range e.groups {
		if len(b.readerIDs) > 0 {
			limit = max(limit, len(b.code))
		}
	}
	if limit == 0 {
		return
	}
	e.line("type @readersSSA struct{readers,writer int;owners [%d]%s", len(e.labels), word(limit))
	if e.locks.TryWriter {
		e.line("pending int")
	}
	e.line("}")
	e.line(`
func (m *@readersSSA) choices() int {
	n, anonymous := 0, m.readers
	for id := range m.owners {
		if depth := m.owners[id]; depth != 0 {
			n++
			anonymous -= int(depth)
		}
	}
	if anonymous > 0 { n++ }
	return n
}

// A local release always drops the caller's own lock first. Once
// parked for an owner choice, use the selected actor even if only
// one choice remains. The anonymous choice follows all named ones.
func (m *@readersSSA) release(actor, variant int, choosing bool) bool {
	if !choosing && m.owners[actor] != 0 {
		m.owners[actor]--
	} else {
		if !choosing {
			if m.readers > 1 { return false }
			variant = 0
		}
		for id := range m.owners {
			if m.owners[id] == 0 { continue }
			if variant == 0 {
				m.owners[id]--
				break
			}
			variant--
		}
	}
	m.readers--
	return true
}`)
}
