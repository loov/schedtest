// Package visited stores visited states for scheduler traversals.
package visited

import (
	"sync"
	"sync/atomic"
)

// idPage packs 4096 interned snapshot IDs into bits that workers can claim
// atomically.
type idPage [64]uint64

// IDs tracks visited snapshot IDs in sparse pages and caches the last
// page used by this worker.
type IDs struct {
	pages map[uint32]*idPage
	page  *idPage
	index uint32
}

// NewIDs returns a set with no visited IDs. Copy it for each worker.
// The copies share the pages but each has its own cache.
func NewIDs() IDs {
	return IDs{pages: make(map[uint32]*idPage)}
}

// Enabled reports whether the traversal tracks state IDs.
func (ids *IDs) Enabled() bool { return ids.pages != nil }

// Mark sets the bit for id and reports whether another visit already set it.
// Pass nil for a serial search or the same mutex for all workers.
func (ids *IDs) Mark(id uint32, mu *sync.Mutex) bool {
	index := id / 4096
	if ids.page == nil || ids.index != index {
		if mu != nil {
			mu.Lock()
		}
		page := ids.pages[index]
		if page == nil {
			page = new(idPage)
			ids.pages[index] = page
		}
		if mu != nil {
			mu.Unlock()
		}
		ids.page, ids.index = page, index
	}
	slot := &ids.page[(id/64)%64]
	mask := uint64(1) << (id % 64)
	if mu != nil {
		return atomic.OrUint64(slot, mask)&mask != 0
	}
	old := *slot
	*slot |= mask
	return old&mask != 0
}
