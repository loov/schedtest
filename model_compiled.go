package schedtest

import (
	"fmt"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// A block returns true to leave the actor. A change of continuation
// returns false to reload the top frame. Only the code is shared.
// The active frame supplies its own instructions and operands.
type compiledBlock func(*Executor, *frame, int) bool
type compiledBlocks map[string]compiledBlock

// frameShape takes one straight-line prefix. Stop at a change of
// continuation so unrelated successors can share their generated code.
func frameShape(code []ssa.Instruction) (ssac.FrameShape, int, error) {
	var shape ssac.FrameShape
	n := min(len(code), len(shape))
	for j, ins := range code[:n] {
		if _, ok := ins.(*operandCheck); ok {
			shape[j] = ssac.OperandCheckOp
			continue
		}
		op, err := ssac.FrameInstruction(ins)
		if err != nil {
			return shape, 0, err
		}
		shape[j] = op
		if op.EndsBlock() {
			return shape, j + 1, nil
		}
	}
	return shape, n, nil
}

const frameSpan = len(ssac.FrameShape{})

func (code compiledBlocks) bind(f *function) {
	f.bodies = make([]compiledBlock, len(f.code))
	for start := 0; start < len(f.code); {
		shape, n, err := frameShape(f.code[start:])
		if err != nil {
			panic(limitation(err.Error()))
		}
		block := code[shape.Key()]
		if block == nil {
			panic(limitation(fmt.Sprintf("%s: missing compiled block for %s at pc %d", f.fn.Prog.Fset.Position(f.fn.Pos()), f.fn, start)))
		}
		for j := range n {
			f.bodies[start+j] = block
			f.ops[start+j].entry = uint8(j)
		}
		start += n
	}
}

// Count a failing operation before it runs. A recovered panic resumes
// with the remaining budget and the PC still at the faulting operation.
func (v *Executor) chargeBlock() {
	if v.compiledPrefix >= v.stepLimit {
		panic(limitation(fmt.Sprintf("no scheduling point within %d instructions", v.stepLimit)))
	}
	v.compiledPrefix++
}

func (v *Executor) runCompiled() (unwound bool) {
	defer v.recoverFailure(&unwound)
	for len(v.t.frames) > 0 {
		f := v.t.top()
		if f.unwind != 0 {
			if len(f.defers) > 0 {
				v.chargeBlock()
			} else {
				v.compiledPrefix++
			}
			if v.unwind(f) {
				return false
			}
			continue
		}
		if f.bodies[f.pc](v, f, int(f.ops[f.pc].entry)) {
			return false
		}
	}
	return false
}
