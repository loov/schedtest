package model

import "golang.org/x/tools/go/ssa"

// A suspension can leave callers parked on their call instructions.
// Compute live-in registers at each PC, including operands of a call
// which will be retried after a lock or condition wait.
func (f *function) liveness() {
	n := (len(f.slots) + 63) / 64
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
		for i := len(f.fn.Blocks) - 1; i >= 0; i-- {
			block := f.fn.Blocks[i]
			clear(work)
			for _, succ := range block.Succs {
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
			for j := len(block.Instrs) - 1; j >= 0; j-- {
				ins := block.Instrs[j]
				if v, ok := ins.(ssa.Value); ok {
					slot := f.slots[v]
					work[slot/64] &^= 1 << (slot % 64)
				}
				_, debug := ins.(*ssa.DebugRef)
				if _, phi := ins.(*ssa.Phi); !phi && !debug {
					for _, operand := range ins.Operands(args[:0]) {
						if operand != nil {
							add(*operand)
						}
					}
				}
				dst := f.live[f.start[block]+j]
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

func (f *frame) clearDead() {
	live := f.live[f.pc]
	for i := range f.regs {
		if live[i/64]&(1<<(i%64)) == 0 {
			f.regs[i] = 0
		}
	}
}

// A gate has one fixed set of live registers. Use its first snapshot as
// an immutable base, so restoration never follows a chain of deltas.
type registerLayout struct {
	slots []int
	base  []word
}

func (p *program) saveRegisters(f *frame) word {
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
	for j, r := range l.slots {
		f.regs[j] = f.regs[r]
	}
	data := f.regs[:len(l.slots)]
	if l.base == nil {
		id := p.pack(data...)
		l.base = p.values[id]
		return id
	}
	if len(data) >= 6 {
		p.delta = p.delta[:0]
		for j, x := range data {
			if x != l.base[j] {
				p.delta = append(p.delta, word(j), x)
			}
			if len(p.delta) >= len(data) {
				break
			}
		}
		// Length alone distinguishes a delta from a full snapshot.
		if len(p.delta) > 0 && len(p.delta) < len(data) {
			return p.pack(p.delta...)
		}
	}
	return p.pack(data...)
}

func (l *registerLayout) restore(data []word, n int) []word {
	regs := make([]word, n)
	l.unpack(regs, data)
	return regs
}
func (l *registerLayout) unpack(regs, data []word) {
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
