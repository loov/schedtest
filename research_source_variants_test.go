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

// TestStudyDeclaredPackage runs the same tests twice. The reference
// binary supplies the declarations that RunTestWithVariants normally
// gets from the caller. The second binary has only the observed sites
// and variants and traps every call to the old runners.
func TestStudyDeclaredPackage(t *testing.T) {
	names := strings.Fields(`
 TestReplacement TestReplacementReceiver TestNativeReplacementMismatch
 TestReplayNativePanicOrigin TestReplayNativeRunsOnce TestReplayNativeRefusesInterpretedConditions
 TestNativeCaseConfig TestNativeCasePanic TestNativeNamedPanic TestNativeErrorPanic
 TestNativeAggregatePanic TestNativeLocalPanic TestNativeBuiltinErrorPanic TestNativeRuntimePanic
 TestNativeWrappedPanic TestNativeSentinelPanic TestNativePrivateSentinel TestNativePanicIdentity
 TestNativeGenericIdentifier TestNativeJoinedIdentity TestNativeModelStop TestNativeShadowedPanic
 TestReplaceInvoke TestReplaceInvokeOnce TestReplaceErrno TestReplaceErrnoIs TestReplaceGlobalFunction
 TestFormatReplacedErrno TestFormatJoinedErrno TestGlobalReplaced TestGenericPoolFactory
 TestSentinelTypes TestSentinelNames TestReplacedOperation
 `)
	studyDeclared(t, names)
}

// The reference tests for shifted declarations require rejection even
// when a named setup moves intact. TestMoved exercises the compiled
// binding contract for that case separately.
func TestStudyDeclaredOverlays(t *testing.T) {
	studyDeclared(t, strings.Fields(`
 TestModelMisuseMutation TestCaseOverlayLayout TestHistoryOverlayLayout
 TestEnsuresGuardedElsewhere TestEnsuresPlainRead TestContractWithoutEffect TestSnapshotStates
 TestContractLoadErrors TestAssertLoadErrors TestOldLoadErrors TestEnsuresGuardedField
 TestDirectiveNames TestDirectiveText TestInvariantReceiver TestContractLineDirective
 TestEnsuresGuardedForms TestAssertUnreachable TestSentinelFailureText TestErrnoIs
 TestSentinelPanicText TestGlobalSentinel TestImportedMethod TestTypeInvariantLoadErrors
 TestAliasReceiver TestOverlayNotLoaded TestOverlaySourceLine TestLockerLoads
 TestLockOrderLoadErrors TestLockOrderClasses TestConflictingMethodDirectives
 `))
}

// The ordinary test binary forces the interpreter for these cases.
// The compiled build changes only the test's choice of backend.
func TestStudyDeclaredReference(t *testing.T) {
	studyDeclared(t, strings.Fields(`
 TestArrayRanges TestConstantText TestConstantReal TestIntegralConstants
 TestIntegralLaneCounter TestNarrowConstant TestRoundedConstant TestTruncatedConstant
 TestReusedSlotHistory TestReusedSlotAcquirer TestIODiscard TestNativeBoundsPanic
 TestNativeFaultIdentity TestNativeCancellationPanic TestNativeCheckPanic
 TestNativeSpecPanicValue TestNativeSpecPanicGraph TestNativeLinearCompletion
 TestNativeLinearProgress TestNativeShorterPanic FuzzInterpreterValues
 `))
}

func studyDeclared(t *testing.T, names []string) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest variants")
	}
	const dir = "internal/modeltest"
	pattern := "^(" + strings.Join(names, "|") + ")$"
	tmp := t.TempDir()
	observed := recordStudySources(t, dir, pattern, names)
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
	pkg, err := loadOverlayFiles(meta, paths, nil, inputs)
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
		key := location{filepath.Base(pos.Filename), pos.Line}
		sites[key] = append(sites[key], fn)
	})
	variants := map[string]sourceVariant{}
	roots := map[string]map[*ssa.Function]bool{}
	for _, call := range observed {
		// Backend selection is not part of the source registration.
		call.Config.Interpret = false
		src, err := sourceConfig(call.Config)
		if err != nil {
			t.Fatal(call.File, call.Line, err)
		}
		matches := sites[location{call.File, call.Line}]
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
	t.Logf("%d calls, %d setups, %d source variants", len(observed), len(roots[""]), len(variants)-1)
	files := map[string]string{}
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
	if outcome, log := studyTestResult(cmd, dir, names...); outcome != "pass" {
		t.Fatalf("%s: %s", outcome, log)
	}
	t.Logf("%d tests passed in both binaries", len(names))
}

type studySource struct {
	Config ModelConfig
	File   string
	Line   int
}

// Instrument the reference binary only. Store the source configuration
// before the caller can mutate its maps, and before an overlay sets the
// internal Interpret flag. Never copy case inputs, outcomes or schedules.
func recordStudySources(t *testing.T, dir, pattern string, names []string) []studySource {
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
    if err:=json.NewEncoder(f).Encode(struct{ Config ModelConfig; File string; Line int }{cfg,filepath.Base(file),line});err!=nil{panic(err)}
}
`, records)))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{path: patched, filepath.Join(filepath.Dir(path), "zz_study_record.go"): helper}})
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(tmp, "overlay.json")
	studyWrite(t, index, overlay)
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-overlay="+index, "-run", pattern, ".")
	if outcome, log := studyTestResult(cmd, dir, names...); outcome != "pass" {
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
