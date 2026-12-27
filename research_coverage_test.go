package schedtest

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestStudyFixedCoverage measures source coverage separately from
// runtime agreement. Each accepted setup gets its own test binary
// because the fixed emitter uses the same declarations for every world.
func TestStudyFixedCoverage(t *testing.T) {
	mode := os.Getenv("SCHEDTEST_STUDY_COVERAGE")
	if mode == "" {
		t.Skip("set SCHEDTEST_STUDY_COVERAGE to build fixed snapshots for discovered scenarios")
	}
	// Keep the original one-parameter survey comparable across revisions.
	params := 1
	if mode == "cases" {
		params = 2
	}
	dirs, err := filepath.Glob("examples/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range append(dirs, "internal/modeltest") {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			t.Run(dir, func(t *testing.T) { studyFixedPackage(t, dir, params) })
		}
	}
}

func studyFixedPackage(t *testing.T, dir string, params int) {
	pkg := studyPackage(t, dir)
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
	var roots []*ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		if len(fn.Params) == params && !fn.Signature.Variadic() && fn.Signature.Results().Len() == 0 &&
			fn.TypeParams().Len() == 0 && len(fn.FreeVars) == 0 {
			roots = append(roots, fn)
		}
	})
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	var analyzed, built, multi, lanes, compiledMulti int
	for _, fn := range roots {
		a := studyAnalysis(fn)
		if a == nil {
			continue
		}
		analyzed++
		if len(fn.Blocks) > 1 {
			multi++
			if studyDeclaresLanes(fn) {
				lanes++
			}
		}
		src, err := emitFixed(fn, a)
		if err != nil {
			t.Logf("rejected (setup blocks %d) %v", len(fn.Blocks), err)
			continue
		}
		t.Run(fn.String(), func(t *testing.T) {
			over := map[string]string{}
			guardRunners(t, over)
			studyBuild(t, dir, src, over)
			built++
			if len(fn.Blocks) > 1 {
				compiledMulti++
			}
		})
	}
	if multi > 0 {
		t.Logf("%s multi-block setups %d with lane declarations %d built %d", dir, multi, lanes, compiledMulti)
	}
	t.Logf("%s setups %d analyzed %d built %d", dir, len(roots), analyzed, built)
}

// A lane declaration can occur after an instruction the compiler
// rejects. Count direct declarations separately from the first error.
func studyDeclaresLanes(fn *ssa.Function) bool {
	pkg := fn.Prog.ImportedPackage("github.com/loov/schedtest")
	if pkg == nil {
		return false
	}
	scope := pkg.Pkg.Scope()
	lanes, infer := scope.Lookup("Lanes"), scope.Lookup("InferLanes")
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if call, ok := ins.(*ssa.Call); ok {
				if callee := call.Call.StaticCallee(); callee != nil {
					if obj := callee.Object(); obj != nil && (obj == lanes || obj == infer) {
						return true
					}
				}
			}
		}
	}
	return false
}

// Analysis can report a model limitation by panic during discovery.
// Keep that recovery separate from the emitter and the compiler.
func studyAnalysis(fn *ssa.Function) *analysis {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(limitation); !ok {
				panic(r)
			}
		}
	}()
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		return nil
	}
	return &a
}
