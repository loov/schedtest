package schedtest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// Compare a model-only source variant with a whole-package Go overlay.
// The first keeps the test callback and the default setup unchanged.
func TestCompiledSourceVariants(t *testing.T) {

	t.Run("model", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, variantsDir, "TestVariants", "TestEditedMachineLifetime", "TestMutation", "TestVariantHandles", "TestVariantHandleHelper", "TestUnusedVariantCallback", "TestReplacements", "TestReadOnlyReplacements", "TestOrdinary", "TestMoved", "TestEditedLiteral", "TestMethods", "TestControls", "TestWords", "TestSentinels")
	})
	t.Run("layout", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, variantsDir, "TestLayout", "TestNestedLayout")
	})
	t.Run("package", func(t *testing.T) {
		pkg, err := filepath.Abs(variantsDir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "count.go")
		writeTestFile(t, path, []byte("package variants\nimport \"strconv\"\nfunc count() int {return strconv.IntSize/32+3}\n"))
		setTestOverlay(t, map[string]string{filepath.Join(pkg, "count.go"): path, filepath.Join(pkg, "suite_test.go"): filepath.Join(pkg, "suite.txt")})
		runGoTests(t, variantsDir, "TestChangedPackage")
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-json", "-run", "^TestChangedConfig$", ".")
		result, log := collectTestResult(cmd, variantsDir, "TestChangedConfig")
		if result != "mismatch" || !strings.Contains(log, "declared source variants changed") || strings.Contains(log, "callback ran with changed declarations") {
			t.Fatalf("%s\n%s", result, log)
		}
	})
}

// An unused sentinel declaration can otherwise duplicate all the code
// in a package. Exercise the builder as well as running the child, where
// two independently emitted machines could have the same behavior.
func TestUnusedSentinelVariant(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	cfg := ModelConfig{Sentinels: []string{"io/fs.ErrNotExist", "os.ErrNotExist", "variants.firstError", "variants.aliasError", "variants.emptyError", "variants.secondError"}}
	// Empty lists and maps describe the same variant as nil. Their
	// presence must not make us emit a second copy of the machine.
	cfg.Replace = map[string]string{}
	cfg.Pools = map[string]string{}
	cfg.Yield = []string{}
	source, err := sourceConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := gosource.List(variantsDir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles(meta.TestGoFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	v := loadVariant(pkg, meta, paths, source, nil)
	for _, tc := range []struct {
		name  string
		reuse bool
	}{
		{"setup", true}, {"withInput", true}, {"identities", false},
	} {
		r := setupRequest{host: pkg.Func(tc.name), variant: v, specialize: true}
		layout, err := r.layout(frameShapes{})
		src, reuse := layout.fixed, layout.unchanged
		if err != nil || reuse != tc.reuse || (len(src) == 0) != tc.reuse {
			t.Fatal(tc.name, len(src), reuse, err)
		}
	}
}

// A later configuration and the ordinary machine must still see the
// host's original targets after specializing a source variant.
func TestVariantPackageReuse(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	fn := pkg.Func("setup")
	before, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{"three", "four", "three"} {
		src, err := sourceConfig(ModelConfig{Replace: map[string]string{"variants.count": replacement}})
		if err != nil {
			t.Fatal(err)
		}
		v := loadVariant(pkg, gosource.Package{}, nil, src, nil)
		if v.pkg != pkg || v.sites != nil {
			t.Fatal("reloaded or reindexed unedited package")
		}
		r := setupRequest{host: fn, variant: v, specialize: true}
		if layout, err := r.layout(frameShapes{}); err != nil || len(layout.fixed) == 0 {
			t.Fatalf("specializing %s returned %d bytes, %v", replacement, len(layout.fixed), err)
		}
		after, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("replacement %s changed host", replacement)
		}
	}
}

// Two emitters can use different replacements in the same SSA graph.
// Compare them against their serial output. The race detector also sees
// temporary changes that an emitter restores before returning.
func TestVariantConcurrentEmission(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	fn := pkg.Func("setup")
	var emitters []func()
	for _, name := range []string{"three", "four"} {
		source, err := sourceConfig(ModelConfig{Replace: map[string]string{"variants.count": name}})
		if err != nil {
			t.Fatal(err)
		}
		v := loadVariant(pkg, gosource.Package{}, nil, source, nil)
		a, err := analyze(fn, v.config)
		if err != nil {
			t.Fatal(err)
		}
		want, err := v.emitFixed(fn, a)
		if err != nil {
			t.Fatal(err)
		}
		emitters = append(emitters, func() {
			for range 4 {
				got, err := v.emitFixed(fn, a)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("replacement %s changed during emission: %v", name, err)
					return
				}
			}
		})
	}
	var wg sync.WaitGroup
	for _, emit := range emitters {
		wg.Go(emit)
		wg.Go(emit)
	}
	wg.Wait()
}

// A managed fallback could hide a lost specialization in the integration test.
func TestFixedVariantReplacements(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	redirect := map[string]string{"variants.bind": "register", "variants.count": "three", "variants.number.size": "actual"}
	for _, tc := range []struct {
		name    string
		shared  bool
		replace map[string]string
	}{
		{"redirected", false, redirect},
		{"redirected", true, redirect},
		{"methods", false, map[string]string{"variants.reader.Read": "shifted", "variants.shifted": "shiftedAgain"}},
		{"rescued", false, map[string]string{"variants.unsupported": "three"}},
	} {
		cfg := ModelConfig{SharedMemory: tc.shared, Replace: tc.replace}
		v := loadVariant(pkg, gosource.Package{}, nil, sourceVariant{config: cfg}, nil)
		fn := pkg.Func(tc.name)
		r := setupRequest{host: fn, variant: v, specialize: true}
		layout, err := r.layout(frameShapes{})
		if err != nil || len(layout.fixed) == 0 {
			t.Errorf("%s shared=%t: got %d bytes of fixed code, %v", tc.name, tc.shared, len(layout.fixed), err)
		}
	}
}

// Only tests needing source variants or an explicit backend choice
// belong here. The full audit runs everything else in the ordinary
// compiled package, including new tests and fuzz seeds.
var declaredStudies = []struct{ name, tests string }{
	{"package", `
 TestReplacement TestReplacementReceiver TestNativeReplacementMismatch
 TestReplayNativePanicOrigin TestReplayNativeRunsOnce TestReplayNativeRejectsCoverAndLeadsTo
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
 TestNativeLinearProgress TestNativeShorterPanic FuzzModelValues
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

// Use the same declarations as go test. Running all groups in one child
// also checks for interference between variants of the same setup.
func TestCompiledDeclared(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest variants")
	}
	var names []string
	for _, group := range declaredStudies {
		names = append(names, strings.Fields(group.tests)...)
	}
	runDeclaredVariants(t, names)
}

// Discover the remainder in the executable that will run it. Require
// every selection to start and pass, including each declared group in
// the inventory. The corpus drivers build their own binaries.
func runRemainingTests(t *testing.T, dir, bin string) {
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
	if result, log := collectTestResult(cmd, dir, selected...); result != "pass" {
		t.Fatalf("%s: %s", result, log)
	}
	t.Logf("%d tests and %d fuzz targets, %d passed here and %d assigned to TestCompiledDeclared", tests, fuzz, len(selected), tests+fuzz-len(selected))
}

func runDeclaredVariants(t *testing.T, names []string) map[string]bool {
	t.Helper()
	pattern := "^(" + strings.Join(names, "|") + ")$"
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=30m", "-run", pattern, ".")
	passed := map[string]bool{}
	if result, log := collectTestPasses(cmd, modelDir, passed, names...); result != "pass" {
		t.Fatalf("%s: %s", result, log)
	}
	return passed
}

func TestFixedLeafReplacement(t *testing.T) {
	const dir = "internal/ssac/testdata/leafdepth"
	pkg := loadTestPackage(t, dir)
	cfg := ModelConfig{Replace: map[string]string{"leafdepth.original": "selected"}}
	v := loadVariant(pkg, gosource.Package{}, nil, sourceVariant{config: cfg}, nil)
	for _, name := range []string{"shallow", "deep"} {
		for _, variant := range []*variantBuild{nil, v} {
			r := setupRequest{host: pkg.Func(name), variant: variant, specialize: true}
			layout, err := r.layout(frameShapes{})
			if err != nil || len(layout.fixed) == 0 {
				t.Errorf("%s replaced=%t: missing fixed specialization: %v", name, variant != nil, err)
			}
		}
	}
	runGoTests(t, dir, "TestDepth")
}
