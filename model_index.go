package schedtest

import (
	"bytes"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search/visited"
)

// snapshotIndex assigns consecutive IDs to distinct snapshot keys.
// Slots hold only a fingerprint and an ID. A match always checks the
// original bytes, which also supply the decoder when revisiting a state.
type snapshotIndex struct {
	slots  []visited.Slot[ModelState]
	chunks []*snapshotKeys
	count  int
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
		panic(modelruntime.Limitation("too many model states"))
	}
	return id
}

func (t *snapshotIndex) intern(key []byte, hash uint32) (ModelState, bool) {
	if hash == 0 {
		hash = 1
	}
	if len(t.slots) == 0 {
		t.slots = make([]visited.Slot[ModelState], 16)
	}
	slot := t.find(key, hash)
	if slot.Hash != 0 {
		return slot.ID, false
	}
	if t.count >= len(t.slots)/4*3 {
		t.slots = visited.GrowSlots(t.slots)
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
	*slot = visited.Slot[ModelState]{Hash: hash, ID: id}
	t.count++
	return id, true
}

func (t *snapshotIndex) find(key []byte, hash uint32) *visited.Slot[ModelState] {
	slots := t.slots
	mask := len(slots) - 1
	for i := int(hash) & mask; ; i = (i + 1) & mask {
		slot := &slots[i]
		if slot.Hash == 0 || slot.Hash == hash && bytes.Equal(t.key(slot.ID), key) {
			return slot
		}
	}
}
