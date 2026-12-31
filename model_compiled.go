package schedtest

import (
	"fmt"
	"sync"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// A block returns true to leave the actor. A change of continuation
// returns false to reload the top frame. Only the code is shared.
// The active frame supplies its own instructions and operands.
type compiledBlock func(*executor, *frame, int) bool

// Block lookup happens once when binding a function. Running an actor
// jumps directly to its compiled continuation, including after a park.
type compiledBlocks func(uint64) compiledBlock

// Registrations finish before tests start. Different tables can
// implement the same shape with different generated functions.
type frameKey struct {
	fn     *ssa.Function
	blocks *compiledBlocks
}

// A managed template contains only immutable data. Its inputs
// refer to SSA values and register numbers, never saved words.
type frameTemplate struct {
	ops      []operands
	bodies   []compiledBlock
	edges    []phiEdge
	literals []int64
}

// Managed operands use only local register numbers and literal words.
// Bind the unmodified call graph once for each generated block table.
// The reference runner still builds its own unoptimized operations.
func (p *programBuilder) frameTemplates(fn *ssa.Function) *sync.Map {
	if p.compiledBlocks == nil || p.reference || fn == p.pkgInit ||
		len(p.yields) != 0 || len(p.reject) != 0 || len(p.replacements) != 0 || len(p.unusedClosures) != 0 {
		return nil
	}
	if shared, ok := programScopes.Load(fn.Prog); ok {
		return &shared.(*scopes).frames
	}
	return nil
}

// frameShape takes one straight-line prefix. Stop at a change of
// continuation so unrelated successors can share their generated code.
func frameShape(code []ssa.Instruction) (compiler.FrameShape, int, error) {
	var shape compiler.FrameShape
	n := min(len(code), len(shape))
	for j, ins := range code[:n] {
		if _, ok := ins.(*flow.OperandCheck); ok {
			shape[j] = compiler.OperandCheckOp
			continue
		}
		op, err := compiler.FrameInstruction(ins)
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

const frameSpan = len(compiler.FrameShape{})

func (code compiledBlocks) bind(f *functionCode) {
	f.bodies = make([]compiledBlock, len(f.code))
	for start := 0; start < len(f.code); {
		shape, n, err := frameShape(f.code[start:])
		if err != nil {
			panic(modelruntime.Limitation(err.Error()))
		}
		block := code(shape.Key())
		if block == nil {
			panic(modelruntime.Limitation(fmt.Sprintf("%s: missing compiled block for %s at pc %d", f.fn.Prog.Fset.Position(f.fn.Pos()), f.fn, start)))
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
func (v *executor) chargeBlock() {
	if v.compiledPrefix >= v.stepLimit {
		panic(modelruntime.Limitation(fmt.Sprintf("no scheduling point within %d instructions", v.stepLimit)))
	}
	v.compiledPrefix++
}

func (v *executor) runCompiled() (unwound bool) {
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
