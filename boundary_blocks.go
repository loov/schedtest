//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"

	"github.com/loov/schedtest/internal/command"
	"golang.org/x/tools/go/ssa"
)

// Only the generated child can bind code. Registration ends before the
// tests start. Identical shapes may occur in multiple source variants.
var generatedBlocks = compiledBlocks{}

type SSAOps = frameOps
type SSAFrame = frame

func RegisterSSABlock(key string, block compiledBlock) {
	generatedBlocks[key] = block
}

func SSAAction[T ssa.Instruction](f *frame, _ func(*Executor, *frame, T) bool) T {
	return f.code[f.pc].(T)
}

func SSAValue[T ssa.Instruction](f *frame, _ func(*Executor, T, *operands) int64) (T, *operands) {
	return f.code[f.pc].(T), &f.ops[f.pc]
}

func (v *Executor) SSAEnter(f *frame) bool {
	if v.compiledPrefix < v.directLimit {
		v.compiledPrefix++
		return false
	}
	return v.enterChecked(f)
}

func (v *Executor) enterChecked(f *frame) bool {
	v.chargeBlock()
	return v.sharedMemory && (v.mode == inActor || v.mode == inContract && v.outer == inActor && v.keeps) && v.memoryGate(f.code[f.pc])
}

func (f *frame) SSAAssign(op *operands, x int64) {
	f.regs[op.dst] = x
	f.pc++
}

// A bound memory operation only needs the instruction on the slow path.
func (f *frame) SSAUnOp(v *Executor) {
	op := &f.ops[f.pc]
	if op.bound == loadWord {
		f.SSAAssign(op, v.Load(f.operand(op.x)))
		return
	}
	f.SSAAssign(op, frameOps{}.UnOp(v, f.code[f.pc].(*ssa.UnOp), op))
}

func (f *frame) SSAStore(v *Executor) {
	op := &f.ops[f.pc]
	if op.bound == storeWord {
		v.Store(f.operand(op.x), f.operand(op.y))
		f.pc++
		return
	}
	frameOps{}.Store(v, f, f.code[f.pc].(*ssa.Store))
}

func (f *frame) SSAFieldAddr(v *Executor) {
	op := &f.ops[f.pc]
	if op.direct {
		f.SSAAssign(op, op.fieldAddress(f.operand(op.x)))
		return
	}
	f.SSAAssign(op, frameOps{}.FieldAddr(v, f.code[f.pc].(*ssa.FieldAddr), op))
}

func (f *frame) SSAIndexAddr(v *Executor) {
	op := &f.ops[f.pc]
	if op.direct {
		base, j := f.operand(op.x), f.operand(op.y)
		if op.total < 0 {
			f.SSAAssign(op, v.Index(base, j, op.size))
		} else {
			f.SSAAssign(op, v.ArrayIndex(base, j, op.total, op.size))
		}
		return
	}
	f.SSAAssign(op, frameOps{}.IndexAddr(v, f.code[f.pc].(*ssa.IndexAddr), op))
}

func (frameOps) Communication(v *Executor, _ *frame, _ ssa.Instruction) bool { return v.communicate() }

// RegisterSSAFrames retains the source identity and shared code only.
// Each compilation binds fresh descriptors and initializes its own heap.
func RegisterSSAFrames(variant, file string, line int, literal bool, offset, inputs int, linear, shared bool) {
	sites := compiledSites
	if shared {
		sites = sharedSites
	}
	sites.add(variant, file, line, literal, compiledSite{inputs: inputs, linear: linear, offset: offset})
}

func (site compiledSite) bindManagedMachine(cfg ModelConfig, setup any, input *compiledCase, check modeCheck) (Machine[ModelState], error) {
	var saved any
	if input != nil {
		saved = copyCase(input.value)
	}
	root := compiledRoot{&generatedBlocks, site.offset}
	if site.linear {
		// compileLinear owns the native replay and the reference step.
		return cfg.prepareMachine(setup, saved, &root, check, input.terminal, input.history...)
	}
	m, err := cfg.prepareMachine(setup, saved, &root, check, nil)
	if err != nil {
		return m, fmt.Errorf("schedtest: %s:%d: %w", site.file, site.line, err)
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
}

type frameBinding struct {
	compiledSite
	cfg     ModelConfig
	setup   any
	input   *compiledCase
	variant bool
}

func (b frameBinding) managedMachine() (Machine[ModelState], error) {
	// Replay and observer probes must not recursively cross-check.
	return b.bindManagedMachine(b.cfg, b.setup, b.input, nil)
}

// Keep the typed transition and compact journal on the hot path.
// Bind private replay state only for the final failure. Do not retain
// its snapshots or share a history between concurrent searches.
func bindManagedHistory[S comparable](b frameBinding, src *Machine[S]) {
	if src.History == nil && b.features&implicitSteps != 0 {
		src.History = func(events []Event) []WaitEdge {
			m, err := b.managedMachine()
			if err != nil {
				panic(limitation(err.Error()))
			}
			return m.History(events)
		}
	}
}

func bindFixedMachine[S comparable](b frameBinding, src Machine[S], plan SSANativeProjection) (Machine[ModelState], error) {
	steps := command.Model
	if b.cfg.SharedMemory {
		steps = command.SharedMemory
	}
	bindManagedHistory(b, &src)
	if b.cfg.Mode == ModelOptimized && needsManagedReductions(b, &src) {
		m, err := b.managedMachine()
		if err != nil {
			return m, err
		}
		// Expose one consistent ID space for manual steps, callbacks,
		// accounting and reductions. An intact search without these
		// observations can still run entirely on typed snapshots.
		src.editExecution().steps = steps
		m.execution = &executionData[ModelState]{typed: src, responses: slices.Clone(m.Responses)}
		original := m
		m.built = &original
		return m, nil
	}
	m, err := indexTypedSnapshots(src, b.cfg.Mode, steps)
	if err != nil {
		return m, err
	}
	var setup func(*Scenario)
	if b.input != nil {
		setup = b.input.native(plan.Invariant)
	} else {
		setup = b.setup.(func(*Scenario))
	}
	m.native = compiledNative(m, setup, plan, b)
	return m, nil
}

// The fixed layout can prove symmetry for a simple group. Other groups
// need the model's per-word access records and allocation probes. Even
// with a fixed key, lanes need the entry proof and the indexed walk.
func needsManagedReductions[S comparable](b frameBinding, src *Machine[S]) bool {
	if b.features&actorLanes != 0 {
		return true
	}
	// A compact search can translate edits to Check and Terminal only
	// through the typed state table. Invariants and saved predicates
	// expose those IDs to wrappers around the generated observers.
	if src.Mutation != nil && (b.features&actorInvariant != 0 || src.execution != nil && len(src.execution.bindings.predicates) != 0) {
		return false
	}
	return b.features&actorGroups != 0 && src.Canonical == nil
}

func (opts Options) requestsReductions() bool {
	return !opts.Compact && (opts.Symmetry || opts.Auto || opts.Reduction != ReductionNone)
}
