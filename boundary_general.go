package schedtest

import (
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
func (shapes frameShapes) collect(a analysis) (flags frameFeatures, err error) {
	p := program{analysis: a, reference: true, funcs: map[*ssa.Function]*function{}}
	for _, target := range a.functions {
		f := p.compiledFunction(target)
		for _, ins := range f.code {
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

func (shapes frameShapes) source(pkg string) ssac.Source {
	var src ssac.Source
	src.Line("package %s\nimport @st %q", pkg, "github.com/loov/schedtest")
	src.Line("func init(){@st.LinkBlocks(func(key @st.BlockKey) @st.Block {switch key{")
	for _, key := range slices.Sorted(maps.Keys(shapes)) {
		shapes[key].Emit(&src)
	}
	src.Line("};var missing @st.Block;return missing})}")
	return src
}
