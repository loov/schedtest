package schedtest

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// TestCompiledFixedCoverage measures source coverage separately from
// runtime agreement. Bind each layout under a private prefix so the
// survey can link several setups in one test binary.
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
	checkSnapshotCoverage(t, survey, []int{params}, "examples/*", modelDir)
}

// Build the linked factory in the original package. Standalone Go
// declarations cannot check the import bindings, named operands or
// observation hooks that a test actually executes.
func TestTypedCoverage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_TYPED") == "" {
		t.Skip("set SCHEDTEST_STUDY_TYPED to survey typed snapshots")
	}
	// Check the same SSA root on both paths. This also covers new
	// scenarios and moved literals without an inventory from a prior run.
	checkSnapshotCoverage(t, "typed", []int{1, 2}, "examples/*", modelDir, "internal/compilertest/*")
}

func checkSnapshotCoverage(t *testing.T, survey string, params []int, patterns ...string) {
	var results testInventory
	t.Cleanup(func() { results.report(t, survey) })
	var dirs []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) == 0 {
			t.Fatalf("no packages match %q", pattern)
		}
		dirs = append(dirs, matches...)
	}
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			t.Run(dir, func(t *testing.T) { checkSnapshotPackage(t, dir, params, survey == "typed", &results) })
		}
	}
}

func checkSnapshotPackage(t *testing.T, dir string, params []int, typed bool, results *testInventory) {
	meta, pkg := testPackageSource(t, dir)
	emit := emitFixedTemplate
	reject := map[*ssa.Function]bool{}
	shadow := false
	if typed {
		emit = emitTypedTemplate
		linker, err := newTestLinker(meta, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		shadow = linker.names(pkg).shadow
		for _, name := range typedRejections[dir] {
			fn := pkg.Func(name)
			if fn == nil {
				t.Fatalf("missing negative fixture %s", name)
			}
			reject[fn] = true
		}
	}
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
	var roots []*ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		if slices.Contains(params, len(fn.Params)) && !fn.Signature.Variadic() && fn.Signature.Results().Len() == 0 &&
			fn.TypeParams().Len() == 0 && len(fn.FreeVars) == 0 {
			roots = append(roots, fn)
		}
	})
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	var analyzed, built, multi, lanes, compiledMulti int
	// Bound the size of the generated package. The model tests alone
	// contain over a thousand setups.
	const batchSize = 32
	for batch := range slices.Chunk(roots, batchSize) {
		files := map[string]string{}
		var pending []int
		var batchMulti int
		for _, fn := range batch {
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
			src, err := emit(fn, &a, nil)
			if reject[fn] {
				if err == nil {
					t.Errorf("%s unexpectedly accepted", fn)
				}
				r.Outcome = "expected-rejection"
				*results = append(*results, r)
				continue
			}
			if err != nil {
				if typed {
					if _, previous := emitFixedTemplate(fn, &a, nil); previous == nil {
						t.Errorf("%s has a fixed layout but no typed snapshot: %v", fn, err)
					}
				}
				r.Outcome, r.Diagnostic = "rejected", err.Error()
				*results = append(*results, r)
				t.Logf("rejected (setup blocks %d) %v", len(fn.Blocks), err)
				continue
			}
			if shadow {
				// The public linker uses managed frames when a declaration
				// hides a builtin. Check the standalone source separately.
				cfg, err := typedConfig(fn, &a)
				if err != nil {
					t.Fatal(err)
				}
				code, err := cfg.Compile(fn, "State")
				if err != nil {
					t.Fatal(err)
				}
				checkStandalone(t, fn, code)
				r.Outcome = "standalone"
				*results = append(*results, r)
				continue
			}
			i := len(*results)
			name := fmt.Sprintf("coverage%d", i)
			addFixtureSource(t, dir, files, name, src.Bind(name+"_"))
			pending = append(pending, i)
			r.Outcome = "build-failure"
			*results = append(*results, r)
			if len(fn.Blocks) > 1 {
				batchMulti++
			}
		}
		if len(pending) == 0 {
			continue
		}
		b := gosource.Build{Context: t.Context()}
		if _, err := buildOverlayTest(t, b, dir, t.TempDir(), files); err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		for _, i := range pending {
			(*results)[i].Outcome = "built"
		}
		built += len(pending)
		compiledMulti += batchMulti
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
	index := setupIndex{}
	shapes := frameShapes{}
	var total, analyzed [2]int
	for _, dir := range append(dirs, modelDir) {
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
				_, got := (setupRequest{host: fn}).layout(shapes)
				if !errors.As(got, new(Limitation)) {
					t.Errorf("%s: want operand order limitation, got %v", fn, got)
				}
				t.Log(err)
				return
			}
			analyzed[i]++
			for _, shared := range []bool{false, true} {
				layout, err := (setupRequest{host: fn, shared: shared}).layout(shapes)
				if err != nil {
					t.Errorf("%s shared=%t: %v", fn, shared, err)
					continue
				}
				if dir == modelDir {
					addr := setupPosition(pkg.Pkg.Path(), fn)
					index.add(addr, selection{literal: fn.Parent() != nil, shared: shared}, layout.managedExpr())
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
	writeTestFile(t, file, referenceSource(meta.Name, shapes, index))
	bin, err := buildOverlayTest(t, b, meta.Dir, tmp, map[string]string{filepath.Join(meta.Dir, "zz_schedtest_frames_test.go"): file})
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
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run="+topLevelTests(t, names))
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
