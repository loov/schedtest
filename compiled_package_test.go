package schedtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// TestCompiledFixedPackage builds every discovered setup together, then
// runs unmodified tests against their declared configurations. A build per
// setup cannot catch a name collision or a misdirected registration.
func TestCompiledFixedPackage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest package overlay")
	}
	const dir = "internal/modeltest"
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles(meta.TestGoFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	inputs := make(overlayInputs)
	pkg, err := loadOverlayFiles(meta, paths, nil, inputs, nil)
	if err != nil {
		t.Fatal(err)
	}
	var results testInventory
	t.Cleanup(func() { results.report(t, "package") })
	tmp := t.TempDir()
	files := map[string]string{}
	link, err := newTestLinker(meta, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	c := link.compiler(pkg)
	if err := c.compile(link.meta, pkg, nil, nil, setupRoots(pkg)); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d factory files", len(files))
	for _, cfg := range []ModelConfig{
		{Yield: []string{"modeltest.retryDelay"}},
		{Sentinels: []string{
			"os.ErrNotExist", "io/fs.ErrNotExist", "os.ErrExist", "io/fs.ErrExist",
			"os.ErrClosed", "io/fs.ErrClosed", "os.ErrPermission", "io/fs.ErrPermission",
			"os.ErrInvalid", "io/fs.ErrInvalid",
		}},
	} {
		source, err := sourceConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.compile(link.meta, pkg, nil, loadVariant(pkg, meta, paths, source, nil), setupRoots(pkg)); err != nil {
			t.Fatal(err)
		}
	}
	// Register the four anonymous setups of TestImportedSentinel under
	// its own edit. Keep the unmodified host test and its config check.
	path := filepath.Join(meta.Dir, "global_content_test.go")
	data, err := b.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, `
func changeError[T any](p *T, x T) { *p = x }
func TestReplaceEOF(t *testing.T) { io.EOF = errors.New("changed") }
func TestReplaceDiscard(t *testing.T) { changeError(&io.Discard, nil) }
func init() { changeError(&io.ErrClosedPipe, io.ErrUnexpectedEOF) }
`...)
	source, err := sourceConfig(ModelConfig{Overlay: map[string][]byte{filepath.Base(path): data}})
	if err != nil {
		t.Fatal(err)
	}
	owner := pkg.Func("TestImportedSentinel")
	if owner == nil || len(owner.AnonFuncs) != 4 {
		t.Fatal("expected four imported sentinel setups")
	}
	variant := loadVariant(pkg, meta, paths, source, inputs)
	if err := c.compile(link.meta, pkg, nil, variant, slices.Clone(owner.AnonFuncs)); err != nil {
		t.Fatal(err)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if err := c.finishBlocks(); err != nil {
		t.Fatal(err)
	}
	bin, err := buildOverlayTest(t, b, meta, tmp, files)
	if err != nil {
		results = append(results, inventoryResult{Package: meta.ImportPath, Config: "default", Fixture: "package-build", Outcome: "build-failure", Diagnostic: err.Error()})
		t.Fatal(err)
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes", info.Size())
	// Keep an opt-in copy for running unselected tests against the exact
	// same registrations. Link only to a new name and leave existing
	// results alone. A path under the Go test temp directory works.
	if saved := os.Getenv("SCHEDTEST_STUDY_PACKAGE_BINARY"); saved != "" {
		if err := os.Link(bin, saved); err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "all" {
		t.Run("remainder", func(t *testing.T) { runRemainingTests(t, dir, bin) })
	}
	run := checkSelections(t, dir, bin, pkg, &results)
	forEachComparison(run)
	run("format-names", "TestFormatNames", "default,Mode=ModelReference|ModelCompare", "", "pass")
	run("format-verb", "TestGoBehavior/fmt_names_a_named_type_in_a_verb_error", "default", "", "pass")
	run("format-extra", "TestGoBehavior/fmt_names_a_named_type_without_a_verb", "default", "", "pass")
	run("group-entry", "TestGroupEntryLabels", "default,SharedMemory,Mode=ModelReference|ModelCompare", "", "pass")
	run("group-reductions", "TestInferredReductions", "Symmetry,Verify", "", "pass")
	run("group-allocation", "TestPartialAllocationOrder", "Reduction=PartialOrder,Verify", "", "pass")
	run("group-slots", "TestIndependentSlots", "Reduction=DPOR,Verify", "", "pass")
	run("group-storage", "TestSymmetryStorage", "Symmetry,Storage,MaxBytes", "", "pass")
	run("lane-kept", "TestLaneKept", "Symmetry", "", "pass")
	run("lane-inference", "TestInferLanes", "Symmetry,Verify", "", "pass")
	run("lane-entry", "TestIndependentEntry", "Symmetry,Reduction=PartialOrder", "", "pass")
	run("lane-dependency", "TestEntryDependency", "Symmetry,Reduction=PartialOrder", "", "expected-violation")
	run("lane-conflict", "TestLaneReadConflict", "Symmetry,Reduction=PartialOrder", "", "expected-violation")
	run("lock-history", "TestWaitGraph", "default", "", "expected-violation")
	run("cond-history", "TestConditionWaitGraph", "default", "", "expected-violation")
	run("wake-history", "TestWakeHistory", "Graph", "", "expected-violation")
	run("wake-channel", "TestChannelAfterCondHistory", "Schedule", "", "expected-violation")
	run("atomic-projection", "TestNativeProjection", "ReplayNative", "", "expected-violation")
	run("select-projection", "TestNativeImplicitChoice", "ReplayNative", "", "expected-rejection")
	run("setup-forms", "TestSetupForms", "default", "", "expected-rejection")
	run("generic-helpers", "TestGenericHelpers", "default", "", "pass")
	run("generic-enclosing", "TestGenericEnclosing", "default", "", "expected-rejection")
	run("inline-capture", "TestInline", "default", "", "expected-rejection")
	run("test-alias", "TestCapturedTestingAlias", "default", "", "expected-rejection")
	run("operand-order", "TestOperandOrderCondition", "default", "", "model-limit")
	run("child", "TestGo", "Goroutines=1,Mode=ModelOptimized|ModelCompare", "", "pass")
	run("child-limit", "TestGoLimit", "Goroutines=1", "", "model-limit")
	run("child-range", "TestGoroutinesRange", "Goroutines out of range", "", "expected-rejection")
	run("child-setup", "TestSetupChildLimit", "Goroutines set by table", "", "model-limit")
	run("child-reuse", "TestSetupChildReturnsSlot", "Goroutines=1", "", "pass")
	run("budgets", "TestModelBudgets", "MaxCallDepth,MaxInstructions,MaxHeapWords", "", "model-limit")
	run("context-collection", "TestCollectUnusedContexts", "MaxHeapWords=1024", "", "pass")
	run("history", "TestRecordedCalls", "default,Verify,Reduction=DPOR", "", "pass")
	run("history-compare", "TestCompareHistory", "Mode=ModelCompare", "", "pass")
	run("history-native-panic", "TestReplayNativeStepPanic", "default,ReplayNative", "", "expected-violation")
	run("history-private", "TestHistoryRejectsPrivateFields", "default", "", "expected-rejection")
	run("history-zero-array", "TestHistoryZeroArray", "default", "", "pass")
	run("history-assignment", "TestHistoryZeroAssignment", "default", "", "pass")
	run("history-symmetry", "TestLinearSymmetry", "default,Symmetry", "", "expected-violation")
	run("case-sync", "TestCaseSyncFields", "default", "N=5", "pass")
	run("case-in-use", "TestCaseSyncFieldsInUse", "default", "Count=1", "expected-rejection")
	run("case-generic", "TestCaseGenericIdentifier", "default", "1", "pass")
	run("map", "TestMap", "Mode=ModelCompare", "delete during range", "pass")
	run("map-keys", "TestRangeKeys", "Mode=ModelCompare", "delete, clear, reinsert", "pass")
	run("map-blank-key", "TestRangeBlankKey", "Mode=ModelCompare", "generic range", "pass")
	run("synchronization", "TestSynchronization", "default", "", "pass")
	run("lane-peer", "TestLaneOther", "default,Symmetry,Workers=1,2", "pointer,index", "pass")
	run("loop-local", "TestLoopLocal", "default,MaxSteps=200", "", "pass")
	run("loop-limit", "TestFastLoopLimit", "default", "", "model-limit")
	run("script-invalid-predicate", "TestScriptRejectsInvalidPredicates", "default", "", "expected-rejection")
	run("eventually-read-only", "TestEventuallyReadOnly", "default", "", "expected-rejection")
	run("eventually-notify", "TestEventuallyRejectsNotification", "default", "", "expected-rejection")
	run("select-variants", "TestSelectVariants", "default", "variants=0,1", "expected-violation")
	run("deferred-close", "TestDeferredClose", "default", "", "pass")
	run("recover", "TestRecover", "default", "", "pass")
	run("recover-value", "TestRecoverValue", "default", "", "pass")
	run("recover-repanic", "TestRecoverRepanic", "default", "", "pass")
	run("recover-nested", "TestRecoverNested", "default", "", "expected-violation")
	run("recover-zero", "TestGoBehavior/recover_panic_of_a_zero_value", "default", "", "pass")
	run("recover-nil", "TestGoBehavior/recover_panic_of_a_nil_error", "default", "", "pass")
	run("legacy-panic-nil", "TestLegacyPanicNil", "default,ReplayNative", "panicnil=0,1,0", "expected-violation")
	run("unrecovered-nil", "TestGoBehavior/unrecovered_nil_panic", "default", "", "expected-violation")
	run("recover-after-park", "TestRecoverAfterPark", "default", "", "pass")
	run("unrecovered-runtime-error", "TestUnrecoveredRuntimeError", "default", "", "expected-violation")
	run("nonblocking-select", "TestNonblockingSelect", "default", "", "pass")
	run("select-park", "TestSelectCannotPark", "default", "", "pass")
	run("buffered-handoff", "TestBufferedHandoff", "default", "empty,full", "pass")
	run("channel-wait", "TestChannelWaitHistory", "default,Schedule=0,0,1,2,2", "capacity=1,2", "expected-violation")
	run("channel-history", "TestChannelHistory", "default", "value=42", "expected-violation")
	run("eventually", "TestEventually", "default", "target=0..3", "expected-violation")
	run("mutable-global", "TestMutableGlobalRace", "default", "", "expected-violation")
	run("script-predicates", "TestScriptPredicates", "default", "", "pass")
	run("script-generated", "TestScriptGeneratedPredicate", "default", "initial=true,false", "expected-violation")
	run("loop-fields", "TestLoopFieldChanges", "default", "", "expected-violation")
	run("script-initial", "TestScriptInitialPredicate", "default", "", "expected-violation")
	run("ambiguous-names", "TestAmbiguousNames", "default", "", "expected-rejection")
	run("unsupported-instruction", "TestUnsupported", "default", "", "expected-rejection")
	run("case-limits", "TestCases/model", "default", "Limit=2,3,1 n=2", "expected-violation")
	run("setup-aliases", "TestSetupAliases", "default", "Value=1", "expected-violation")
	run("atomic", "TestAtomic", "default,Verify,Reduction=DPOR", "", "pass")
	run("wrapped-resume", "TestWrappedResume", "default,Reduction=PartialOrder", "", "pass")
	run("entry", "TestEntry", "default,Reduction=Entry,Verify=true|false", "", "pass")
	run("entry-conflict", "TestEntryConflict", "default,Reduction=Entry,Storage", "", "expected-violation")
	run("entry-clock", "TestEntryClock", "default,Reduction=Entry,Verify=true", "", "expected-violation")
	run("time-zero", "TestGoBehavior/zero_Time_is_long_ago", "default", "", "pass")
	run("longest-timer", "TestGoBehavior/longest_timer", "default", "", "pass")
	run("time-arithmetic", "TestTimeArithmetic", "default", "", "pass")
	run("time-end", "TestLastClock", "default", "", "pass")
	run("time-conversion", "TestModeledConversion", "default", "alias and unsupported conversions", "pass")
	run("time-near-zero", "TestGoBehavior/time_near_the_zero_Time", "default", "", "pass")
	run("time-around-now", "TestGoBehavior/time_arithmetic_around_now", "default", "", "pass")
	run("time-limit", "TestGoBehavior/time_too_far_from_the_zero_Time", "default", "", "model-limit")
	run("concurrent-explore", "TestConcurrentExplore", "default,Reduction=None|PartialOrder|DynamicOrder|DPOR|Entry", "", "pass")
	run("replay", "TestReplay", "default", "", "expected-violation")
	run("native-invariant", "TestReplayNativeInvariant", "default,ReplayNative", "", "expected-violation")
	run("native-script", "TestScriptNativeFailure", "default,ReplayNative", "writer", "expected-violation")
	run("native-case-invariant", "TestNativeCaseInvariant", "default,ReplayNative", "N=1", "expected-violation")
	run("native-case-copy", "TestNativeCaseCopy", "default,ReplayNative", "x=1,2", "expected-violation")
	run("native-panic-text", "TestReplayNativePanicText", "default,ReplayNative", "string", "expected-violation")
	run("native-panic-alias", "TestNativeAliasPanic", "default,ReplayNative", "aliasCode(1)", "expected-violation")
	run("native-stutter", "TestReplayNativeStutter", "default,Stutter,ReplayNative", "fair=1", "expected-rejection")
	run("live-registers", "TestLiveRegisters", "default", "variants=0,1", "pass")
	run("narrow-integers", "TestNarrowIntegers", "default", "", "pass")
	run("alias-method", "TestAliasMethod", "default", "", "pass")
	run("method-scenario", "TestMethodScenario", "default", "", "pass")
	run("ambiguous-scenarios", "TestAmbiguousScenarios", "default", "", "expected-rejection")
	run("unused-callback", "TestUnusedCallback", "default", "disabled,enabled", "expected-rejection")
	run("zero-global", "TestZeroGlobal", "default", "", "pass")
	run("global-printed", "TestGlobalPrinted", "default", "", "expected-rejection")
	run("global-library-call", "TestGlobalBoxedLibraryCall", "default", "", "expected-rejection")
	run("script-builtin", "TestScriptBuiltinEntry", "default", "go builtin", "pass")
	run("unnamed", "TestUnnamed", "default", "", "pass")
	run("plain-actors", "TestPlainActors", "default,Verify", "", "pass")
	run("announced-writer", "TestAnnouncedWriter", "default", "", "pass")
	run("uncontended-write-lock", "TestUncontendedWriteLock", "default", "", "pass")
	run("signal-in-setup", "TestSignalInSetup/model", "default", "", "pass")
	run("parked-reader", "TestParkedReader", "default,Verify,Reduction=PartialOrder|DynamicOrder|DPOR", "RLock,RLocker,TryRLock,Lock", "pass")
	run("signal-and-broadcast", "TestSignalAndBroadcast", "default", "", "pass")
	run("waiter-sets", "TestWaiterSets", "default,Verify,Reduction=DPOR|PartialOrder", "", "pass")
	run("wait-reason", "TestWaitReason", "default", "counter=2", "expected-violation")
	run("lane-mutex", "TestLaneMutexKey", "default,Symmetry,Verify", "workers=3", "pass")
	run("lane-walk", "TestLaneWalkMatchesPersistentStates", "default,Symmetry,Graph=false|true", "workers=2", "pass")
	run("cached-walk", "TestCachedWalk", "default,Symmetry,Graph=false|true,Workers=1|4", "workers=4", "pass")
	run("invariant-dependencies", "TestInvariantDependencies", "default,Reduction=PartialOrder|DPOR|DynamicOrder", "", "expected-violation")
	run("sleep-after-probe", "TestSleepAfterProbe", "default,Schedule=1,2,0|Verify,Reduction=PartialOrder", "", "expected-violation")
	run("minimize-fault", "TestMinimizeFault", "default", "", "expected-violation")
	run("checkpoint-process", "TestCheckpointAcrossProcesses", "default,Checkpoint,MaxRuns=1", "", "expected-rejection")
	run("checkpoint-recompiled", "TestCheckpointRecompiled", "default,Checkpoint,MaxRuns=1", "", "expected-rejection")
	// Select one original table row per invocation. A missing row
	// must fail even when the parent test and its other rows pass.
	for _, seed := range []int64{7, 43, -1} {
		for _, coverage := range []bool{false, true} {
			input := fmt.Sprintf("seed=%d", seed)
			name := fmt.Sprintf("TestSeededCheckpoint/%s/coverage=%t", input, coverage)
			config := fmt.Sprintf("default,Exhaustive,Coverage=%t,Checkpoint,MaxRuns=1", coverage)
			run("seeded-checkpoint", name, config, input, "expected-violation")
		}
	}
	for _, row := range []string{"value_first", "address_first"} {
		run("global-address", "TestGlobalAddressOrder/"+row, "default", row, "pass")
	}
	for _, row := range []string{"Lock", "TryLock", "Unlock"} {
		run("writer-windows", "TestWriterMutexWindows/"+row, "default,Exhaustive|Verify", row, "pass")
	}
	for _, row := range []string{"missing_signal", "early_publication", "early_reuse", "missing_CAS_retry", "stale_read_cursor"} {
		run("mutation", "TestMutations/"+row, "default", row+" mutated=false,true", "expected-violation")
	}
	for _, row := range []string{"channel", "select", "map", "writer", "wait", "once"} {
		run("dependencies", "TestDependencies/"+row, "default,Verify,Reduction=DPOR|PartialOrder", row, "pass")
	}
	for _, row := range []string{
		"fused_send", "fused_writer", "fused_close", "fused_deferred_close",
		"fused_unlock", "fused_deferred_unlock", "fused_read_unlock", "fused_write_unlock",
		"queued_writers", "try_behind_writer",
	} {
		run("semantics", "TestSemantics/"+row, "default,Exhaustive", row, "pass")
	}
}

// Check the public package boundary against the same inventory as the
// direct build. Select top-level tests once and check each subtest by name.
func TestCompiledModelConfigurations(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to check the modeltest configurations")
	}
	pkg := loadTestPackage(t, "internal/modeltest")
	var results testInventory
	var names []string
	forEachComparison(func(id, name, config, input, outcome string) {
		decl, sub, _ := strings.Cut(name, "/")
		fn := pkg.Func(decl)
		if fn == nil {
			t.Fatalf("missing test %s", decl)
		}
		r := inventorySite(fn)
		r.Config, r.Subtest, r.Fixture, r.Input, r.Outcome = config, sub, id, input, outcome
		results = append(results, r)
		names = append(names, decl)
	})
	slices.Sort(names)
	passed := runDeclaredVariants(t, slices.Compact(names))
	t.Cleanup(func() { results.report(t, "configurations") })
	for i, r := range results {
		name := r.Declaration
		if r.Subtest != "" {
			name += "/" + r.Subtest
		}
		if !passed[name] {
			results[i].Outcome = "missing"
			t.Errorf("%s did not pass", name)
		}
	}
}

// Use identical inventory keys for the direct build and go test.
func forEachComparison(run func(id, name, config, input, outcome string)) {
	run("yield", "TestYield", "default,Yield=retryDelay", "4,3 steps", "pass")
	run("imported-sentinel", "TestImportedSentinel", "Overlay", "three mutable, one fixed", "pass")
	run("sentinel", "TestFSSentinelAliases", "Sentinels", "os and io/fs", "pass")
	run("word-width", "TestGoBehavior/platform_integers_wrap", "default", "", "pass")
	run("script-entry", "TestScriptEntryLabel/default", "default", "fast", "pass")
	run("script-entry", "TestScriptEntryLabel/reference", "Mode=ModelReference", "fast", "pass")
	run("script-entry", "TestScriptEntryLabel/compare", "Mode=ModelCompare", "fast", "pass")
	run("lost-update", "TestSharedMemory/default", "default", "workers=2", "pass")
	run("lost-update", "TestSharedMemory/shared", "SharedMemory", "workers=2", "expected-violation")
	run("lost-update", "TestSharedMemory/shared-reference", "SharedMemory,Mode=ModelReference", "workers=2", "expected-violation")
	run("protected-memory", "TestProtectedMemory", "SharedMemory,Mode=ModelCompare", "workers=2", "pass")
	const reductions = "Reduction=PartialOrder|DynamicOrder|DPOR,Auto"
	const litmus = "default,SharedMemory," + reductions
	run("litmus-atomic-close", "TestLitmus/load_then_close", litmus, "atomic", "expected-violation")
	run("litmus-cas-close", "TestLitmus/failed_CAS_then_close", litmus, "atomic", "expected-violation")
	run("litmus-length-close", "TestLitmus/len_then_close", litmus, "buffered", "expected-violation")
	run("litmus-default-close", "TestLitmus/default_then_close", litmus, "nonblocking", "expected-violation")
	run("litmus-plain-close", "TestLitmus/plain_load_then_close", "SharedMemory,"+reductions, "plain", "expected-violation")
	run("litmus-writer-waiters", "TestLitmus/two_waiters_on_an_RWMutex", litmus, "two waiters", "pass")
	run("litmus-reader-waiters", "TestLitmus/two_waiters_on_an_RLocker", litmus, "two waiters", "pass")
	run("litmus-lost-broadcast", "TestLitmus/lost_broadcast", litmus, "Mutex", "expected-violation")
	run("litmus-lost-signal", "TestLitmus/lost_signal", litmus, "Mutex", "expected-violation")
	run("litmus-lost-writer", "TestLitmus/lost_wakeup_on_an_RWMutex", litmus, "RWMutex", "expected-violation")
	run("litmus-broadcast-close", "TestLitmus/broadcast_before_close", litmus, "Mutex", "expected-violation")
	run("litmus-load-unlock", "TestLitmus/load_then_Unlock", litmus, "TryLock", "expected-violation")
	run("litmus-store-wait", "TestLitmus/store_before_Wait", litmus, "TryLock", "expected-violation")
	run("litmus-unlock-broadcast", "TestLitmus/Unlock_before_Broadcast", litmus, "Mutex", "expected-violation")
}

func checkSelections(t *testing.T, dir, bin string, pkg *ssa.Package, results *testInventory) func(id, name, config, input, outcome string) {
	// Each original test checks its own result, including expected
	// failures. A failing test process is always a mismatch.
	return func(id, name, config, input, outcome string) {
		decl, subtest, _ := strings.Cut(name, "/")
		r := inventoryResult{Package: pkg.Pkg.Path(), Declaration: decl}
		fn := pkg.Func(decl)
		if fn != nil {
			r = inventorySite(fn)
		}
		r.Config, r.Subtest = config, subtest
		r.Fixture, r.Input, r.Outcome = id, input, "skip"
		t.Run(name, func(t *testing.T) {
			if fn == nil {
				r.Outcome, r.Diagnostic = "missing", "missing model test"
				t.Fatal("missing model test")
			}
			r.Outcome, r.Diagnostic = runSelection(t, dir, bin, name)
			if r.Outcome == "pass" {
				r.Diagnostic = ""
			}
			if r.Outcome != "pass" {
				t.Fatalf("%s: %s", r.Outcome, r.Diagnostic)
			}
			r.Outcome = outcome
		})
		*results = append(*results, r)
	}
}

func buildOverlayTest(t *testing.T, b gosource.Build, meta gosource.Package, tmp string, files map[string]string) (string, error) {
	t.Helper()
	bin := filepath.Join(tmp, "package.test")
	return bin, b.TestBinary(meta.Dir, bin, filepath.Join(tmp, "overlay.json"), boundaryTag, files)
}

// An empty selection and an explicit Skip both exit successfully.
// Require the named test to start and pass, including its subtests.
func runSelection(t *testing.T, dir, bin, name string) (outcome, diagnostic string) {
	t.Helper()
	// testing matches each slash-delimited component independently.
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin,
		"-test.v=test2json", "-test.run="+strings.Join(parts, "/"))
	return collectTestResult(cmd, dir, name)
}

// A successful go test can also mean that the overlay failed to add
// the requested test. Require matching run and pass events.
func runGoTests(t *testing.T, dir string, names ...string) string {
	t.Helper()
	var patterns []string
	for _, name := range names {
		patterns = append(patterns, regexp.QuoteMeta(name))
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-run", "^("+strings.Join(patterns, "|")+")$", ".")
	result, log := collectTestResult(cmd, dir, names...)
	if result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
	return log
}

func collectTestResult(cmd *exec.Cmd, dir string, names ...string) (outcome, diagnostic string) {
	return collectTestPasses(cmd, dir, map[string]bool{}, names...)
}

func collectTestPasses(cmd *exec.Cmd, dir string, passed map[string]bool, names ...string) (outcome, diagnostic string) {
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var skipped bool
	ran := map[string]bool{}
	var log strings.Builder
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var event struct{ Test, Action, Output string }
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "mismatch", fmt.Sprintf("%v\n%s", err, out)
		}
		log.WriteString(event.Output)
		switch event.Action {
		case "run":
			ran[event.Test] = true
		case "pass":
			if event.Test != "" {
				passed[event.Test] = true
			}
		}
		if event.Action == "skip" && event.Test != "" {
			skipped = true
		}
	}
	switch {
	case runErr != nil:
		return "mismatch", fmt.Sprintf("%v\n%s%s", runErr, stderr.String(), log.String())
	case skipped:
		return "skip", log.String()
	}
	for _, name := range names {
		if !ran[name] {
			return "missing", fmt.Sprintf("%s did not run\n%s", name, log.String())
		}
		if !passed[name] {
			return "mismatch", log.String()
		}
	}
	return "pass", log.String()
}

func TestCompiledSelection(t *testing.T) {
	const key = "SCHEDTEST_STUDY_SELECTION_PROBE"
	switch os.Getenv(key) {
	case "pass":
		return
	case "wrong":
		t.Fatal("planted wrong answer")
	case "skip":
		t.Skip()
	case "partial":
		t.Run("case", func(t *testing.T) { t.Skip() })
		return
	case "comparison":
		t.Run("compiled", func(t *testing.T) {})
		t.Run("compare", func(t *testing.T) { t.Skip("probe") })
		return
	case "row":
		t.Run("item.1", func(t *testing.T) {
			t.Run("ok", func(t *testing.T) {})
			t.Run("ok-extra", func(t *testing.T) { t.Fatal("wrong suffix") })
			t.Run("wrong", func(t *testing.T) { t.Fatal("planted wrong answer") })
		})
		t.Run("itemX1", func(t *testing.T) { t.Fatal("unquoted pattern") })
		t.Run("other-item.1", func(t *testing.T) { t.Fatal("wrong prefix") })
		return
	}
	if os.Getenv(key) != "" {
		t.Fatal("unknown selection probe")
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ probe, suffix, want, detail string }{
		{"pass", "", "pass", ""},
		{"wrong", "", "mismatch", "planted wrong answer"},
		{"skip", "", "skip", ""},
		{"partial", "", "skip", "/case"},
		{"absent", "Missing", "missing", "Missing"},
		{"row", "/item.1/ok", "pass", ""},
		{"row", "/item.1/wrong", "mismatch", "planted wrong answer"},
		{"row", "/item.1/absent", "missing", "/item.1/absent"},
		{"skip", "/child", "skip", ""},
		{"comparison", "/compare", "skip", "probe"},
		{"comparison", "/removed", "missing", "/removed"},
		{"comparison", "/compiled", "pass", ""},
	} {
		t.Setenv(key, tc.probe)
		name := t.Name() + tc.suffix
		got, diagnostic := runSelection(t, ".", bin, name)
		if got != tc.want || !strings.Contains(diagnostic, tc.detail) {
			t.Errorf("%s %s: got %s, want %s with %q\n%s", tc.probe, name, got, tc.want, tc.detail, diagnostic)
		}
	}
}

func requireTest(t *testing.T, dir, bin, name string) string {
	t.Helper()
	result, log := runSelection(t, dir, bin, name)
	if result != "pass" {
		t.Fatalf("%s %s: %s\n%s", dir, name, result, log)
	}
	return log
}

func runSuite(t *testing.T, dir, bin string, names ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json")
	if result, log := collectTestResult(cmd, dir, names...); result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
}
