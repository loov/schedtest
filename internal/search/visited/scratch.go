package visited

import (
	"math/bits"
	"sync"
	"unsafe"
)

// Scratch holds idle storage across repeated searches of a fixed machine.
// Only the backing arrays travel between searches. The caller takes them
// out under the lock and owns them until it puts them back.
type Scratch[S comparable] struct {
	mu       sync.Mutex
	compact  Rows
	copies   *snapshotTable[S]
	previous int
}

// Bound idle storage per layout even after an unusually large search.
const maxScratchBytes = 1 << 20

// TakeCompact borrows the idle row storage. Call Reserve before use.
func (c *Scratch[S]) TakeCompact() Rows {
	c.mu.Lock()
	v := c.compact
	c.compact = Rows{}
	c.mu.Unlock()
	return v
}

// PutCompact returns row storage after the last visit.
func (c *Scratch[S]) PutCompact(v Rows) {
	if uint64(cap(v.slots))*(bits.UintSize/8)+uint64(cap(v.rows))*4 > maxScratchBytes {
		return
	}
	c.mu.Lock()
	c.compact = Rows{slots: v.slots, rows: v.rows[:0]}
	c.mu.Unlock()
}

// TakeCopies borrows the idle table for a serial search. Return the set
// with PutCopies after the last visit.
func (c *Scratch[S]) TakeCopies(hint int) Copies[S] {
	if t := c.takeTable(hint); t != nil {
		return Copies[S]{table: t}
	}
	return NewCopies[S](hint)
}

// Without a usable size hint, store wide snapshots in pages. An
// ordinary Go map would allocate a key per state. The previous count
// affects capacity only and may come from a different graph.
func (c *Scratch[S]) takeTable(hint int) *snapshotTable[S] {
	c.mu.Lock()
	n := max(hint, c.previous)
	t := c.copies
	c.copies = nil
	c.mu.Unlock()
	var s S
	// Fewer than three four-byte slots per key at 75% load.
	if n == 0 || uintptr(n) > maxScratchBytes/(unsafe.Sizeof(s)+12) {
		if unsafe.Sizeof(s) > MaxInlineKey {
			return &snapshotTable[S]{pages: NewPages[S]()}
		}
		return nil
	}
	if t == nil || n > cap(t.keys) {
		slots := 1 << bits.Len(uint(n+(n-1)/3))
		t = &snapshotTable[S]{slots: make([]uint32, slots), keys: make([]S, 0, n)}
	}
	return t
}

// PutCopies releases a search's snapshots and remembers the number of
// distinct states for the next search.
func (c *Scratch[S]) PutCopies(x *Copies[S]) {
	t := x.table
	n := x.Count()
	if t != nil && t.pages != nil {
		// Only keep the count. The next search can reserve a flat table
		// if the keys fit the idle storage budget.
		t = nil
	} else if t != nil {
		clear(t.slots)
		clear(t.keys) // release any strings referenced by the snapshots
		t.keys = t.keys[:0]
	}
	c.mu.Lock()
	c.previous = n
	c.copies = t
	c.mu.Unlock()
}

// Retained describes the idle backing arrays and the last serial search.
type Retained struct {
	CompactBytes int
	CopyBytes    int
	Keys         int // capacity of the idle snapshot table
	Previous     int // distinct states including overflow
}

// Retained returns the storage held between searches.
func (c *Scratch[S]) Retained() Retained {
	if c == nil {
		return Retained{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var s S
	r := Retained{
		CompactBytes: cap(c.compact.slots)*(bits.UintSize/8) + cap(c.compact.rows)*4,
		Previous:     c.previous,
	}
	if t := c.copies; t != nil {
		r.Keys = cap(t.keys)
		r.CopyBytes = cap(t.slots)*4 + r.Keys*int(unsafe.Sizeof(s))
	}
	return r
}
