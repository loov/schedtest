package modelruntime

import "slices"

// Registers encodes the live values at one suspended instruction. All
// snapshots are either full copies or deltas against a single immutable
// base, so restoring one never follows a chain of earlier saves.
type Registers struct {
	slots []int
	base  []int64
}

// LiveRegisters selects the live slots in a register file of length n.
func LiveRegisters(live []uint64, n int) Registers {
	var l Registers
	for i := range n {
		if live[i/64]&(1<<(i%64)) != 0 {
			l.slots = append(l.slots, i)
		}
	}
	return l
}

// Slots returns the live indices in increasing order. Callers must
// preserve this order and leave the slice unchanged.
func (l *Registers) Slots() []int { return l.slots }

// SetBase installs the immutable copy of the first nonempty encoding.
func (l *Registers) SetBase(base []int64) {
	if l.base != nil || len(base) != len(l.slots) {
		panic(Limitation("internal error: invalid register snapshot base"))
	}
	l.base = base
}

// Encode compacts the live registers in place. The result borrows regs or
// scratch until the caller interns it. An empty encoding reuses the base.
func (l *Registers) Encode(regs []int64, scratch *[]int64) []int64 {
	for j, r := range l.slots {
		regs[j] = regs[r]
	}
	data := regs[:len(l.slots)]
	if l.base == nil {
		return data
	}
	if len(data) < 6 {
		if slices.Equal(data, l.base) {
			return nil
		}
		return data
	}
	delta := (*scratch)[:0]
	for j, x := range data {
		if x != l.base[j] {
			delta = append(delta, int64(j), x)
			if len(delta) >= len(data) {
				break
			}
		}
	}
	*scratch = delta
	// Length alone distinguishes a delta from a full snapshot.
	if len(delta) < len(data) {
		return delta
	}
	return data
}

// Read looks up one live register in a full snapshot or a delta.
func (l *Registers) Read(data []int64, slot int) int64 {
	j, ok := slices.BinarySearch(l.slots, slot)
	if !ok {
		panic(Limitation("internal error: channel operand missing from suspended frame"))
	}
	if len(data) == len(l.slots) {
		return data[j]
	}
	for i := 0; i < len(data); i += 2 {
		if data[i] == int64(j) {
			return data[i+1]
		}
	}
	return l.base[j]
}

// Restore rebuilds a register file of length n from the saved values.
func (l *Registers) Restore(data []int64, n int) []int64 {
	regs := make([]int64, n)
	l.Unpack(regs, data)
	return regs
}

// Unpack fills the live slots in regs from the gate's base values and saved
// changes.
func (l *Registers) Unpack(regs, data []int64) {
	values := data
	if len(data) < len(l.slots) {
		values = l.base
	}
	for j, i := range l.slots {
		regs[i] = values[j]
	}
	if len(data) < len(l.slots) {
		for j := 0; j < len(data); j += 2 {
			regs[l.slots[data[j]]] = data[j+1]
		}
	}
}
