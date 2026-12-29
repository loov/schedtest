package schedtest

import "bytes"

// snapshotIndex assigns consecutive IDs to distinct snapshot keys.
// Slots hold only a fingerprint and an ID. A match always checks the
// original bytes, which also supply the decoder when revisiting a state.
type snapshotIndex struct {
	slots  []snapshotSlot
	chunks []*snapshotKeys
	count  int
}

type snapshotSlot struct {
	hash uint32 // zero marks an empty slot
	id   ModelState
}

// Bound the amount of key data copied when an append needs more space.
const snapshotChunk = 256

type snapshotKeys struct {
	data []byte
	ends [snapshotChunk + 1]int
}

func (t *snapshotIndex) key(id ModelState) []byte {
	c := t.chunks[id/snapshotChunk]
	i := id % snapshotChunk
	return c.data[c.ends[i]:c.ends[i+1]]
}

func stateID(n int) ModelState {
	id := ModelState(n)
	if int(id) != n {
		panic(limitation("too many model states"))
	}
	return id
}

func (t *snapshotIndex) intern(key []byte, hash uint32) (ModelState, bool) {
	if hash == 0 {
		hash = 1
	}
	if len(t.slots) == 0 {
		t.slots = make([]snapshotSlot, 16)
	}
	slot := t.find(key, hash)
	if slot.hash != 0 {
		return slot.id, false
	}
	if t.count >= len(t.slots)/4*3 {
		t.slots = growSnapshotSlots(t.slots)
		slot = t.find(key, hash)
	}
	id := stateID(t.count)
	i := id % snapshotChunk
	if i == 0 {
		// Estimate from the first key, but cap the initial reservation
		// at 16 KiB in case this snapshot has unusually many timers.
		c := &snapshotKeys{data: make([]byte, 0, min(len(key), 64)*snapshotChunk)}
		t.chunks = append(t.chunks, c)
	}
	c := t.chunks[id/snapshotChunk]
	c.data = append(c.data, key...)
	c.ends[i+1] = len(c.data)
	*slot = snapshotSlot{hash, id}
	t.count++
	return id, true
}

func (t *snapshotIndex) find(key []byte, hash uint32) *snapshotSlot {
	slots := t.slots
	mask := len(slots) - 1
	for i := int(hash) & mask; ; i = (i + 1) & mask {
		slot := &slots[i]
		if slot.hash == 0 || slot.hash == hash && bytes.Equal(t.key(slot.id), key) {
			return slot
		}
	}
}

// Grow the probe table without copying the keys. Both encoded model
// states and typed snapshots keep their keys in separate pages.
func growSnapshotSlots(old []snapshotSlot) []snapshotSlot {
	slots := make([]snapshotSlot, 2*len(old))
	mask := len(slots) - 1
	for _, slot := range old {
		if slot.hash == 0 {
			continue
		}
		i := int(slot.hash) & mask
		for slots[i].hash != 0 {
			i = (i + 1) & mask
		}
		slots[i] = slot
	}
	return slots
}
