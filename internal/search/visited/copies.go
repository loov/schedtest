package visited

import "hash/maphash"

// Copies stores distinct snapshots by value. Serial searches can use a
// reusable table. Parallel workers share a map under the traversal lock.
type Copies[S comparable] struct {
	table *snapshotTable[S]
	seen  map[S]struct{}
}

// NewCopies reserves a map for hint states.
func NewCopies[S comparable](hint int) Copies[S] {
	return Copies[S]{seen: make(map[S]struct{}, hint)}
}

var seed = maphash.MakeSeed()

// Known reports whether key has appeared before and inserts it on a miss.
// Passing the snapshot by address avoids an extra copy of a wide key.
func (c *Copies[S]) Known(key *S) bool {
	if c.table != nil {
		if known, fits := c.table.claim(maphash.Comparable(seed, *key), *key); fits {
			return known
		}
		if c.seen == nil {
			c.seen = make(map[S]struct{})
		}
	}
	_, known := c.seen[*key]
	if !known {
		c.seen[*key] = struct{}{}
	}
	return known
}

// Count includes keys that overflowed the table.
func (c *Copies[S]) Count() int {
	if c.table == nil {
		return len(c.seen)
	}
	return len(c.seen) + c.table.count()
}

// A repeated serial search can reserve one array for the snapshots
// based on the previous state count. This avoids growing a map and
// allocating keys individually when a snapshot exceeds 128 bytes.
type snapshotTable[S comparable] struct {
	slots []uint32 // index plus one, zero marks an empty slot
	keys  []S
	pages *Pages[S]
}

// Always probe before falling back to the ordinary map. Once full, the
// table never accepts another key, so a key cannot move between sets.
func (t *snapshotTable[S]) claim(hash uint64, key S) (known, fits bool) {
	if t.pages != nil {
		_, known, fits = t.pages.Claim(uint32(hash), key)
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
