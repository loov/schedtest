package visited

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
)

// Rows indexes rows of component IDs. Each row starts with the low 32 bits
// of its hash, which also select the first slot. A slot stores the row offset
// plus one so zero marks the end of a probe.
type Rows struct {
	slots []int
	rows  []uint32
	count int
	width int // IDs per row, fixed by Reserve
}

// ErrCapacity reports a reservation too large to represent in bytes.
var ErrCapacity = errors.New("schedtest: ExpectedStates too large for compact storage")

// Reserve allocates slots and rows for the expected number of states and
// component IDs.
func (v *Rows) Reserve(states, width int) error {
	// Keep at least a quarter of the slots free for probing.
	states = max(12, states)
	// Compute the slot count unsigned so a shift past the high bit
	// gives zero. Check both byte counts before allocating either slice.
	slots := uint(1) << bits.Len(uint(states)+uint(states-1)/3)
	if slots == 0 || slots > math.MaxInt/(bits.UintSize/8) || width < 0 || width >= math.MaxInt/4/states {
		return ErrCapacity
	}
	n := int(slots)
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
	return nil
}

// grow doubles the table and rebuilds the probe chains from the stored hash
// bits.
func (v *Rows) grow() {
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

// Known reports whether the exact sequence of IDs has appeared before and
// inserts it on a miss.
func (v *Rows) Known(hash uint64, ids []uint32) bool {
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
				return v.Known(hash, ids)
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

// Count returns the number of distinct rows.
func (v *Rows) Count() int { return v.count }
