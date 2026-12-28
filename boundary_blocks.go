//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/command"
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
	sites.add(variant, file, line, compiledSite{inputs: inputs, linear: linear, offset: offset})
}

func (site compiledSite) frames(cfg ModelConfig, setup any, input *compiledCase) (Machine[ModelState], error) {
	var saved any
	if input != nil {
		saved = copyCase(input.value)
	}
	root := compiledRoot{generatedBlocks, site.offset}
	if site.linear {
		// compileLinear owns the native replay and the reference step.
		return cfg.prepareMachine(setup, saved, &root, nil, input.terminal, input.history...)
	}
	m, err := cfg.prepareMachine(setup, saved, &root, nil, nil)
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
	cfg   ModelConfig
	setup any
	input *compiledCase
}

func (b frameBinding) machine() (Machine[ModelState], error) {
	return b.frames(b.cfg, b.setup, b.input)
}

// Keep the typed transition and compact journal on the hot path.
// Bind private replay state only for the final failure. Do not retain
// its snapshots or share a history between concurrent searches.
func bindFrameHistory[S comparable](b frameBinding, src *Machine[S]) {
	if src.History == nil && b.features&implicitSteps != 0 {
		src.History = func(events []Event) []WaitEdge {
			m, err := b.machine()
			if err != nil {
				panic(limitation(err.Error()))
			}
			return m.History(events)
		}
	}
}

func fixedView[S comparable](b frameBinding, src Machine[S], plan SSANativeProjection) (Machine[ModelState], error) {
	steps := command.Model
	if b.cfg.SharedMemory {
		steps = command.SharedMemory
	}
	bindFrameHistory(b, &src)
	if b.cfg.Mode == ModelOptimized && needsFrameReductions(b, &src) {
		m, err := b.machine()
		if err != nil {
			return m, err
		}
		// Expose one consistent ID space for manual steps, callbacks,
		// accounting and reductions. An intact search without these
		// observations can still run entirely on typed snapshots.
		src.execution.steps = steps
		m.execution.typed = src
		m.execution.responses = slices.Clone(m.Responses)
		original := m
		m.built = &original
		return m, nil
	}
	m, err := compiledView(src, b.cfg.Mode, steps)
	if err != nil {
		return m, err
	}
	if b.features&implicitSteps != 0 && !b.cfg.SharedMemory {
		// Only the full-copy replay can tell whether dropping implicit
		// steps would change the route or let an actor run past a failure.
		m.native = func(t *testing.T, f *Failure) (NativeReplay, error) {
			ref, err := b.machine()
			if err != nil {
				return NativeReplay{}, err
			}
			return ref.native(t, f)
		}
	} else if b.input != nil {
		m.native = compiledNative(m, b.input.native(plan.Invariant), plan)
	} else {
		m.native = compiledNative(m, b.setup.(func(*Scenario)), plan)
	}
	return m, nil
}

// The fixed layout can prove symmetry for a simple group. Other groups
// need the model's per-word access records and allocation probes. Even
// with a fixed key, lanes need the entry proof and the indexed walk.
func needsFrameReductions[S comparable](b frameBinding, src *Machine[S]) bool {
	if b.features&actorLanes != 0 {
		return true
	}
	// A compact search can translate edits to Check and Terminal only
	// through the typed state table. Invariants and saved predicates
	// expose those IDs to wrappers around the generated observers.
	if src.Mutation != nil && (b.features&actorInvariant != 0 || len(src.execution.bindings.predicates) != 0) {
		return false
	}
	return b.features&actorGroups != 0 && src.Canonical == nil
}

func (opts Options) frameReductions() bool {
	return !opts.Compact && (opts.Symmetry || opts.Auto || opts.Reduction != ReductionNone)
}
