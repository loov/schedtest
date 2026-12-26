package libmodel

// yield is a scheduling point in an actor and does nothing in setup or
// checks. The interpreter labels the step with op.
func yield(op string) {}

// SyncMap runs in place of sync.Map. The model keeps a sync.Map in one word,
// which holds the state pointer. Each method takes one step like an
// atomic operation. Range visits keys in a fixed order, never Go's
// order, so a program that depends on that order is checked with one
// order only.
type SyncMap struct{ state *mapState }

// mapState lists entries in insertion order until a delete, which moves
// the last entry into the hole.
type mapState struct{ entries []mapEntry }

type mapEntry struct{ key, value any }

// hash panics for a key that Go cannot hash.
func hash(key any) {}

// find returns the index of key or -1. Go hashes the key even when the
// map is empty.
func (m *SyncMap) find(key any) int {
	state := m.state
	hash(key)
	if state == nil {
		return -1
	}
	for i, e := range state.entries {
		if e.key == key {
			return i
		}
	}
	return -1
}

func (m *SyncMap) load(key any) (any, bool) {
	if i := m.find(key); i >= 0 {
		return m.state.entries[i].value, true
	}
	return nil, false
}

func (m *SyncMap) store(key, value any) (any, bool) {
	if i := m.find(key); i >= 0 {
		old := m.state.entries[i].value
		m.state.entries[i] = mapEntry{key, value}
		return old, true
	}
	m.insert(key, value)
	return nil, false
}

// insert adds a key that find just proved absent.
func (m *SyncMap) insert(key, value any) {
	if m.state == nil {
		m.state = &mapState{}
	}
	m.state.entries = append(m.state.entries, mapEntry{key, value})
}

// remove swaps the last entry into slot i and clears the vacated slot so
// that spare capacity holds no stale values.
func (m *SyncMap) remove(i int) {
	s := m.state
	n := len(s.entries) - 1
	s.entries[i] = s.entries[n]
	s.entries[n] = mapEntry{}
	s.entries = s.entries[:n]
}

func (m *SyncMap) Load(key any) (value any, ok bool) {
	yield("sync.Map.Load")
	return m.load(key)
}

func (m *SyncMap) Store(key, value any) {
	yield("sync.Map.Store")
	m.store(key, value)
}

func (m *SyncMap) LoadOrStore(key, value any) (actual any, loaded bool) {
	yield("sync.Map.LoadOrStore")
	if v, ok := m.load(key); ok {
		return v, true
	}
	m.insert(key, value)
	return value, false
}

func (m *SyncMap) LoadAndDelete(key any) (value any, loaded bool) {
	yield("sync.Map.LoadAndDelete")
	i := m.find(key)
	if i < 0 {
		return nil, false
	}
	value = m.state.entries[i].value
	m.remove(i)
	return value, true
}

func (m *SyncMap) Delete(key any) {
	yield("sync.Map.Delete")
	if i := m.find(key); i >= 0 {
		m.remove(i)
	}
}

func (m *SyncMap) Swap(key, value any) (previous any, loaded bool) {
	yield("sync.Map.Swap")
	return m.store(key, value)
}

func (m *SyncMap) CompareAndSwap(key, old, value any) (swapped bool) {
	yield("sync.Map.CompareAndSwap")
	i := m.find(key)
	if i < 0 || m.state.entries[i].value != old {
		return false
	}
	m.state.entries[i] = mapEntry{key, value}
	return true
}

func (m *SyncMap) CompareAndDelete(key, old any) (deleted bool) {
	yield("sync.Map.CompareAndDelete")
	i := m.find(key)
	if i < 0 || m.state.entries[i].value != old {
		return false
	}
	m.remove(i)
	return true
}

// Range reads each key's value in a step of its own, so a concurrent
// write can land between two visits as in Go. Keys stored after Range
// starts are not visited, which Go also allows.
func (m *SyncMap) Range(f func(key, value any) bool) {
	yield("sync.Map.Range")
	if m.state == nil {
		return
	}
	// Clear swaps the root. A walk already in progress keeps its old
	// root and sees any changes made there before Clear.
	root := *m
	entries := append([]mapEntry(nil), root.state.entries...)
	for i, e := range entries {
		if i > 0 {
			yield("sync.Map.Range")
		}
		// NaN entries never change within a root.
		if e.key == e.key {
			j := root.find(e.key)
			if j < 0 {
				continue
			}
			e = root.state.entries[j]
		}
		if !f(e.key, e.value) {
			return
		}
	}
}

func (m *SyncMap) Clear() {
	yield("sync.Map.Clear")
	m.state = nil
}
