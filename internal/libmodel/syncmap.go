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
// the last entry into the hole. It is not a Go map because the model has
// no maps with interface keys.
type mapState struct {
	keys, values []any
}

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
	for i, k := range state.keys {
		if k == key {
			return i
		}
	}
	return -1
}

func (m *SyncMap) load(key any) (any, bool) {
	if i := m.find(key); i >= 0 {
		return m.state.values[i], true
	}
	return nil, false
}

func (m *SyncMap) store(key, value any) (any, bool) {
	if i := m.find(key); i >= 0 {
		old := m.state.values[i]
		m.state.values[i] = value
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
	m.state.keys = append(m.state.keys, key)
	m.state.values = append(m.state.values, value)
}

// remove swaps the last entry into slot i and clears the vacated slot so
// that spare capacity holds no stale values.
func (m *SyncMap) remove(i int) {
	s := m.state
	n := len(s.keys) - 1
	s.keys[i], s.values[i] = s.keys[n], s.values[n]
	s.keys[n], s.values[n] = nil, nil
	s.keys, s.values = s.keys[:n], s.values[:n]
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
	value = m.state.values[i]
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
	if i < 0 || m.state.values[i] != old {
		return false
	}
	m.state.values[i] = value
	return true
}

func (m *SyncMap) CompareAndDelete(key, old any) (deleted bool) {
	yield("sync.Map.CompareAndDelete")
	i := m.find(key)
	if i < 0 || m.state.values[i] != old {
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
	keys := append([]any(nil), m.state.keys...)
	for i, k := range keys {
		if i > 0 {
			yield("sync.Map.Range")
		}
		if v, ok := m.load(k); ok && !f(k, v) {
			return
		}
	}
}

func (m *SyncMap) Clear() {
	yield("sync.Map.Clear")
	m.state = nil
}
