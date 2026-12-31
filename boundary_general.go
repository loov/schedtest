package schedtest

import (
	"go/token"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type frameShapes map[uint64]compiler.FrameShape

// A typed snapshot can omit data needed to explain a failure. Record
// the relevant operations across the entire reachable graph, including
// helpers and deferred calls.
type frameFeatures uint8

const (
	implicitSteps frameFeatures = 1 << iota
	actorGroups
	actorLanes
	actorInvariant
	actorDefers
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
		if _, ok := x.(*ssa.Defer); ok {
			*flags |= actorDefers
		}
		op := intrinsicOf(x.Common().StaticCallee())
		switch {
		case op.is("schedtest.Scenario.Invariant"):
			*flags |= actorInvariant
		case op.is("schedtest.Scenario.Group"):
			*flags |= actorGroups
		case op.is("schedtest.Scenario.Lanes"), op.is("schedtest.Scenario.InferLanes"):
			*flags |= actorLanes
		}
		if op != nil && !op.chooses() && (op.in[inActor] == parks || op.gap == gapBefore) {
			*flags |= implicitSteps
		}
	}
}

// Compile the whole reachable graph, including helpers that first run
// after a park. Use the same operand ordering and phi positions as binding.
func (shapes frameShapes) collect(a analysis) (flags frameFeatures, err error) {
	for _, target := range a.functions {
		f := functionLayout{fn: target}
		f.orderCode(&a)
		for _, ins := range f.code {
			var op operands
			op.describe(&a, ins)
			flags.observe(ins)
		}
		for code := f.code; len(code) > 0; {
			shape, n, err := frameShape(code)
			if err != nil {
				return 0, err
			}
			shapes[shape.Key()] = shape
			code = code[n:]
		}
	}
	return flags, nil
}

func (shapes frameShapes) source(pkg string) compiler.Source {
	var src compiler.Source
	src.Line("package %s\nimport @st %q", pkg, "github.com/loov/schedtest")
	src.Line("func init(){@st.LinkBlocks(func(key @st.GoUint64) @st.Block {switch key{")
	for _, key := range slices.Sorted(maps.Keys(shapes)) {
		shapes[key].Emit(&src)
	}
	src.Line("};var missing @st.Block;return missing})}")
	return src
}
