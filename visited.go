package schedtest

import (
	"fmt"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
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
type searchScratch[S comparable] struct {
	mu       sync.Mutex
	compact  visited
	copies   *snapshotTable[S]
	previous int
}

// Bound idle storage per layout even after an unusually large search.
const maxScratchBytes = 1 << 20

func (c *searchScratch[S]) takeCompact() visited {
	c.mu.Lock()
	v := c.compact
	c.compact = visited{}
	c.mu.Unlock()
	return v
}

func (c *searchScratch[S]) putCompact(v visited) {
	if uint64(cap(v.slots))*(bits.UintSize/8)+uint64(cap(v.rows))*4 > maxScratchBytes {
		return
	}
	c.mu.Lock()
	c.compact = visited{slots: v.slots, rows: v.rows[:0]}
	c.mu.Unlock()
}

// A repeated serial search can reserve one array for the snapshots
// based on the previous state count. This avoids growing a map and
// allocating keys individually when a snapshot exceeds 128 bytes.
type snapshotTable[S comparable] struct {
	slots []uint32 // index plus one, zero marks an empty slot
	keys  []S
	pages *snapshotPages[S]
}

// Without a usable size hint, store wide snapshots in pages. An
// ordinary Go map would allocate a key per state. The previous count
// affects capacity only and may come from a different graph.
func (c *searchScratch[S]) takeCopies(hint int) *snapshotTable[S] {
	c.mu.Lock()
	n := max(hint, c.previous)
	t := c.copies
	c.copies = nil
	c.mu.Unlock()
	var s S
	// Fewer than three four-byte slots per key at 75% load.
	if n == 0 || uintptr(n) > maxScratchBytes/(unsafe.Sizeof(s)+12) {
		if unsafe.Sizeof(s) > maxInlineKey {
			return &snapshotTable[S]{pages: newSnapshotPages[S]()}
		}
		return nil
	}
	if t == nil || n > cap(t.keys) {
		slots := 1 << bits.Len(uint(n+(n-1)/3))
		t = &snapshotTable[S]{slots: make([]uint32, slots), keys: make([]S, 0, n)}
	}
	return t
}

func (c *searchScratch[S]) putCopies(x *traversal[S]) {
	t := x.copies
	n := len(x.seen)
	if t != nil && t.pages != nil {
		// Only keep the count. The next search can reserve a flat table
		// if the keys fit the idle storage budget.
		n += t.pages.count
		t = nil
	} else if t != nil {
		n += len(t.keys)
		clear(t.slots)
		clear(t.keys) // release any strings referenced by the snapshots
		t.keys = t.keys[:0]
	}
	c.mu.Lock()
	c.previous = n
	c.copies = t
	c.mu.Unlock()
}

// Always probe before falling back to the ordinary map. Once full, the
// table never accepts another key, so a key cannot move between sets.
func (t *snapshotTable[S]) claim(hash uint64, key S) (known, fits bool) {
	if t.pages != nil {
		_, known, fits = t.pages.claim(uint32(hash), key)
		return known, fits
	}
	mask := len(t.slots) - 1
	for i := int(hash) & mask; ; i = (i + 1) & mask {
		slot := t.slots[i]
		if slot == 0 {
			if len(t.keys) == cap(t.keys) {
				return false, false
			}
			t.keys = append(t.keys, key)
			t.slots[i] = uint32(len(t.keys))
			return false, true
		}
		if t.keys[slot-1] == key {
			return true, true
		}
	}
}

func (t *snapshotTable[S]) count() int {
	if t.pages != nil {
		return t.pages.count
	}
	return len(t.keys)
}

// Go stores larger map keys indirectly.
const maxInlineKey = 128

// snapshotPages assigns consecutive IDs to full snapshots. Keep the
// first key inline so creating an ID view without stepping the machine
// does not allocate a page. Later IDs address pages of equal capacity.
type snapshotPages[S comparable] struct {
	first    S
	pages    [][]S
	pageSize int
	slots    []snapshotSlot
	count    int
}

func newSnapshotPages[S comparable]() *snapshotPages[S] {
	var v S
	size := max(1, int(unsafe.Sizeof(v)))
	// Limit a page to 64 keys or 16 KiB, unless a single key is larger.
	return &snapshotPages[S]{
		pageSize: max(1, min(64, (16<<10)/size)),
		slots:    make([]snapshotSlot, 16),
	}
}

func (t *snapshotPages[S]) at(id ModelState) *S {
	if id == 0 {
		return &t.first
	}
	i := int(id - 1)
	return &t.pages[i/t.pageSize][i%t.pageSize]
}

// claim reports the ID, whether the snapshot was already present and
// whether it fits. Once IDs run out, a search can still use its map for
// all new keys. A public ID view must report the limit instead.
func (t *snapshotPages[S]) claim(hash uint32, key S) (id ModelState, known, fits bool) {
	// A zero fingerprint marks an empty slot. Always compare full keys.
	if hash == 0 {
		hash = 1
	}
	mask := len(t.slots) - 1
	i := int(hash) & mask
	for ; t.slots[i].hash != 0; i = (i + 1) & mask {
		slot := t.slots[i]
		if slot.hash == hash && *t.at(slot.id) == key {
			return slot.id, true, true
		}
	}
	id = ModelState(t.count)
	if int(id) != t.count {
		return 0, false, false
	}
	if t.count >= len(t.slots)/4*3 {
		t.slots = growSnapshotSlots(t.slots)
		mask = len(t.slots) - 1
		i = int(hash) & mask
		for t.slots[i].hash != 0 {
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
	t.slots[i] = snapshotSlot{hash, id}
	t.count++
	return id, false, true
}
