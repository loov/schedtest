package schedtest

import (
	"math/bits"
	"slices"
	"sync/atomic"
)

// Each row holds a hash prefix followed by the complete component IDs.
// Slots contain row offsets plus one, leaving zero for an empty slot.
// The table only grows, so a failed lookup ends at the first empty slot.
type visited struct {
	slots []int
	rows  []uint32
	count int
}

func (v *visited) reserve(states, width int) {
	// Keep at least a quarter of the slots free for probing.
	states = max(12, states)
	n := 1 << bits.Len(uint(states+(states-1)/3))
	v.slots = make([]int, n)
	v.rows = make([]uint32, 0, states*(width+1))
}

func (v *visited) grow() {
	next := make([]int, 2*len(v.slots))
	mask := len(next) - 1
	for _, off := range v.slots {
		if off == 0 {
			continue
		}
		i := int(v.rows[off-1]) & mask
		for next[i] != 0 {
			i = (i + 1) & mask
		}
		next[i] = off
	}
	v.slots = next

	// At the load limit the next doubling needs exactly as many
	// additional rows as we already have. Grow once for that batch.
	rows := make([]uint32, len(v.rows), 2*len(v.rows))
	copy(rows, v.rows)
	v.rows = rows
}

func (v *visited) known(hash uint64, ids []uint32) bool {
	key := uint32(hash)
	mask := len(v.slots) - 1
	for i := int(key) & mask; ; i = (i + 1) & mask {
		off := v.slots[i]
		if off == 0 {
			if v.count >= len(v.slots)*3/4 {
				v.grow()
				return v.known(hash, ids)
			}
			v.slots[i] = len(v.rows) + 1
			v.rows = append(v.rows, key)
			v.rows = append(v.rows, ids...)
			v.count++
			return false
		}
		if v.rows[off-1] == key && slices.Equal(v.rows[off:off+len(ids)], ids) {
			return true
		}
	}
}

// Copied machines already intern snapshots. Share one bit per state
// between workers. Each worker caches the current page so the common
// case needs only an atomic bit operation.
type idPage [64]uint64

type stateIDs struct {
	pages map[uint32]*idPage
	page  *idPage
	index uint32
}

func (ids *stateIDs) mark(id uint32, workers *pool) bool {
	index := id / 4096
	if ids.page == nil || ids.index != index {
		if workers != nil {
			workers.visited.Lock()
		}
		page := ids.pages[index]
		if page == nil {
			page = new(idPage)
			ids.pages[index] = page
		}
		if workers != nil {
			workers.visited.Unlock()
		}
		ids.page, ids.index = page, index
	}
	slot := &ids.page[(id/64)%64]
	mask := uint64(1) << (id % 64)
	if workers != nil {
		return atomic.OrUint64(slot, mask)&mask != 0
	}
	old := *slot
	*slot |= mask
	return old&mask != 0
}
