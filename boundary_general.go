package schedtest

import (
	"bytes"
	"fmt"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

type frameShapes map[string]ssac.FrameShape

// Compile the whole reachable graph, including helpers that first run
// after a park. Use the same operand ordering and phi positions as binding.
func (shapes frameShapes) add(host *ssa.Function, variant *variantBuild, shared bool) (offset int, err error) {
	defer recoverFixed(host, &err)
	fn, cfg := host, ModelConfig{SharedMemory: shared}
	if variant != nil {
		fn, err = variant.resolve(host)
		if err != nil {
			return 0, err
		}
		cfg = variant.config
	}
	if uninstantiated(fn) {
		return 0, fmt.Errorf("%s: need a non-generic scenario", fn)
	}
	for _, free := range fn.FreeVars {
		if !testHandle(free.Type()) {
			return 0, fmt.Errorf("%s: move captured variable %s into scenario setup", fn, free.Name())
		}
	}
	a, err := analyze(fn, cfg)
	if err != nil {
		return 0, err
	}
	p := program{analysis: a, reference: true, funcs: map[*ssa.Function]*function{}}
	for _, target := range a.functions {
		f := p.compiledFunction(target)
		for part := range slices.Chunk(f.code, frameSpan) {
			shape, err := frameShape(part)
			if err != nil {
				return 0, err
			}
			shapes[shape.Key()] = shape
		}
	}
	return fn.Prog.Fset.PositionFor(fn.Pos(), false).Offset, nil
}

func (shapes frameShapes) source(pkg string) []byte {
	var src bytes.Buffer
	fmt.Fprintf(&src, "package %s\nimport st %q\n", pkg, "github.com/loov/schedtest")
	for _, key := range slices.Sorted(maps.Keys(shapes)) {
		shapes[key].Emit(&src)
	}
	return src.Bytes()
}
