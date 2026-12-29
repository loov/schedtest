package schedtest

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// TestCompiledFixedCoverage measures source coverage separately from
// runtime agreement. Each accepted setup gets its own test binary
// because the fixed emitter uses the same declarations for every world.
func TestCompiledFixedCoverage(t *testing.T) {
	mode := os.Getenv("SCHEDTEST_STUDY_COVERAGE")
	if mode == "" {
		t.Skip("set SCHEDTEST_STUDY_COVERAGE to build fixed snapshots for discovered scenarios")
	}
	// Keep the original one-parameter survey comparable across revisions.
	params := 1
	survey := "single"
	if mode == "cases" {
		params = 2
		survey = "cases"
	}
	var results testInventory
	t.Cleanup(func() { results.report(t, survey) })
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
			t.Run(dir, func(t *testing.T) { checkFixedPackage(t, dir, params, &results) })
		}
	}
}

func checkFixedPackage(t *testing.T, dir string, params int, results *testInventory) {
	pkg := loadTestPackage(t, dir)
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
		r := inventorySite(fn)
		a, err := analyzeFixture(fn)
		if err != nil {
			r.Outcome, r.Diagnostic = "analysis-error", err.Error()
			if errors.As(err, new(Limitation)) {
				r.Outcome = "model-limit"
			}
			*results = append(*results, r)
			continue
		}
		analyzed++
		if len(fn.Blocks) > 1 {
			multi++
			if declaresLanes(fn) {
				lanes++
			}
		}
		src, err := emitFixed(fn, &a)
		if err != nil {
			r.Outcome, r.Diagnostic = "rejected", err.Error()
			*results = append(*results, r)
			t.Logf("rejected (setup blocks %d) %v", len(fn.Blocks), err)
			continue
		}
		r.Outcome = "skip"
		t.Run(fn.String(), func(t *testing.T) {
			r.Outcome = "build-failure"
			over := map[string]string{}

			buildMachineTest(t, dir, src, over)
			r.Outcome = "built"
			built++
			if len(fn.Blocks) > 1 {
				compiledMulti++
			}
		})
		*results = append(*results, r)
	}
	if multi > 0 {
		t.Logf("%s multi-block setups %d with lane declarations %d built %d", dir, multi, lanes, compiledMulti)
	}
	t.Logf("%s setups %d analyzed %d built %d", dir, len(roots), analyzed, built)
}

// A lane declaration can occur after an instruction the compiler
// rejects. Count direct declarations separately from the first error.
func declaresLanes(fn *ssa.Function) bool {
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
func analyzeFixture(fn *ssa.Function) (result analysis, err error) {
	defer func() {
		if r := recover(); r != nil {
			l, ok := r.(limitation)
			if !ok {
				panic(r)
			}
			err = Limitation(l)
		}
	}()
	return analyze(fn, ModelConfig{})
}

// TestCompiledFrameCoverage uses the same source population as the two
// fixed surveys. Compile the union of all blocks in one guarded binary.
// Run selected model tests without any fixed factories in the binary.
func TestCompiledFrameCoverage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to compile all frame shapes")
	}
	dirs, err := filepath.Glob("examples/*")
	if err != nil {
		t.Fatal(err)
	}
	const modelDir = "internal/modeltest"
	var registrations strings.Builder
	shapes := frameShapes{}
	var total, analyzed [2]int
	for _, dir := range append(dirs, "internal/modeltest") {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			continue
		}
		pkg := loadTestPackage(t, dir)
		programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
		visitScenarios(pkg, func(fn *ssa.Function) {
			if len(fn.Params) > 2 || fn.Signature.Variadic() || fn.Signature.Results().Len() != 0 || fn.TypeParams().Len() != 0 || len(fn.FreeVars) != 0 {
				return
			}
			i := len(fn.Params) - 1
			total[i]++
			a, err := analyzeFixture(fn)
			if err != nil {
				return
			}
			// The reference compiler can still refuse ambiguous evaluation
			// order after analysis. Require the same typed limitation.
			if err := checkOperandOrder(fn, a); err != nil {
				_, _, got := shapes.add(fn, nil, false)
				if !errors.As(got, new(Limitation)) {
					t.Errorf("%s: want operand order limitation, got %v", fn, got)
				}
				t.Log(err)
				return
			}
			analyzed[i]++
			for _, shared := range []bool{false, true} {
				offset, _, err := shapes.add(fn, nil, shared)
				if err != nil {
					t.Errorf("%s shared=%t: %v", fn, shared, err)
					continue
				}
				if dir == modelDir {
					pos := pkg.Prog.Fset.Position(fn.Pos())
					file := filepath.Join(pkg.Pkg.Path(), filepath.Base(pos.Filename))
					fmt.Fprintf(&registrations, "func init(){st.RegisterFrames(\"\",%q,%d,%t,%d,%d,%t,%t)}\n", file, pos.Line, fn.Parent() != nil, offset, i, historyArgs(fn) != nil, shared)
				}
			}
		})
		programScopes.Delete(pkg.Prog)
	}
	t.Logf("eligible %d/%d ordinary and %d/%d two-parameter setups, %d distinct blocks", analyzed[0], total[0], analyzed[1], total[1], len(shapes))
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(modelDir)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	file := filepath.Join(tmp, "frames.go")
	writeTestFile(t, file, append(shapes.source(meta.Name), registrations.String()...))
	bin, err := buildOverlayTest(t, b, meta, tmp, map[string]string{filepath.Join(meta.Dir, "zz_schedtest_frames_test.go"): file})
	if err != nil {
		t.Fatal(err)
	}
	// Some of these setups can also use a fixed layout. Require the
	// managed implementation to retain the model's histories, native
	// replay and reduction proofs even when specialization is available.
	names := []string{
		"TestWaitGraph", "TestConditionWaitGraph", "TestWakeHistory", "TestChannelAfterCondHistory",
		"TestGoBehavior", "TestLitmus", "TestLaneKept", "TestInferLanes", "TestIndependentEntry", "TestEntryDependency",
		"TestLaneReadConflict", "TestNativeProjection", "TestNativeImplicitChoice", "TestInferredReductions", "TestPartialAllocationOrder",
		"TestIndependentSlots", "TestSymmetryStorage", "TestRecordedCalls", "TestMPSCrsMC", "TestModelBudgets",
		"TestCompositeMapKeys", "TestClosureRelocation", "TestAddressMapOrder", "TestDynamicMapKeys",
		"TestSyncMapRangeUpdates", "TestTimerReachability", "TestRecursiveOnceWait", "TestRecoverInInterfaceMethod",
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run=^("+strings.Join(names, "|")+")$")
	if outcome, log := collectTestResult(cmd, modelDir, names...); outcome != "pass" {
		t.Fatalf("%s: %s", outcome, log)
	}
	t.Logf("%d tests passed with managed frames", len(names))
}

func checkOperandOrder(root *ssa.Function, a analysis) (err error) {
	defer recoverFixed(root, &err)
	for _, fn := range a.functions {
		orderOperands(fn)
	}
	return nil
}
