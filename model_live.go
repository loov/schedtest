package schedtest

import (
	"fmt"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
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
		panic(modelruntime.Limitation(fmt.Sprintf("%s: liveness table for %s exceeds 64 MiB", f.fn.Prog.Fset.Position(f.fn.Pos()), f.fn)))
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

// registerLayout couples a gate's saved registers to its collector roots
// and the IDs assigned by this program.
type registerLayout struct {
	modelruntime.Registers
	roots     []rootCell
	baseID    int64
	lastActor uint32 // index in modelExecution.savedActors plus one, for the next save at this PC
}

func (f *frame) registerLayout() *registerLayout {
	l := f.keep[f.pc]
	if l == nil {
		l = &registerLayout{}
		if len(f.regs) != 0 {
			l.Registers = modelruntime.LiveRegisters(f.live[f.pc], len(f.regs))
		}
		f.keep[f.pc] = l
	}
	return l
}

// saveRegisters interns only the changes from the gate's first snapshot.
func (p *modelExecution) saveRegisters(f *frame) int64 {
	l := f.registerLayout()
	data := l.Encode(f.regs, &p.delta)
	if len(data) == 0 {
		return l.baseID
	}
	id := p.pack(data...)
	if l.baseID == 0 {
		l.SetBase(p.values[id])
		l.baseID = id
	}
	return id
}
