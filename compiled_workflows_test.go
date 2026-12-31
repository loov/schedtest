package schedtest

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

var corpusTests = []string{"TestGoCorpus", "TestGoStdlib", "TestXSyncCorpus"}

func TestCompiledCorpus(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_CORPUS") == "" {
		t.Skip("set SCHEDTEST_STUDY_CORPUS to compile the Go corpus")
	}
	for _, name := range corpusTests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "go", "test", "-tags="+boundaryTag, "-json", "-count=1", "-timeout=30m", "-run", "^"+name+"$", ".")
			report := filepath.Join(t.TempDir(), "results.json")
			cmd.Env = append(os.Environ(), "SCHEDTEST_CORPUS_REPORT="+report)
			outcome, log := collectTestResult(cmd, modelDir, name)
			if outcome != "pass" {
				t.Fatalf("%s: %s", outcome, log)
			}
			data, err := os.ReadFile(report)
			if err != nil {
				t.Fatal(err)
			}
			var rows testInventory
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				t.Fatal("empty corpus report")
			}
			counts := map[string]int{}
			for i := range rows {
				r := &rows[i]
				r.Config = "RunWithVariants"
				r.Fixture = r.Declaration
				counts[r.Outcome]++
			}
			slices.SortFunc(rows, func(a, b inventoryResult) int {
				if a.Package != b.Package {
					return strings.Compare(a.Package, b.Package)
				}
				return strings.Compare(a.Declaration, b.Declaration)
			})
			t.Logf("%d native passes, %d model matches, %d rejections, %d model limits", len(rows), counts["pass"], counts["rejected"], counts["model-limit"])
			rows.report(t, name)
		})
	}
}

// The corpus drivers build their own binaries. Every other test and
// fuzz seed belongs to the workflow audit, including newly added ones.
const modelTestList = "^(Test|Fuzz)"

func modelWorkflows(list string) []string {
	var names []string
	for line := range strings.Lines(list) {
		name := strings.TrimSpace(line)
		if (strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz")) && !slices.Contains(corpusTests, name) {
			names = append(names, name)
		}
	}
	return names
}

func TestModelWorkflows(t *testing.T) {
	list := "TestSum\nTestGoCorpus\nTestGoStdlib\nTestXSyncCorpus\nTestGoCorpusExtra\nFuzzSum\nok  pkg  0.1s\n"
	want := []string{"TestSum", "TestGoCorpusExtra", "FuzzSum"}
	if got := modelWorkflows(list); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Run the model workflows through the same variant builder as the
// full package audit. The examples already call Run directly.
func TestCompiledWorkflows(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_WORKFLOWS") == "" {
		t.Skip("set SCHEDTEST_STUDY_WORKFLOWS to compare model callers")
	}
	var rows testInventory
	add := func(pkg, name, outcome string) {
		decl, sub, _ := strings.Cut(name, "/")
		rows = append(rows, inventoryResult{
			Package: pkg, Declaration: decl, Subtest: sub, Fixture: name,
			Config: "workflow", Outcome: outcome,
		})
	}
	t.Run("model", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-tags="+boundaryTag, "-list", modelTestList, "./internal/modeltest")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		for name := range runDeclaredVariants(t, modelWorkflows(string(out))) {
			add("github.com/loov/schedtest/internal/modeltest", name, "pass")
		}
	})
	t.Run("examples", func(t *testing.T) {
		results := runTestWorkflows(t, "./examples/...")
		if len(results) == 0 {
			t.Fatal("no example workflows")
		}
		for name, result := range results {
			add(name.pkg, name.test, result)
			if result != "pass" {
				t.Errorf("%s/%s: %s", name.pkg, name.test, result)
			}
		}
	})
	slices.SortFunc(rows, func(a, b inventoryResult) int {
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Fixture, b.Fixture)
	})
	rows.report(t, "workflows")
}

type testWorkflow struct{ pkg, test string }

func runTestWorkflows(t *testing.T, pkg string) map[testWorkflow]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=15m", pkg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, runErr := cmd.Output()
	result, failures := workflowResults(t, pkg, data)
	for _, f := range failures {
		t.Log(f.key, f.log)
	}
	if runErr != nil {
		t.Fatal(pkg, runErr, stderr.String())
	}
	return result
}

type workflowFailure struct {
	key testWorkflow
	log string
}

func workflowResults(t *testing.T, pkg string, data []byte) (map[testWorkflow]string, []workflowFailure) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	result := map[testWorkflow]string{}
	var failures []workflowFailure
	records := map[testWorkflow]*strings.Builder{}
	builds := map[testWorkflow]*strings.Builder{}
	var passed, skipped int
	for dec.More() {
		var ev struct{ Package, ImportPath, Action, Test, Output string }
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		key, logs := testWorkflow{ev.Package, ev.Test}, records
		// Build events have their own stream keyed by ImportPath.
		// A package can also emit test output under the same name.
		if action, build := strings.CutPrefix(ev.Action, "build-"); build {
			ev.Action = action
			key, logs = testWorkflow{pkg: ev.ImportPath}, builds
		}
		switch ev.Action {
		case "output":
			if logs[key] == nil {
				logs[key] = new(strings.Builder)
			}
			logs[key].WriteString(ev.Output)
		case "fail":
			if log := logs[key]; log != nil {
				failures = append(failures, workflowFailure{key, log.String()})
			}
		case "skip", "pass":
			if ev.Test != "" {
				result[key] = ev.Action
				if !strings.Contains(ev.Test, "/") {
					if ev.Action == "pass" {
						passed++
					} else {
						skipped++
					}
				}
			}
		}
	}
	t.Log(pkg, "top-level passes", passed, "skips", skipped)
	return result, failures
}

func TestWorkflowBuildFailures(t *testing.T) {
	const events = `
{"Action":"build-output","ImportPath":"p","Output":"p.go:"}
{"Action":"build-output","ImportPath":"q [q.test]","Output":"q_test.go: failure"}
{"Action":"output","Package":"p","Output":"package failed"}
{"Action":"output","Package":"q","Test":"TestQ","Output":"test failed"}
{"Action":"build-output","ImportPath":"p","Output":" failure"}
{"Action":"build-fail","ImportPath":"q [q.test]"}
{"Action":"fail","Package":"q","Test":"TestQ"}
{"Action":"build-fail","ImportPath":"p"}
{"Action":"fail","Package":"p"}
{"Action":"pass","Package":"r","Test":"TestR"}
`
	want := []workflowFailure{
		{testWorkflow{"q [q.test]", ""}, "q_test.go: failure"},
		{testWorkflow{"q", "TestQ"}, "test failed"},
		{testWorkflow{"p", ""}, "p.go: failure"},
		{testWorkflow{"p", ""}, "package failed"},
	}
	results, failures := workflowResults(t, "./...", []byte(events))
	if !slices.Equal(failures, want) {
		t.Fatalf("got failures %v, want %v", failures, want)
	}
	if len(results) != 1 || results[testWorkflow{"r", "TestR"}] != "pass" {
		t.Fatalf("test results %v", results)
	}
}

// Exercise the real child lookup and both public search entry points.
// Only typed factories are registered for the named setups.
func TestTypedWorkflow(t *testing.T) {
	t.Run("allocation", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "model_test.go", nil, []string{"TestPartialAllocationOrder"})
	})
	t.Run("closure", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "closure_test.go", nil, []string{"TestClosureRelocation"})
	})
	t.Run("lanemutex", func(t *testing.T) { checkTypedPackage(t, modelDir, "lanes_test.go", nil, []string{"TestLaneMutexKey"}) })
	t.Run("mutations", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "mutation_test.go", []string{"notification", "publish", "reuse", "increment", "readCursor"}, []string{"TestMutations"})
	})
	t.Run("constants", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "conversion_test.go", nil, []string{"TestConstantText", "TestIntegralConstants"})
	})
	t.Run("recover", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "progress_test.go", nil, []string{"TestReplayAfterRecover"})
		checkTypedPackage(t, modelDir, "recover_test.go", nil, []string{"TestRecover", "TestRecoverNested", "TestRecoverAfterPark", "TestRecoverValue", "TestRecoverRepanic", "TestUnrecoveredRuntimeError"})
		checkTypedPackage(t, modelDir, "native_safety_test.go", nil, []string{"TestLegacyPanicNil"})
	})
	t.Run("maprange", func(t *testing.T) { checkTypedPackage(t, modelDir, "map_test.go", nil, []string{"TestRangeBlankKey"}) })
	t.Run("dependencies", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "dependencies_test.go", nil, []string{"TestDependencies"})
	})
	t.Run("buffers", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "diagnose_test.go", nil, []string{"TestChannelWaitHistory"})
		checkTypedPackage(t, "internal/compilertest/caseinput", "channel.go", []string{"Prefilled", "ChannelAlias", "Pipe", "Signals", "Drain"}, []string{"TestPrefillSize", "TestChannelAlias", "TestChannelSize", "TestPipeShared"})
	})
	t.Run("local", func(t *testing.T) {
		checkTypedPackage(t, caseDir, "local_test.go", []string{"testLocal"}, []string{"TestLocal"})
	})
	t.Run("zero", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "case_sync_test.go", nil, []string{"TestCaseSyncFields", "TestCaseSyncFieldsInUse"})
		checkTypedPackage(t, "internal/compilertest/caseinput", "sync_test.go", []string{"syncSetup", "emptySync", "setOnce", "syncWorkers"}, []string{"TestSyncInput"})
	})
	t.Run("names", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "setup_test.go", []string{"namedActors"}, []string{"TestCaseActorNames"})
		checkTypedPackage(t, modelDir, "sync_test.go", nil, []string{"TestParkedReader"})
	})
	t.Run("wait", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "sync_test.go", nil, []string{"TestConditionWaitGraph", "TestSignalInSetup"})
	})
	t.Run("entry", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "entry_test.go", nil, []string{"TestEntry", "TestEntryConflict", "TestEntryClock"})
	})
	t.Run("stringViews", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "text_test.go", nil, []string{"TestStringSnapshot"})
		checkTypedPackage(t, effectsDir, "string_access_test.go",
			[]string{"sliceStringRead", "runeStringRead"}, []string{"TestCompiledStringAccess"})
	})
	t.Run("replacement", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "memory_test.go", nil, []string{"TestSharedReplacement"})
	})
	t.Run("setupBindings", func(t *testing.T) {
		checkTypedPackage(t, setupCaseDir, "program_test.go", []string{"Bindings", "Branches", "Views", "DistinctViews", "DistinctRecords", "Rotate", "Width", "Nested", "Channels"}, []string{"TestSetupShared"})
	})
	t.Run("readerOwners", func(t *testing.T) {
		checkTypedPackage(t, readerOwnerDir, "program_test.go", []string{"Grouped", "Stranded", "Nested", "Gap", "Store"}, []string{"TestCaseReaderOwner", "TestShared"})
	})
	t.Run("runtimeFaults", func(t *testing.T) {
		checkTypedPackage(t, effectsDir, "runtime_faults_test.go",
			[]string{"runtimeShift", "runtimeShiftHelper", "runtimePointerRead", "runtimePointerEntry", "runtimeResliceThree", "runtimeMakeNegative", "runtimeReslice", "runtimeMakeSlice", "runtimePointer"}, []string{"TestCompiledRecoverRuntimeFaults"})
	})
	t.Run("sliceFaults", func(t *testing.T) {
		checkTypedPackage(t, effectsDir, "fault_replay_test.go",
			[]string{"runtimeDivide", "invalidLow", "invalidMax", "invalidHigh", "invalidMake"}, []string{"TestCompiledRuntimeFaultReplay"})
	})
	t.Run("records", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/progress", "script_test.go",
			[]string{"recordChanges", "TestRecordInputChanges"}, []string{"TestRecordChanges", "TestRecordInputChanges"})
	})
	t.Run("reports", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "diagnose_test.go", nil, []string{"TestLoopFieldChanges", "TestOneWordChanges", "TestFastLoopLimit"})
	})
	t.Run("receiver", func(t *testing.T) {
		checkTypedPackage(t, modelDir, "loading_test.go", nil, []string{"TestAliasMethod", "TestCopyAlias"})
		checkTypedPackage(t, variantsDir, "setup_test.go", []string{"copyReceiver"}, []string{"TestCopyReceiver"})
	})
	t.Run("clock", func(t *testing.T) {
		checkTypedWorkflow(t, clockDir, []string{"Sleepers", "DelayedWrite", "Elapsed", "Extremes", "OutOfRange", "ReusedChannel"}, []string{"TestClock", "TestClockHistory", "TestArithmetic", "TestOneShot"})
	})
	t.Run("ledger", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/ledger", []string{"Payments", "Declined"}, []string{"TestLedger", "TestDeclined"})
	})
	t.Run("aliases", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/boundary", []string{"sharedAlias", "sharedDynamic", "sharedLock"}, []string{"TestSharedAliases", "TestSharedLockHistory"})
	})
	t.Run("matrix", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "array_test.go", nil, []string{"TestCaseNestedArray"})
	})
	t.Run("text", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "text_test.go", []string{"inSetup", "inActor", "inCheck"}, []string{"TestCaseTextLimit"})
	})
	t.Run("calculated", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "setup_test.go", []string{"calculated", "configure", "workers"}, []string{"TestCaseSetupValues", "TestCaseSetupBranches", "TestCaseSetupSize"})
	})
	t.Run("inputs", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "atomic_test.go", nil, []string{"TestCaseAtomic", "TestCaseSetupMethod", "TestCaseSetupLoop", "TestCaseSetupHelper", "TestCaseSetupGroupAfterActor"})
	})
	t.Run("trylocks", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "trylock_test.go", nil, []string{"TestCaseTryLock", "TestCaseTryLockAnalysis", "TestCaseTryLockAccess"})
	})
	t.Run("panicnil", func(t *testing.T) {
		checkTypedPackage(t, "internal/compilertest/boundary", "panicnil_test.go", []string{"nilArgument", "variable"}, []string{"TestPanicNilSetting"})
	})
	t.Run("barrier", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/barrier", []string{"Batch"}, []string{"TestBatch"})
	})
	t.Run("mailbox", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/mailbox", []string{"Contended", "Timed"}, []string{"TestWaiterSymmetry", "TestReversibleWaits"})
	})
	t.Run("assertions", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/scalars", []string{"Assert", "HelperValues", "NamedAssertion", "FormatPause"}, []string{"TestAssertionReplay"})
	})
	t.Run("transfer", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/rowbuffer", []string{"transferFixed", "Transfer", "Interruptible"}, []string{"TestInterruptible", "TestDeadlineRace", "TestTransfer", "TestTransferCheckpoint", "TestTransferSymmetry"})
	})
	t.Run("indexed", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/indexed", []string{"Latency"}, []string{"TestLatency"})
	})
	t.Run("readonly", func(t *testing.T) {
		checkTypedPackage(t, choicesDir, "readonly_test.go", []string{"conditionalWrite", "invalidConditions", "WriteTrigger", "WriteResponse", "WriteArray", "writeEventually", "writeCover"}, []string{"TestReadOnly"})
		checkTypedPackage(t, modelDir, "progress_test.go", nil, []string{"TestEventuallyReadOnly", "TestEventuallyRejectsNotification"})
	})
	t.Run("progress", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/progress", []string{"Change", "Responses"}, []string{"TestProgress"})
	})
	t.Run("options", func(t *testing.T) {
		checkTypedPackage(t, choicesDir, "options_test.go", []string{
			"dynamicOptions", "mutableNames", "partialNames", "computedNames", "helperOptions",
			"snapshotOptions", "arrayOptions", "copyOptions", "sharedOptions",
		}, []string{"TestDynamicChoices"})
	})
	t.Run("case", func(t *testing.T) {
		checkTypedWorkflow(t, caseDir, []string{"Pick", "FromValue", "FromScalar", "FromPointer", "Conditional"}, []string{"TestCaseIsolation", "TestConditionalGroup"})
	})
	t.Run("lanes", func(t *testing.T) {
		checkTypedWorkflow(t, "internal/compilertest/laneobserver", []string{"Callback"}, []string{"TestCaseObserver"})
	})
	t.Run("choices", func(t *testing.T) {
		checkTypedWorkflow(t, choicesDir, []string{"computed"}, []string{"TestComputedChoices"})
	})
	t.Run("race", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/race", []string{"PageHits", "Restore"}, []string{"TestSymmetry", "TestWrongSymmetry", "TestCheck", "TestCompact", "TestConfiguredReplay", "TestLostHit", "TestRestoreConflicts"})
	})
	t.Run("selectcase", func(t *testing.T) {
		checkTypedWorkflow(t, "examples/selectcase", []string{"JobResult", "Stream", "QueuedResult"}, []string{"TestJobResult", "TestJobResultAgainstGo", "TestQueuedResult", "TestStream"})
	})
}
func checkTypedWorkflow(t *testing.T, dir string, roots, tests []string) {
	t.Helper()
	checkTypedPackage(t, dir, "", roots, tests)
}

func checkTypedPackage(t *testing.T, dir, source string, roots, tests []string) {
	t.Helper()
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if source == "" {
		source = append(meta.GoFiles, meta.TestGoFiles...)[0]
	}
	paths, err := meta.TestFiles(source)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tmp := t.TempDir()
	link, err := newTestLinker(meta, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	c := link.compiler(pkg)

	// A root can declare a setup directly or own several literals.
	if len(roots) == 0 {
		roots = tests
	}
	all := setupRoots(pkg)
	var setups []*ssa.Function
	for _, name := range roots {
		root := pkg.Func(name)
		n := len(setups)
		for _, fn := range all {
			owner := fn
			for owner.Parent() != nil {
				owner = owner.Parent()
			}
			if owner == root {
				setups = append(setups, fn)
			}
		}
		if len(setups) == n {
			t.Fatalf("missing scenario in %s.%s", dir, name)
		}
	}
	for _, fn := range setups {
		for _, shared := range []bool{false, true} {
			r := setupRequest{host: fn, shared: shared, specialize: true}
			layout, err := r.layout(link.blocks)
			if err != nil {
				t.Fatal(err)
			}
			if layout.snapshot == nil {
				t.Fatalf("%s (shared=%t) has no typed snapshot: %v", fn, shared, layout.rejection)
			}
			addr := setupPosition(pkg.Pkg.Path(), fn)
			if err := c.register(addr, selection{literal: fn.Parent() != nil, shared: shared}, layout, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if err := c.finishBlocks(); err != nil {
		t.Fatal(err)
	}
	bin, err := buildOverlayTest(t, gosource.Build{Context: t.Context()}, dir, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range tests {
		t.Run(name, func(t *testing.T) { requireTest(t, dir, bin, name) })
	}
}
