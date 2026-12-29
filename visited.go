package schedtest

import (
	"fmt"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
)

// visited indexes rows of component IDs. Each row starts with the low 32 bits
// of its hash, which also select the first slot. A slot stores the row offset
// plus one so zero marks the end of a probe.
type visited struct {
	slots []int
	rows  []uint32
	count int
	width int // IDs per row, fixed by reserve
}

// reserve allocates slots and rows for the expected number of states and
// component IDs.
func (v *visited) reserve(states, width int) {
	// Keep at least a quarter of the slots free for probing.
	states = max(12, states)
	n := 1 << bits.Len(uint(states+(states-1)/3))
	if n > len(v.slots) {
		v.slots = make([]int, n)
	} else {
		clear(v.slots)
	}
	if need := states * (width + 1); need > cap(v.rows) {
		v.rows = make([]uint32, 0, need)
	}
	v.rows = v.rows[:0]
	v.count = 0
	v.width = width
}

// grow doubles the table and rebuilds the probe chains from the stored hash
// bits.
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
	v.rows = slices.Grow(v.rows, len(v.rows))
}

// known reports whether the exact sequence of IDs has appeared before and
// inserts it on a miss.
func (v *visited) known(hash uint64, ids []uint32) bool {
	// Rows are compared by position, so every row must have the
	// reserved width.
	if len(v.slots) == 0 || len(ids) != v.width {
		panic(fmt.Sprintf("schedtest: visited row of %d IDs, reserved %d", len(ids), v.width))
	}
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

// idPage packs 4096 interned snapshot IDs into bits that workers can claim
// atomically.
type idPage [64]uint64

// stateIDs tracks visited snapshot IDs in sparse pages and caches the last
// page used by this worker.
type stateIDs struct {
	pages map[uint32]*idPage
	page  *idPage
	index uint32
}

// mark sets the bit for id and reports whether another visit already set it.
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

// A fixed machine may be searched repeatedly, recursively or concurrently.
// Only the backing arrays travel between searches. The caller takes them
// out under the lock and owns them until it puts them back.
type searchScratch struct {
	mu      sync.Mutex
	compact visited
}

// Bound idle storage even when the last search was unusually large.
const maxScratchBytes = 1 << 20

func (c *searchScratch) take() visited {
	c.mu.Lock()
	v := c.compact
	c.compact = visited{}
	c.mu.Unlock()
	return v
}

func (c *searchScratch) put(v visited) {
	if uint64(cap(v.slots))*(bits.UintSize/8)+uint64(cap(v.rows))*4 > maxScratchBytes {
		return
	}
	c.mu.Lock()
	c.compact = visited{slots: v.slots, rows: v.rows[:0]}
	c.mu.Unlock()
}
