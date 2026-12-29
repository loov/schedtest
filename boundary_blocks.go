//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"

	"github.com/loov/schedtest/internal/command"
	"golang.org/x/tools/go/ssa"
)

type BlockKey = uint64
type Block = compiledBlock
type FrameOps = frameOps
type Frame = frame

var generatedBlocks compiledBlocks

// LinkBlocks connects generated Go to the frame binder before tests run.
func LinkBlocks(find func(uint64) Block) {
	if generatedBlocks != nil {
		panic("schedtest: multiple compiled block libraries")
	}
	generatedBlocks = find
}

func CurrentAction[T ssa.Instruction](f *frame, _ func(*Executor, *frame, T) bool) T {
	return f.code[f.pc].(T)
}

func CurrentValue[T ssa.Instruction](f *frame, _ func(*Executor, T, *operands) int64) (T, *operands) {
	return f.code[f.pc].(T), &f.ops[f.pc]
}

func (v *Executor) EnterInstruction(f *frame) bool {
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

func (f *frame) Assign(op *operands, x int64) {
	f.regs[op.dst] = x
	f.pc++
}

// A bound memory operation only needs the instruction on the slow path.
func (f *frame) UnOp(v *Executor) {
	op := &f.ops[f.pc]
	if op.bound == loadWord {
		f.Assign(op, v.Load(f.operand(op.x)))
		return
	}
	f.Assign(op, frameOps{}.UnOp(v, f.code[f.pc].(*ssa.UnOp), op))
}

func (f *frame) Store(v *Executor) {
	op := &f.ops[f.pc]
	if op.bound == storeWord {
		v.Store(f.operand(op.x), f.operand(op.y))
		f.pc++
		return
	}
	frameOps{}.Store(v, f, f.code[f.pc].(*ssa.Store))
}

func (f *frame) FieldAddr(v *Executor) {
	op := &f.ops[f.pc]
	if op.direct {
		f.Assign(op, op.fieldAddress(f.operand(op.x)))
		return
	}
	f.Assign(op, frameOps{}.FieldAddr(v, f.code[f.pc].(*ssa.FieldAddr), op))
}

func (f *frame) IndexAddr(v *Executor) {
	op := &f.ops[f.pc]
	if op.direct {
		base, j := f.operand(op.x), f.operand(op.y)
		if op.total < 0 {
			f.Assign(op, v.Index(base, j, op.size))
		} else {
			f.Assign(op, v.ArrayIndex(base, j, op.total, op.size))
		}
		return
	}
	f.Assign(op, frameOps{}.IndexAddr(v, f.code[f.pc].(*ssa.IndexAddr), op))
}

func (frameOps) Communication(v *Executor, _ *frame, _ ssa.Instruction) bool { return v.communicate() }

type frameBinding struct {
	compiledSite
	cfg     ModelConfig
	setup   any
	input   *compiledCase
	variant string
}

func (b frameBinding) managed(check modeCheck) (Machine[ModelState], error) {
	var saved any
	if b.input != nil {
		saved = copyCase(b.input.value)
	}
	root := compiledRoot{code: &generatedBlocks, source: b.source, offset: b.offset, variant: b.variant, shared: b.cfg.SharedMemory, inputs: b.inputs}
	if b.linear {
		// compileLinear owns the native replay and the reference step.
		return b.cfg.prepareMachine(b.setup, saved, &root, check, b.input.terminal, b.input.history...)
	}
	m, err := b.cfg.prepareMachine(b.setup, saved, &root, check, nil)
	if err != nil {
		return m, fmt.Errorf("schedtest: %s:%d: %w", b.file, b.line, err)
	}
	var native func(*Scenario)
	if b.input == nil {
		native = b.setup.(func(*Scenario))
	} else {
		var invariant string
		if m.model.invariant != nil {
			invariant = m.model.checkSites[0]
		}
		native = b.input.native(invariant)
	}
	m.native = nativeRunner(m.model, b.cfg.replacementNames(), native, nil)
	return m, nil
}

func (b frameBinding) scheduling() command.Scheduling {
	if b.cfg.SharedMemory {
		return command.SharedMemory
	}
	return command.Model
}

// Bind private replay state only for the final failure. Do not retain
// its snapshots or share a history between concurrent searches.
func (b *frameBinding) managedHistory(events []Event) []WaitEdge {
	m, err := b.managed(nil)
	if err != nil {
		panic(limitation(err.Error()))
	}
	return m.History(events)
}

// Use managed IDs for manual steps, callbacks, accounting and reductions.
// An intact search without these observations can still run entirely on
// typed snapshots.
func bindManagedReductions[S comparable](b *frameBinding, src Machine[S]) (Machine[ModelState], error) {
	m, err := b.managed(nil)
	if err != nil {
		return m, err
	}
	m.execution = &executionData[ModelState]{typed: src, responses: slices.Clone(m.Responses)}
	original := m
	m.built = &original
	return m, nil
}

// The fixed layout can prove symmetry for a simple group. Other groups
// need the model's per-word access records and allocation probes. Even
// with a fixed key, lanes need the entry proof and the indexed walk.
func needsManagedReductions[S comparable](b *frameBinding, src *Machine[S]) bool {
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
