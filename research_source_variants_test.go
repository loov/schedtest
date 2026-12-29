package schedtest

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Only tests needing source variants or an explicit backend choice
// belong here. The full audit runs everything else in the ordinary
// guarded package, including new tests and fuzz seeds.
var declaredStudies = []struct{ name, tests string }{
	{"package", `
 TestReplacement TestReplacementReceiver TestNativeReplacementMismatch
 TestReplayNativePanicOrigin TestReplayNativeRunsOnce TestReplayNativeRefusesInterpretedConditions
 TestNativeCaseConfig TestNativeCasePanic TestNativeNamedPanic TestNativeErrorPanic
 TestNativeAggregatePanic TestNativeLocalPanic TestNativeBuiltinErrorPanic TestNativeRuntimePanic
 TestNativeWrappedPanic TestNativeSentinelPanic TestNativePrivateSentinel TestNativePanicIdentity
 TestNativeGenericIdentifier TestNativeJoinedIdentity TestNativeModelStop TestNativeShadowedPanic
 TestReplaceInvoke TestReplaceInvokeOnce TestReplaceErrno TestReplaceErrnoIs TestReplaceGlobalFunction
 TestFormatReplacedErrno TestFormatJoinedErrno TestGlobalReplaced TestGenericPoolFactory
 TestSentinelTypes TestSentinelNames TestReplacedOperation
 `},
	{"moves", `TestShiftedSetup TestShiftedPromotedSetup`},
	{"overlays", `
 TestModelMisuseMutation TestCaseOverlayLayout TestHistoryOverlayLayout
 TestEnsuresGuardedElsewhere TestEnsuresPlainRead TestContractWithoutEffect TestSnapshotStates
 TestContractLoadErrors TestAssertLoadErrors TestOldLoadErrors TestEnsuresGuardedField
 TestDirectiveNames TestDirectiveText TestInvariantReceiver TestContractLineDirective
 TestEnsuresGuardedForms TestAssertUnreachable TestSentinelFailureText TestErrnoIs
 TestSentinelPanicText TestGlobalSentinel TestImportedMethod TestTypeInvariantLoadErrors
 TestAliasReceiver TestOverlayNotLoaded TestOverlaySourceLine TestLockerLoads
 TestLockOrderLoadErrors TestLockOrderClasses TestConflictingMethodDirectives
 `},
	{"reference", `
 TestArrayRanges TestConstantText TestConstantReal TestIntegralConstants
 TestIntegralLaneCounter TestNarrowConstant TestRoundedConstant TestTruncatedConstant
 TestReusedSlotHistory TestReusedSlotAcquirer TestIODiscard TestNativeBoundsPanic
 TestNativeFaultIdentity TestNativeCancellationPanic TestNativeCheckPanic
 TestNativeSpecPanicValue TestNativeSpecPanicGraph TestNativeLinearCompletion
 TestNativeLinearProgress TestNativeShorterPanic FuzzInterpreterValues
 `},
	{"setup", `
 TestFreshGlobals TestCopiedActor TestNamedSetupSignature TestSnapshot
 TestDirectiveLocal TestDirectiveInside TestDirectiveReplaced TestSourceImportIdentity
 `},
	{"snapshots", `
 TestSnapshotFailures TestSnapshotSteps TestSnapshotRandom TestSnapshotActs
 TestDirectiveStays TestSnapshotDeferred TestDirectiveLocks
 `},
	{"locks", `TestDirectiveLocksRandom TestDirectiveLocksTable TestDirectiveWaits TestDirectiveCan`},
	{"starts", `TestDirectiveStarts`},
}

// TestStudyDeclared runs each group in two binaries. The reference
// binary supplies the declarations that RunTestWithVariants normally
// gets from the caller. The second binary traps the legacy runners.
func TestStudyDeclared(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest variants")
	}
	for _, group := range declaredStudies {
		t.Run(group.name, func(t *testing.T) {
			t.Parallel()
			studyDeclared(t, strings.Fields(group.tests))
		})
	}
}

// Discover the remainder in the executable that will run it. Require
// every selection to start and pass, including each declared group in
// the inventory. The corpus drivers build their own binaries.
func studyRemainder(t *testing.T, dir, bin string) {
	list := exec.CommandContext(t.Context(), bin, "-test.list=^(Test|Fuzz)")
	list.Dir = dir
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	for _, group := range declaredStudies {
		for _, name := range strings.Fields(group.tests) {
			if prev, dup := groups[name]; dup {
				t.Fatalf("%s in both %s and %s", name, prev, group.name)
			}
			groups[name] = group.name
		}
	}
	var selected []string
	var tests, fuzz int
	for _, name := range strings.Fields(string(out)) {
		switch name {
		case "TestGoStdlib", "TestGoCorpus", "TestXSyncCorpus":
			continue
		}
		if strings.HasPrefix(name, "Fuzz") {
			fuzz++
		} else {
			tests++
		}
		if _, declared := groups[name]; declared {
			delete(groups, name)
			continue
		}
		selected = append(selected, name)
	}
	if len(groups) > 0 || len(selected) == 0 {
		t.Fatalf("unmatched variant tests %v, %d other selections", groups, len(selected))
	}
	pattern := "^(" + strings.Join(selected, "|") + ")$"
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run="+pattern, "-test.timeout=20m")
	if result, log := studyTestResult(cmd, dir, selected...); result != "pass" {
		t.Fatalf("%s: %s", result, log)
	}
	t.Logf("%d tests and %d fuzz targets, %d passed here and %d assigned to TestStudyDeclared", tests, fuzz, len(selected), tests+fuzz-len(selected))
}

func studyDeclared(t *testing.T, names []string) map[string]bool {
	const dir = "internal/modeltest"
	pattern := "^(" + strings.Join(names, "|") + ")$"
	tmp := t.TempDir()
	reference := map[string]bool{}
	observed := recordStudySources(t, dir, pattern, names, reference)
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles(meta.TestGoFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[*token.File][]byte{}
	literals := literalImports{}
	pkg, err := loadOverlayFiles(meta, paths, nil, inputs, literals)
	if err != nil {
		t.Fatal(err)
	}
	type location struct {
		file string
		line int
	}
	sites := map[location][]*ssa.Function{}
	visitScenarios(pkg, func(fn *ssa.Function) {
		pos := pkg.Prog.Fset.Position(fn.Pos())
		key := location{filepath.Clean(pos.Filename), pos.Line}
		sites[key] = append(sites[key], fn)
	})
	imports := map[string]sourceVariant{}
	variants := map[string]sourceVariant{}
	roots := map[string]map[*ssa.Function]bool{}
	for _, call := range observed {
		// Backend selection is not part of the source registration.
		call.Config.Interpret = false
		src, err := sourceConfig(call.Config)
		if err != nil {
			t.Fatal(call.File, call.Line, err)
		}
		if filepath.Dir(call.File) != meta.Dir && filepath.Dir(call.File) != meta.ImportPath {
			imports[src.id] = src
			continue
		}
		matches := sites[location{filepath.Join(meta.Dir, filepath.Base(call.File)), call.Line}]
		if len(matches) == 0 {
			t.Fatalf("missing setup at %s:%d", call.File, call.Line)
		}
		// A variant can refer back to the ordinary registration.
		for _, v := range []sourceVariant{{}, src} {
			variants[v.id] = v
			if roots[v.id] == nil {
				roots[v.id] = map[*ssa.Function]bool{}
			}
			for _, fn := range matches {
				roots[v.id][fn] = true
			}
		}
	}
	t.Logf("%d calls, %d local setups, %d local source variants", len(observed), len(roots[""]), max(0, len(variants)-1))
	files := map[string]string{}
	if len(imports) > 0 {
		delete(imports, "")
		var sources sourceVariants
		for _, id := range slices.Sorted(maps.Keys(imports)) {
			sources = append(sources, imports[id])
		}
		t.Logf("%d imported source variants", len(sources))
		if err := literals.writeImports(pkg, meta, tmp, files, sources, map[string]bool{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(variants)) {
		var variant *variantBuild
		if id != "" {
			variant = loadVariant(meta, paths, variants[id], inputs)
		}
		if err := writeMachineRoots(pkg, meta, tmp, files, nil, variant, slices.Collect(maps.Keys(roots[id]))); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := guardedPackageBinary(t, b, meta, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run="+pattern)
	compiled := map[string]bool{}
	if outcome, log := studyTestPasses(cmd, dir, compiled, names...); outcome != "pass" {
		t.Fatalf("%s: %s", outcome, log)
	}
	if !maps.Equal(reference, compiled) {
		for name := range reference {
			if !compiled[name] {
				t.Errorf("compiled binary missed %s", name)
			}
		}
		for name := range compiled {
			if !reference[name] {
				t.Errorf("unexpected compiled test %s", name)
			}
		}
	}
	t.Logf("%d top-level tests, %d results with subtests in both binaries", len(names), len(compiled))
	return compiled
}

type studySource struct {
	Config ModelConfig
	File   string
	Line   int
}

// Instrument the reference binary only. Store the source configuration
// before the caller can mutate its maps, and before an overlay sets the
// internal Interpret flag. Never copy case inputs, outcomes or schedules.
func recordStudySources(t *testing.T, dir, pattern string, names []string, reference map[string]bool) []studySource {
	t.Helper()
	tmp := t.TempDir()
	path, err := filepath.Abs("model_compile.go")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var offset int
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "prepareMachine" {
			offset = fs.Position(fn.Body.Lbrace).Offset + 1
		}
	}
	if offset == 0 {
		t.Fatal("missing model preparation")
	}
	patched := filepath.Join(tmp, "compile.go")
	studyWrite(t, patched, slices.Insert(src, offset, []byte("\nrecordSource(cfg,scenario)\n")...))
	helper := filepath.Join(tmp, "record.go")
	records := t.TempDir()
	studyWrite(t, helper, []byte(fmt.Sprintf(`package schedtest
import ("encoding/json";"os";"reflect";"runtime";"path/filepath")
func recordSource(cfg ModelConfig, setup any) {
    fn:=runtime.FuncForPC(reflect.ValueOf(setup).Pointer())
    if len(cfg.Overlay)>0 {
        source,err:=sourceConfig(cfg)
        if err!=nil{panic(err)}
        cfg.Overlay=source.config.Overlay
    }
    file,line:=fn.FileLine(fn.Entry())
    f,err:=os.CreateTemp(%q,"site")
    if err!=nil{panic(err)}
    defer f.Close()
    if err:=json.NewEncoder(f).Encode(struct{ Config ModelConfig; File string; Line int }{cfg,filepath.Clean(file),line});err!=nil{panic(err)}
}
`, records)))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{path: patched, filepath.Join(filepath.Dir(path), "zz_study_record.go"): helper}})
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(tmp, "overlay.json")
	studyWrite(t, index, overlay)
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-overlay="+index, "-run", pattern, ".")
	if outcome, log := studyTestPasses(cmd, dir, reference, names...); outcome != "pass" {
		t.Fatalf("%s: %s", outcome, log)
	}
	files, err := os.ReadDir(records)
	if err != nil {
		t.Fatal(err)
	}
	calls := make([]studySource, len(files))
	for i, f := range files {
		data, err := os.ReadFile(filepath.Join(records, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &calls[i]); err != nil {
			t.Fatal(err)
		}
	}
	return calls
}
