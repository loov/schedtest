//go:build schedtest_ssa

package schedtest

import (
	"fmt"

	"golang.org/x/tools/go/ssa"
)

// Only the generated child can bind code. Registration ends before the
// tests start. Identical shapes may occur in multiple source variants.
var generatedBlocks = blockBinders{}

type SSAOps = frameOps
type SSAFunction = function
type SSAFrame = frame
type SSABlock = compiledBlock

func RegisterSSABlock(key string, bind func(*function, int) compiledBlock) {
	generatedBlocks[key] = bind
}

func SSAAction[T ssa.Instruction](fn *function, pc int, _ func(*Executor, *frame, T) bool) T {
	return fn.code[pc].(T)
}

func SSAValue[T ssa.Instruction](fn *function, pc int, _ func(*Executor, T, *operands) int64) (T, *operands) {
	return fn.code[pc].(T), &fn.ops[pc]
}

func (v *Executor) SSAEnter(ins ssa.Instruction) bool {
	v.chargeBlock()
	return v.sharedMemory && (v.mode == inActor || v.mode == inContract && v.outer == inActor && v.keeps) && v.memoryGate(ins)
}

func (f *frame) SSAAssign(op *operands, x int64) {
	f.regs[op.dst] = x
	f.pc++
}

func (frameOps) Communication(v *Executor, _ *frame, _ ssa.Instruction) bool { return v.communicate() }

// RegisterSSAFrames retains the source identity and shared code only.
// Each compilation binds fresh descriptors and initializes its own heap.
func RegisterSSAFrames(variant, file string, line, offset, inputs int, linear, shared bool) {
	sites := compiledSites
	if shared {
		sites = sharedSites
	}
	sites.add(variant, file, line, compiledSite{
		inputs: inputs, linear: linear,
		compile: func(cfg ModelConfig, setup any, input *compiledCase) (Machine[ModelState], error) {
			var saved any
			if input != nil {
				saved = copyCase(input.value)
			}
			root := compiledRoot{generatedBlocks, offset}
			if linear {
				// compileLinear owns the native replay and the reference step.
				return cfg.prepareMachine(setup, saved, &root, nil, input.terminal, input.history...)
			}
			m, err := cfg.prepareMachine(setup, saved, &root, nil, nil)
			if err != nil {
				return m, fmt.Errorf("schedtest: %s:%d: %w", file, line, err)
			}
			var native func(*Scenario)
			if input == nil {
				native = setup.(func(*Scenario))
			} else {
				var invariant string
				if m.model.invariant != nil {
					invariant = m.model.checkSites[0]
				}
				native = input.native(invariant)
			}
			m.native = nativeRunner(m.model, cfg.replacementNames(), native, nil)
			return m, nil
		},
	})
}
