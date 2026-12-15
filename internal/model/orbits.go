package model

// A sorted lane list has many repeated prefixes and suffixes. Intern
// each half independently and store 64 suffixes per bitmap. A hit
// requires exact equality of both halves and the shared memory ID.
type orbitSet struct {
	left, right map[string]uint64
	blocks      map[uint64]uint64
	full        map[string]struct{}
	bytes       int64
}

func newOrbitSet() *orbitSet {
	return &orbitSet{
		left: make(map[string]uint64), right: make(map[string]uint64),
		blocks: make(map[uint64]uint64), full: make(map[string]struct{}),
	}
}

func (o *orbitSet) half(halves map[string]uint64, key []byte) uint64 {
	if id, ok := halves[string(key)]; ok {
		return id
	}
	id := uint64(len(halves))
	halves[string(key)] = id
	o.bytes += int64(len(key) + 8)
	return id
}

func (o *orbitSet) visit(p *program, key []word) bool {
	n := len(key) - 1
	left := o.half(o.left, p.key(key[:n/2]))
	right := o.half(o.right, p.key(key[n/2:n]))
	// Keep the common case in a machine word. Wider IDs retain the
	// original tuple in a separate namespace.
	if key[n] >= 1<<20 || left >= 1<<24 || right >= 1<<26 {
		return o.snapshot(append([]byte{1}, p.key(key)...))
	}
	block := uint64(key[n])<<44 | left<<20 | right>>6
	mask := uint64(1) << (right % 64)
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

func (o *orbitSet) snapshot(key []byte) bool {
	if _, ok := o.full[string(key)]; ok {
		return true
	}
	o.full[string(key)] = struct{}{}
	o.bytes += int64(len(key))
	return false
}
