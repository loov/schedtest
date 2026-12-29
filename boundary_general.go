package schedtest

import (
	"bytes"
	"fmt"
	"go/token"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

type frameShapes map[uint64]ssac.FrameShape

// A fixed snapshot can omit data needed to explain a failure. Record
// the relevant operations across the entire reachable graph, including
// helpers and deferred calls.
type frameFeatures uint8

const (
	implicitSteps frameFeatures = 1 << iota
	actorGroups
	actorLanes
	actorInvariant
)

func (flags *frameFeatures) observe(ins ssa.Instruction) {
	switch x := ins.(type) {
	case *ssa.Select, *ssa.Send:
		*flags |= implicitSteps
	case *ssa.UnOp:
		if x.Op == token.ARROW {
			*flags |= implicitSteps
		}
	case ssa.CallInstruction:
		op := intrinsicOf(x.Common().StaticCallee())
		switch {
		case op.is("schedtest.Scenario.Invariant"):
			*flags |= actorInvariant
		case op.is("schedtest.Scenario.Group"):
			*flags |= actorGroups
		case op.is("schedtest.Lanes"), op.is("schedtest.InferLanes"):
			*flags |= actorLanes
		}
		if op != nil && !op.chooses() && (op.in[inActor] == parks || op.gap == gapBefore) {
			*flags |= implicitSteps
		}
	}
}

// Compile the whole reachable graph, including helpers that first run
// after a park. Use the same operand ordering and phi positions as binding.
func (shapes frameShapes) add(host *ssa.Function, variant *variantBuild, shared bool) (offset int, flags frameFeatures, err error) {
	defer recoverFixed(host, &err)
	fn, cfg := host, ModelConfig{SharedMemory: shared}
	if variant != nil {
		fn, err = variant.resolve(host)
		if err != nil {
			return 0, 0, err
		}
		cfg = variant.config
	}
	if err := checkSetupBindings(fn); err != nil {
		return 0, 0, err
	}
	a, err := analyze(fn, cfg)
	if err != nil {
		return 0, 0, err
	}
	p := program{analysis: a, reference: true, funcs: map[*ssa.Function]*function{}}
	for _, target := range a.functions {
		f := p.compiledFunction(target)
		for _, ins := range f.code {
			flags.observe(ins)
		}
		for code := f.code; len(code) > 0; {
			shape, n, err := frameShape(code)
			if err != nil {
				return 0, 0, err
			}
			shapes[shape.Key()] = shape
			code = code[n:]
		}
	}
	return fn.Prog.Fset.PositionFor(fn.Pos(), false).Offset, flags, nil
}

func (shapes frameShapes) source(pkg string) []byte {
	var src bytes.Buffer
	fmt.Fprintf(&src, "package %s\nimport st %q\n", pkg, "github.com/loov/schedtest")
	fmt.Fprintln(&src, "func init(){st.LinkBlocks(func(key uint64) st.Block {switch key{")
	for _, key := range slices.Sorted(maps.Keys(shapes)) {
		shapes[key].Emit(&src)
	}
	fmt.Fprintln(&src, "};return nil})}")
	return src.Bytes()
}
