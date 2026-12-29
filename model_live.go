package schedtest

import (
	"fmt"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// liveness computes live inputs at each instruction. A caller parked on a lock
// or condition wait still needs the operands when it retries the call.
func (f *functionLayout) liveness() {
	n := (len(f.slots) + 63) / 64
	// The dense table grows quadratically with straight-line code.
	// Bound its storage, including three words per row header, before
	// multiplying dimensions or allocating any rows.
	const maxLiveWords = (64 << 20) / 8
	if len(f.code) > maxLiveWords/(n+3) {
		panic(limitation(fmt.Sprintf("%s: liveness table for %s exceeds 64 MiB", f.fn.Prog.Fset.Position(f.fn.Pos()), f.fn)))
	}
	f.live = make([][]uint64, len(f.code))
	storage := make([]uint64, n*len(f.code))
	for pc := range f.code {
		f.live[pc] = storage[pc*n : (pc+1)*n]
	}
	var args [8]*ssa.Value
	work := make([]uint64, n)
	add := func(v ssa.Value) {
		if i, ok := f.slots[v]; ok {
			work[i/64] |= 1 << (i % 64)
		}
	}
	for changed := true; changed; {
		changed = false
		pc := len(f.code)
		for _, block := range slices.Backward(f.fn.Blocks) {
			clear(work)
			succs := block.Succs
			if r := f.fn.Recover; r != nil && block != r {
				// A recovered panic jumps to the Recover block from any
				// instruction, so its inputs stay live everywhere.
				succs = append(slices.Clip(succs), r)
			}
			for _, succ := range succs {
				for j, w := range f.live[f.start[succ]] {
					work[j] |= w
				}
				// Phi operands are read on the incoming edge, before the
				// simultaneous assignment performed by branch.
				for _, ins := range succ.Instrs {
					phi, ok := ins.(*ssa.Phi)
					if !ok {
						break
					}
					for j, pred := range succ.Preds {
						if pred == block {
							add(phi.Edges[j])
						}
					}
				}
			}
			for pc > f.start[block] {
				pc--
				ins := f.code[pc]
				if v, ok := ins.(ssa.Value); ok {
					slot := f.slots[v]
					work[slot/64] &^= 1 << (slot % 64)
				}
				if _, phi := ins.(*ssa.Phi); !phi {
					for _, operand := range ins.Operands(args[:0]) {
						if operand != nil {
							add(*operand)
						}
					}
				}
				dst := f.live[pc]
				for k, w := range work {
					if dst[k] != w {
						changed = true
						dst[k] = w
					}
				}
			}
		}
	}
}

// registerLayout keeps the fixed live slots for a gate and uses its first
// snapshot as an immutable base so restoration never follows a chain of
// deltas.
type registerLayout struct {
	slots     []int
	roots     []rootCell
	base      []int64
	baseID    int64
	lastActor uint32 // index in program.savedActors plus one, for the next save at this PC
}

func (f *frame) registerLayout() *registerLayout {
	l := f.keep[f.pc]
	if l == nil {
		l = &registerLayout{}
		for i := range f.regs {
			if f.live[f.pc][i/64]&(1<<(i%64)) != 0 {
				l.slots = append(l.slots, i)
			}
		}
		f.keep[f.pc] = l
	}
	return l
}

// saveRegisters interns live registers as changes from the first snapshot at
// this gate.
func (p *program) saveRegisters(f *frame) int64 {
	l := f.registerLayout()
	if len(l.slots) == 0 {
		return 0
	}
	for j, r := range l.slots {
		f.regs[j] = f.regs[r]
	}
	data := f.regs[:len(l.slots)]
	if l.base == nil {
		id := p.pack(data...)
		l.base, l.baseID = p.values[id], id
		return id
	}
	if len(data) >= 6 {
		p.delta = p.delta[:0]
		for j, x := range data {
			if x != l.base[j] {
				p.delta = append(p.delta, int64(j), x)
			}
			if len(p.delta) >= len(data) {
				break
			}
		}
		// Length alone distinguishes a delta from a full snapshot.
		if len(p.delta) == 0 {
			return l.baseID
		}
		if len(p.delta) < len(data) {
			return p.pack(p.delta...)
		}
	} else if slices.Equal(data, l.base) {
		return l.baseID
	}
	return p.pack(data...)
}

// read looks up one live register in a full snapshot or a delta.
func (l *registerLayout) read(data []int64, slot int) int64 {
	j, ok := slices.BinarySearch(l.slots, slot)
	if !ok {
		panic(limitation("internal error: channel operand missing from suspended frame"))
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

// restore rebuilds a register file of length n from the saved values.
func (l *registerLayout) restore(data []int64, n int) []int64 {
	regs := make([]int64, n)
	l.unpack(regs, data)
	return regs
}

// unpack fills the live slots in regs from the gate's base values and saved
// changes.
func (l *registerLayout) unpack(regs, data []int64) {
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
