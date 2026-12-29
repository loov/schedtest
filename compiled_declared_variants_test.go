package schedtest

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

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
	if result, log := collectTestPasses(cmd, "internal/modeltest", passed, names...); result != "pass" {
		t.Fatalf("%s: %s", result, log)
	}
	return passed
}
