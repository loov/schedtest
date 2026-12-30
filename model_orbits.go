package schedtest

// orbitSet interns the repeated halves of sorted lane lists separately. Each
// bitmap covers 64 prefixes for one suffix and shared memory ID.
type orbitSet struct {
	suffixes, prefixes map[string]uint64
	shared             map[int64]uint64
	blocks             map[uint64]uint64
	full               map[string]struct{}
	bytes              int64
	limits             orbitLimits
}

// Dense IDs must fit their fields in a block key. Shared memory IDs come
// from the program's tuple table, which also holds every slice header and
// closure, so they are renumbered in the order this set meets them.
type orbitLimits struct{ shared, suffixes, prefixes int }

var denseLimits = orbitLimits{1 << 20, 1 << 24, 1 << 26}

// newOrbitSet allocates separate indexes for lane halves and full snapshot
// keys.
func newOrbitSet() *orbitSet {
	return &orbitSet{
		suffixes: make(map[string]uint64), prefixes: make(map[string]uint64),
		shared: make(map[int64]uint64),
		blocks: make(map[uint64]uint64), full: make(map[string]struct{}),
		limits: denseLimits,
	}
}

// half interns a prefix or suffix and counts its storage once. It reports
// false for a new key once the table holds limit keys. Tables never shrink,
// so a key that misses once keeps missing.
func (o *orbitSet) half(halves map[string]uint64, key []byte, limit int) (uint64, bool) {
	if id, ok := halves[string(key)]; ok {
		return id, true
	}
	if len(halves) >= limit {
		return 0, false
	}
	id := uint64(len(halves))
	halves[string(key)] = id
	o.bytes += int64(len(key) + 8)
	return id, true
}

// visit marks a lane arrangement and shared state as seen and reports a prior
// visit.
func (o *orbitSet) visit(p *modelExecution, key []int64) bool {
	n := len(key) - 1
	shared, ok := o.shared[key[n]]
	if !ok && len(o.shared) < o.limits.shared {
		shared, ok = uint64(len(o.shared)), true
		o.shared[key[n]] = shared
		o.bytes += 16
	}
	var suffix, prefix uint64
	if ok {
		suffix, ok = o.half(o.suffixes, p.key(key[n/2:n]), o.limits.suffixes)
	}
	if ok {
		prefix, ok = o.half(o.prefixes, p.key(key[:n/2]), o.limits.prefixes)
	}
	// Keep the common case in a machine word. Wider IDs retain the
	// original tuple in a separate namespace.
	if !ok {
		return o.snapshot(append([]byte{1}, p.key(key)...))
	}
	block := shared<<44 | suffix<<20 | prefix>>6
	mask := uint64(1) << (prefix % 64)
	old := o.blocks[block]
	if old&mask != 0 {
		return true
	}
	if old == 0 {
		o.bytes += 16
	}
	o.blocks[block] = old | mask
	return false
}

// snapshot records a full key and reports whether it was already present.
func (o *orbitSet) snapshot(key []byte) bool {
	if _, ok := o.full[string(key)]; ok {
		return true
	}
	o.full[string(key)] = struct{}{}
	o.bytes += int64(len(key))
	return false
}
