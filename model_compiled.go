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

func frameShape(code []ssa.Instruction) (ssac.FrameShape, error) {
	var shape ssac.FrameShape
	for j, ins := range code {
		if _, ok := ins.(*operandCheck); ok {
			shape[j] = ssac.OperandCheckOp
			continue
		}
		op, err := ssac.FrameInstruction(ins)
		if err != nil {
			return shape, err
		}
		shape[j] = op
	}
	return shape, nil
}

const frameSpan = len(ssac.FrameShape{})

func (code compiledBlocks) bind(f *function) {
	f.bodies = make([]compiledBlock, (len(f.code)+frameSpan-1)/frameSpan)
	for j := range f.bodies {
		start := j * frameSpan
		shape, err := frameShape(f.code[start:min(start+frameSpan, len(f.code))])
		if err != nil {
			panic(limitation(err.Error()))
		}
		block := code[shape.Key()]
		if block == nil {
			panic(limitation(fmt.Sprintf("%s: missing compiled block for %s at pc %d", f.fn.Prog.Fset.Position(f.fn.Pos()), f.fn, start)))
		}
		f.bodies[j] = block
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
		// The PC indexes f.code. Unsigned division lets the compiler
		// split it into a block and offset with a shift and a mask.
		const span = uint(frameSpan)
		pc := uint(f.pc)
		if f.bodies[pc/span](v, f, int(pc%span)) {
			return false
		}
	}
	return false
}
