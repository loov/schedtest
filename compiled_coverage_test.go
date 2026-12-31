package schedtest

import (
	"cmp"
	"encoding/json"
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

// Compile each factory with the package declarations it will use.
func TestTypedCoverage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_TYPED") == "" {
		t.Skip("set SCHEDTEST_STUDY_TYPED to survey typed snapshots")
	}
	checkSnapshotCoverage(t, "examples/*", modelDir, "internal/compilertest/*")
}

func checkSnapshotCoverage(t *testing.T, patterns ...string) {
	var results testInventory
	t.Cleanup(func() { results.report(t, "typed") })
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
			t.Run(dir, func(t *testing.T) { checkSnapshotPackage(t, dir, &results) })
		}
	}
}

func checkSnapshotPackage(t *testing.T, dir string, results *testInventory) {
	meta, pkg := testPackageSource(t, dir)
	reject := map[*ssa.Function]bool{}
	linker, err := newTestLinker(meta, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	shadow := linker.names(pkg).shadow
	rejections := expectedRejections(dir)
	for _, name := range rejections {
		fn := pkg.Func(name)
		if fn == nil {
			t.Fatalf("missing negative fixture %s", name)
		}
		reject[fn] = true
	}
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
	var roots []*ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		if (len(fn.Params) == 1 || len(fn.Params) == 2) && !fn.Signature.Variadic() && fn.Signature.Results().Len() == 0 &&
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
				if reject[fn] {
					delete(reject, fn)
					t.Errorf("%s: analysis bypassed the expected rejection: %v", fn, err)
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
			src, err := emitTypedTemplate(fn, &a)
			if reject[fn] {
				delete(reject, fn)
				r.Outcome = rejectionOutcome(src, err)
				if r.Outcome != "expected-rejection" {
					r.Diagnostic = fmt.Sprintf("%d source bytes, error %v", len(src), err)
					t.Errorf("%s: %s (%s)", fn, r.Outcome, r.Diagnostic)
				}
				*results = append(*results, r)
				continue
			}
			if err != nil {
				r.Outcome, r.Diagnostic = "rejected", err.Error()
				*results = append(*results, r)
				t.Logf("rejected (setup blocks %d) %v", len(fn.Blocks), err)
				continue
			}
			if shadow {
				// The package hides a builtin and uses managed frames. Compile
				// the same factory outside that scope to check its declarations.
				files := map[string]string{}
				addIsolatedSnapshot(t, files, "Snapshot", src)
				if _, err := buildOverlayTest(t, gosource.Build{Context: t.Context()}, snapshotDir, t.TempDir(), files); err != nil {
					t.Fatal(err)
				}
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
	for _, name := range rejections {
		if fn := pkg.Func(name); reject[fn] {
			r := inventorySite(fn)
			r.Outcome, r.Diagnostic = "missing", "negative fixture never reached the compiler"
			*results = append(*results, r)
			t.Errorf("%s: %s", fn, r.Diagnostic)
		}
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

// TestCompiledFrameCoverage compiles the union of all blocks in one guarded binary.
// Run selected model tests without any snapshot factories in the binary.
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
	// Some of these setups can also use a typed layout. Require the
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
	defer recoverCompilation(root, &err)
	for _, fn := range a.functions {
		orderOperands(fn)
	}
	return nil
}

// The coverage survey records one result per source site. The package
// study records one per test invocation, which can use several sites.
type inventoryResult struct {
	Package     string
	Declaration string
	Subtest     string `json:",omitempty"`
	File        string
	Line        int
	Column      int
	Config      string
	Fixture     string `json:",omitempty"`
	Input       string `json:",omitempty"`
	Outcome     string
	Diagnostic  string `json:",omitempty"`
}

func inventorySite(fn *ssa.Function) inventoryResult {
	pos := fn.Prog.Fset.Position(fn.Pos())
	return inventoryResult{
		Package: fn.Pkg.Pkg.Path(), Declaration: fn.RelString(fn.Pkg.Pkg),
		File: filepath.Base(pos.Filename), Line: pos.Line, Column: pos.Column,
		Config: "default",
	}
}

// A named fixture can move. For the uncurated survey, a moved literal
// needs review. Reusing an SSA closure number could hide a lost site.
type inventoryKey struct {
	pkg, config, fixture, input, file string
	line, column                      int
}

func (r inventoryResult) key() inventoryKey {
	k := inventoryKey{pkg: r.Package, config: r.Config, fixture: r.Fixture, input: r.Input}
	if r.Fixture == "" {
		k.file, k.line, k.column = r.File, r.Line, r.Column
	}
	return k
}

type testInventory []inventoryResult

func (results testInventory) index() (map[inventoryKey]string, error) {
	out := make(map[inventoryKey]string, len(results))
	for _, r := range results {
		k := r.key()
		if k.pkg == "" || k.config == "" || k.fixture == "" && (k.file == "" || k.line == 0) {
			return nil, fmt.Errorf("incomplete study result for %q", r.Declaration)
		}
		if _, ok := out[k]; ok {
			return nil, fmt.Errorf("duplicate study result for %+v", k)
		}
		switch r.Outcome {
		case "built", "standalone", "pass", "expected-rejection", "expected-violation",
			"analysis-error", "model-limit", "rejected", "build-failure", "missing", "skip", "mismatch",
			"unexpected-acceptance", "invalid-rejection":
		default:
			return nil, fmt.Errorf("unknown study outcome %q for %+v", r.Outcome, k)
		}
		out[k] = r.Outcome
	}
	return out, nil
}

func (results testInventory) compare(previous testInventory) error {
	now, err := results.index()
	if err != nil {
		return err
	}
	if _, err := previous.index(); err != nil {
		return err
	}
	for _, r := range previous {
		got, ok := now[r.key()]
		switch r.Outcome {
		case "built", "standalone", "pass", "expected-rejection", "expected-violation":
		case "rejected", "model-limit":
			// Named corpus tests must stay in the selection even when
			// unsupported. Source surveys only pin successful sites.
			if r.Fixture == "" || got == "pass" {
				continue
			}
		default:
			continue
		}
		if got == r.Outcome {
			continue
		}
		if !ok {
			got = "missing"
		}
		name := r.Declaration
		if r.Subtest != "" {
			name += "/" + r.Subtest
		}
		if name == "" {
			name = r.Fixture
		}
		return fmt.Errorf("%s %s:%d:%d %s (config=%q input=%q) changed from %s to %s",
			r.Package, r.File, r.Line, r.Column, name, r.Config, r.Input, r.Outcome, got)
	}
	return nil
}

// Write failed runs too. Use separate directories for a new inventory
// and its baseline so a failed run cannot overwrite the comparison.
func (results testInventory) report(t *testing.T, name string) {
	t.Helper()
	var previous testInventory
	base := os.Getenv("SCHEDTEST_STUDY_BASELINE")
	if base != "" {
		data, err := os.ReadFile(filepath.Join(base, name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &previous); err != nil {
			t.Fatal(err)
		}
		if len(previous) == 0 {
			t.Fatal("empty study baseline")
		}
	}
	if err := results.compare(previous); err != nil {
		t.Error(err)
	}
	if dir := os.Getenv("SCHEDTEST_STUDY_INVENTORY"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".json")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(results)
		closeErr := f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		t.Logf("%d study results in %s", len(results), path)
	}
}

func TestCompiledInventory(t *testing.T) {
	built := inventoryResult{Package: "pkg", Config: "default", File: "setup.go", Line: 10, Column: 1, Outcome: "built"}
	rejected := built
	rejected.Column++
	rejected.Outcome = "rejected"
	previous := testInventory{built, rejected}
	lost, added := built, rejected
	lost.Outcome, added.Outcome = "rejected", "built"
	if (testInventory{lost, added}).compare(previous) == nil {
		t.Fatal("one new build hid a lost build")
	}
	if (testInventory{built, added}).compare(previous) != nil {
		t.Fatal("an additional build broke the comparison")
	}
	fixture := inventoryResult{Package: "pkg", Config: "default", Fixture: "probe", Input: "seed=3", Outcome: "expected-violation"}
	moved := fixture
	moved.Line++
	if err := (testInventory{moved}).compare(testInventory{fixture}); err != nil {
		t.Fatal(err)
	}
	other := fixture
	other.Input = "seed=4"
	verified := fixture
	verified.Declaration, verified.Subtest = "TestProbe", "row"
	verified.Config = "default,Verify"
	for _, now := range []testInventory{nil, {other}, {verified}, {fixture, fixture}} {
		if now.compare(testInventory{fixture}) == nil {
			t.Fatalf("accepted a missing or duplicated invocation: %v", now)
		}
	}
	skipped := verified
	skipped.Outcome = "skip"
	err := (testInventory{fixture, skipped}).compare(testInventory{fixture, verified})
	if err == nil || !strings.Contains(err.Error(), "TestProbe/row") || !strings.Contains(err.Error(), verified.Config) {
		t.Fatalf("lost subtest or configuration in comparison: %v", err)
	}
	t.Setenv("SCHEDTEST_STUDY_BASELINE", "")
	t.Setenv("SCHEDTEST_STUDY_INVENTORY", t.TempDir())
	previous.report(t, "sample")
	t.Setenv("SCHEDTEST_STUDY_BASELINE", os.Getenv("SCHEDTEST_STUDY_INVENTORY"))
	t.Setenv("SCHEDTEST_STUDY_INVENTORY", t.TempDir())
	testInventory{built, added}.report(t, "sample")
}

func TestCompiledCorpusSelection(t *testing.T) {
	for _, outcome := range []string{"rejected", "model-limit"} {
		row := inventoryResult{Package: "pkg", Config: "compiled", Fixture: "TestProgram", Outcome: outcome}
		previous := testInventory{row}
		passed, other, changed := row, row, row
		passed.Outcome = "pass"
		other.Package = "other"
		changed.Outcome = "skip"
		for _, now := range []testInventory{nil, {other}, {changed}} {
			if err := now.compare(previous); err == nil {
				t.Errorf("lost %s fixture in %v", outcome, now)
			}
		}
		for _, now := range []testInventory{previous, {passed}} {
			if err := now.compare(previous); err != nil {
				t.Error(err)
			}
		}
	}
}
