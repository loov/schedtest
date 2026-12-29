package visited

import "unsafe"

// MaxInlineKey is the largest key Go stores directly in a map.
const MaxInlineKey = 128

// Pages assigns consecutive IDs to full snapshots. Keep the
// first key inline so creating an ID view without stepping the machine
// does not allocate a page. Later IDs address pages of equal capacity.
type Pages[S comparable] struct {
	first    S
	pages    [][]S
	pageSize int
	slots    []Slot[uint32]
	count    int
}

// NewPages returns an empty snapshot store.
func NewPages[S comparable]() *Pages[S] {
	var v S
	size := max(1, int(unsafe.Sizeof(v)))
	// Limit a page to 64 keys or 16 KiB, unless a single key is larger.
	return &Pages[S]{
		pageSize: max(1, min(64, (16<<10)/size)),
		slots:    make([]Slot[uint32], 16),
	}
}

// At returns the key for an existing ID. The caller must not modify it.
func (t *Pages[S]) At(id uint32) *S {
	if id == 0 {
		return &t.first
	}
	i := int(id - 1)
	return &t.pages[i/t.pageSize][i%t.pageSize]
}

// Claim reports the ID, whether the snapshot was already present and
// whether it fits. Once IDs run out, a search can still use its map for
// all new keys. A public ID view must report the limit instead.
func (t *Pages[S]) Claim(hash uint32, key S) (id uint32, known, fits bool) {
	// A zero fingerprint marks an empty slot. Always compare full keys.
	if hash == 0 {
		hash = 1
	}
	mask := len(t.slots) - 1
	i := int(hash) & mask
	for ; t.slots[i].Hash != 0; i = (i + 1) & mask {
		slot := t.slots[i]
		if slot.Hash == hash && *t.At(slot.ID) == key {
			return slot.ID, true, true
		}
	}
	id = uint32(t.count)
	if int(id) != t.count {
		return 0, false, false
	}
	if t.count >= len(t.slots)/4*3 {
		t.slots = GrowSlots(t.slots)
		mask = len(t.slots) - 1
		i = int(hash) & mask
		for t.slots[i].Hash != 0 {
			i = (i + 1) & mask
		}
	}
	if id == 0 {
		t.first = key
	} else {
		if (t.count-1)%t.pageSize == 0 {
			t.pages = append(t.pages, make([]S, 0, t.pageSize))
		}
		j := len(t.pages) - 1
		t.pages[j] = append(t.pages[j], key)
	}
	t.slots[i] = Slot[uint32]{hash, id}
	t.count++
	return id, false, true
}

// Count returns the number of distinct snapshots.
func (t *Pages[S]) Count() int { return t.count }
